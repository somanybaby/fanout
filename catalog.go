package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// VPN Gate publishes a changing sample. Retain recent official samples so a
// less common country does not vanish on every refresh. Availability is still
// established by connection probes; a cached entry is not a live guarantee.
type catalogEntry struct {
	Node   Node      `json:"node"`
	Config string    `json:"config"`
	Seen   time.Time `json:"seen"`
}

const (
	catalogTTL           = 6 * time.Hour
	catalogNormalRefresh = 30 * time.Minute
	catalogRetryRefresh  = 2 * time.Minute
	catalogMinRefresh    = 30 * time.Second
)

func readCatalog(dir string) (map[string]catalogEntry, error) {
	entries := map[string]catalogEntry{}
	if dir == "" {
		return entries, nil
	}
	blob, err := os.ReadFile(filepath.Join(dir, "catalog.json"))
	if errors.Is(err, os.ErrNotExist) {
		return entries, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(blob, &entries); err != nil {
		return nil, err
	}
	if entries == nil {
		entries = map[string]catalogEntry{}
	}
	return entries, nil
}

func catalogNodes(entries map[string]catalogEntry, expireBefore time.Time) ([]Node, time.Time) {
	out := make([]Node, 0, len(entries))
	var fetched time.Time
	for host, e := range entries {
		if e.Seen.Before(expireBefore) || e.Node.HostName == "" || e.Config == "" {
			delete(entries, host)
			continue
		}
		e.Node.Config = e.Config
		out = append(out, e.Node)
		if e.Seen.After(fetched) {
			fetched = e.Seen
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SpeedMbps != out[j].SpeedMbps {
			return out[i].SpeedMbps > out[j].SpeedMbps
		}
		return out[i].HostName < out[j].HostName
	})
	return out, fetched
}

// Restore the last known catalog even if its entries are older than catalogTTL.
// Expiration runs only after a successful primary refresh.
func (m *Manager) restoreCatalog() {
	entries, err := readCatalog(m.workDir)
	if err != nil {
		log.Printf("候选目录缓存无法读取，等待上游重新拉取")
	}
	nodes, fetched := catalogNodes(entries, time.Time{})
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nodes, m.fetched = nodes, fetched
	m.catalogState = "loading"
	if len(nodes) > 0 {
		m.catalogState = "cached"
	}
}

func (m *Manager) catalogStatus() (string, time.Time) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.catalogState, m.fetched
}

type catalogFetchResult struct {
	nodes []Node
	err   error
}

func fetchCatalog() ([]Node, []Node, error) {
	sources := getWebSettings().AdditionalSources
	extras := make([]catalogFetchResult, len(sources))
	var wg sync.WaitGroup
	for i, source := range sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			extras[i].nodes, extras[i].err = fetchAdditionalNodes(source)
		}()
	}
	nodes, err := fetchNodes(15 * time.Second)
	wg.Wait()
	var extraNodes []Node
	for _, extra := range extras {
		if extra.err != nil {
			log.Print("补充节点源暂不可用")
			if err == nil {
				err = errors.New("部分补充节点源暂不可用")
			}
		}
		extraNodes = append(extraNodes, extra.nodes...)
	}
	return nodes, extraNodes, err
}

// Serialize manual, scheduled and tunnel recovery requests. Calls arriving
// together share the completed result instead of hammering the upstream feed.
func (m *Manager) refreshCatalog(scheduled bool, fetch func() ([]Node, []Node, error)) (int, error) {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	state, _ := m.catalogStatus()
	interval := catalogMinRefresh
	if scheduled {
		interval = catalogRetryRefresh
		if state == "fresh" {
			interval = catalogNormalRefresh
		}
	}
	if !m.refreshAt.IsZero() && time.Since(m.refreshAt) < interval {
		m.mu.RLock()
		defer m.mu.RUnlock()
		return len(m.nodes), m.refreshErr
	}
	primary, extra, err := fetch()
	m.refreshAt = time.Now()
	// A successful but empty feed cannot replace a working cache either.
	if err == nil && len(primary) == 0 {
		err = errors.New("上游候选目录为空")
	}
	if len(primary)+len(extra) == 0 {
		m.mu.Lock()
		defer m.mu.Unlock()
		log.Printf("候选目录更新失败，保留 %d 条缓存: %v", len(m.nodes), err)
		m.catalogState, m.refreshErr = "cached", nil
		if len(m.nodes) == 0 {
			m.catalogState, m.refreshErr = "unavailable", err
		}
		return len(m.nodes), m.refreshErr
	}

	entries, readErr := readCatalog(m.workDir)
	if readErr != nil {
		log.Print("旧候选目录缓存无法读取，使用本次获取的候选")
		entries = map[string]catalogEntry{}
	}
	for _, n := range append(primary, extra...) {
		entries[n.HostName] = catalogEntry{Node: n, Config: n.Config, Seen: m.refreshAt}
	}
	expireBefore := time.Time{}
	state = "partial"
	if err == nil {
		expireBefore = m.refreshAt.Add(-catalogTTL)
		state = "fresh"
	} else {
		log.Printf("候选目录部分更新，保留已有缓存: %v", err)
	}
	nodes, fetched := catalogNodes(entries, expireBefore)
	if m.workDir != "" && len(nodes) > 0 {
		if err := atomicPrivateJSON(filepath.Join(m.workDir, "catalog.json"), entries); err != nil {
			log.Print("候选目录缓存写入失败，继续使用已获取的候选")
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nodes, m.fetched, m.catalogState = nodes, fetched, state
	m.refreshErr = nil
	return len(nodes), nil
}

func (m *Manager) RefreshNodes() (int, error) {
	return m.refreshCatalog(false, fetchCatalog)
}

func (m *Manager) watchCatalog() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		_, _ = m.refreshCatalog(true, fetchCatalog)
		<-ticker.C
	}
}

func fetchAdditionalNodes(source string) ([]Node, error) {
	u, err := url.Parse(source)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return nil, fmt.Errorf("补充节点源必须是 HTTPS CSV 地址")
	}
	client := mainHTTPClient(15 * time.Second)
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) > 5 {
			return fmt.Errorf("节点源重定向不安全")
		}
		return nil
	}
	r, err := client.Get(source)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("节点源 HTTP %d", r.StatusCode)
	}
	blob, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	return parseNodeCSV(string(blob))
}
