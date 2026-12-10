package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const recentHTTPSWindow = time.Hour

type NodeQuality struct {
	Identity            ExitIdentity `json:"identity"`
	LastChecked         time.Time    `json:"last_checked"`
	Successes           int          `json:"successes"`
	Failures            int          `json:"failures"`
	ConsecutiveFailures int          `json:"consecutive_failures"`
	LatencyMS           float64      `json:"latency_ms"`
	LastSuccess         time.Time    `json:"last_success"`
	CooldownUntil       time.Time    `json:"cooldown_until"`
	LastHTTPSPass       time.Time    `json:"last_https_pass"`
	HandshakeFailures   int          `json:"handshake_failures,omitempty"`
	HandshakeRetryAt    time.Time    `json:"handshake_retry_at"`
}

type qualityStore struct {
	mu       sync.Mutex
	Nodes    map[string]NodeQuality
	path     string
	lastSave time.Time
}

func newQualityStore(dir string) *qualityStore {
	q := &qualityStore{Nodes: map[string]NodeQuality{}}
	if dir != "" {
		q.path = filepath.Join(dir, "quality.json")
		blob, _ := os.ReadFile(q.path)
		_ = json.Unmarshal(blob, &q.Nodes)
		if q.Nodes == nil {
			q.Nodes = map[string]NodeQuality{}
		}
	}
	return q
}

func (q *qualityStore) record(host string, success bool, latency int64) {
	if q == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	n := q.Nodes[host]
	n.LastChecked = time.Now().UTC()
	if success {
		n.Successes++
		n.ConsecutiveFailures = 0
		n.LastSuccess = n.LastChecked
		n.LastHTTPSPass = n.LastChecked
		n.CooldownUntil = time.Time{}
		if latency > 0 {
			if n.LatencyMS == 0 {
				n.LatencyMS = float64(latency)
			} else {
				n.LatencyMS = .8*n.LatencyMS + .2*float64(latency)
			}
		}
	} else {
		n.Failures++
		n.ConsecutiveFailures++
		delay := time.Duration(n.ConsecutiveFailures) * time.Minute
		if delay > 10*time.Minute {
			delay = 10 * time.Minute
		}
		n.CooldownUntil = time.Now().Add(delay)
	}
	q.Nodes[host] = n
	if !success || time.Since(q.lastSave) > time.Minute {
		q.saveLocked()
	}
}

func (q *qualityStore) saveLocked() {
	if q.path != "" && atomicPrivateJSON(q.path, q.Nodes) == nil {
		q.lastSave = time.Now()
	}
}

// Score the handshake separately from risk/identity lookups. A failed lookup
// (or a local setup error) does not put a volunteer endpoint into VPN cooldown.
func (m *Manager) connectCandidate(t *Tunnel) error {
	err := t.startOpenVPN(m.workDir)
	var handshake *vpnHandshakeError
	if !t.cancelled.Load() && (err == nil || errors.As(err, &handshake)) {
		m.quality.recordHandshake(t.Node.HostName, err != nil)
	}
	return err
}

func (q *qualityStore) recordHandshake(host string, failed bool) {
	if q == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	v := q.Nodes[host]
	if failed {
		if !v.HandshakeRetryAt.IsZero() && time.Since(v.HandshakeRetryAt) > time.Hour {
			v.HandshakeFailures = 0
		}
		v.HandshakeFailures = min(v.HandshakeFailures+1, 5)
		delay := min(time.Minute<<uint(v.HandshakeFailures-1), 10*time.Minute)
		v.HandshakeRetryAt = time.Now().Add(delay)
	} else {
		if v.HandshakeFailures == 0 {
			return
		}
		v.HandshakeFailures = 0
		v.HandshakeRetryAt = time.Time{}
	}
	q.Nodes[host] = v
	q.saveLocked()
}

func (q *qualityStore) handshakeCooling(host string) bool {
	return q.snapshot(host).HandshakeRetryAt.After(time.Now())
}

func (q *qualityStore) restoreVerifiedHTTPS(results map[string]VerificationResult) {
	for host, result := range results {
		v := q.Nodes[host]
		if result.Status == "pass" && result.CheckedAt.After(v.LastHTTPSPass) {
			v.LastHTTPSPass = result.CheckedAt
			q.Nodes[host] = v
		}
	}
}

func (q *qualityStore) rank(nodes []Node) []Node {
	out := append([]Node(nil), nodes...)
	if q == nil {
		return out
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	score := func(n Node) float64 {
		v := q.Nodes[n.HostName]
		if v.CooldownUntil.After(now) {
			return -10000 - float64(v.ConsecutiveFailures)
		}
		if v.Successes == 0 {
			return 0
		}
		ratio := float64(v.Successes) / float64(v.Successes+v.Failures)
		return 1000*ratio - v.LatencyMS/20
	}
	sort.SliceStable(out, func(i, j int) bool {
		recent := func(n Node) bool {
			v := q.Nodes[n.HostName]
			return !v.CooldownUntil.After(now) && v.LastHTTPSPass.After(now.Add(-recentHTTPSWindow))
		}
		aRecent, bRecent := recent(out[i]), recent(out[j])
		if aRecent != bRecent {
			return aRecent
		}
		a, b := score(out[i]), score(out[j])
		if a != b {
			return a > b
		}
		return out[i].SpeedMbps > out[j].SpeedMbps
	})
	return out
}

func (q *qualityStore) snapshot(host string) NodeQuality {
	if q == nil {
		return NodeQuality{}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.Nodes[host]
}
func (q *qualityStore) identify(host string, identity ExitIdentity) {
	if q == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	n := q.Nodes[host]
	n.Identity = identity
	q.Nodes[host] = n
	if q.path != "" {
		_ = atomicPrivateJSON(q.path, q.Nodes)
	}
}
