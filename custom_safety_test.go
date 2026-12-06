package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestSyncOutboundsPreservesDirectAndBlocksStopped(t *testing.T) {
	direct := map[string]any{"tag": "direct", "protocol": "freedom", "settings": map[string]any{"domainStrategy": "UseIPv6"}}
	before, _ := json.Marshal(direct)
	setting := map[string]any{"outbounds": []any{direct, map[string]any{"tag": "fanout-old", "protocol": "socks"}}, "routing": map[string]any{"rules": []any{map[string]any{"inboundTag": []any{"house"}, "outboundTag": "fanout-old"}}}}
	(&XUI{}).syncOutbounds(setting, nil)
	after, _ := json.Marshal(direct)
	if string(before) != string(after) {
		t.Fatal("unrelated direct settings were changed")
	}
	outs := setting["outbounds"].([]any)
	if len(outs) != 2 || outs[1].(map[string]any)["protocol"] != "blackhole" {
		t.Fatal("stopped binding must remain blocked")
	}
}

func TestFanoutPriorityPreservesAPIBlocksAndDirectRules(t *testing.T) {
	api := map[string]any{"inboundTag": []any{"api"}, "outboundTag": "api"}
	block := map[string]any{"ip": []any{"geoip:private"}, "outboundTag": "blocked"}
	google := map[string]any{"domain": []any{"domain:google.com"}, "outboundTag": "warp"}
	house := map[string]any{"inboundTag": []any{"house"}, "outboundTag": "fanout-jp"}
	out := prioritizeFanoutRules([]any{api, google, block, house})
	if !reflect.DeepEqual(prioritizeFanoutRules(out), out) {
		t.Fatal("priority rewrite is not idempotent")
	}
	if !reflect.DeepEqual(out, []any{api, map[string]any{"ip": []any{"geoip:private"}, "outboundTag": "blocked", "inboundTag": []any{"house"}}, house, google, block}) {
		t.Fatalf("unsafe rule order: %+v", out)
	}
}

func TestCatalogSurvivesOutageAndRestartThenExpiresOldEntriesAfterRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.json")
	lastGood := time.Now().Add(-8 * time.Hour).UTC()
	jp := Node{HostName: "jp", CountryCode: "JP", Config: "remote 1.2.3.4 1194"}
	de := Node{HostName: "de", CountryCode: "DE", Config: "remote 2.3.4.5 1194"}
	if err := atomicPrivateJSON(path, map[string]catalogEntry{
		jp.HostName: {Node: jp, Config: jp.Config, Seen: lastGood},
	}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(4, dir)
	m.restoreCatalog()
	failure := errors.New("both primary sources down")
	if count, err := m.refreshCatalog(false, func() ([]Node, []Node, error) {
		return nil, nil, failure
	}); count != 1 || err != nil {
		t.Fatalf("outage did not retain candidates: count=%d, err=%v", count, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatal("failed refresh changed the last good catalog on disk")
	}
	if state, fetched := m.catalogStatus(); state != "cached" || !fetched.Equal(lastGood) {
		t.Fatalf("failed refresh reported a new timestamp or wrong status: %s %v", state, fetched)
	}
	_, _ = m.refreshCatalog(false, func() ([]Node, []Node, error) {
		t.Fatal("concurrent/repeated refresh refetched during the cooldown")
		return nil, nil, failure
	})
	m = NewManager(4, dir)
	m.restoreCatalog()
	if nodes, at := m.Nodes(); len(nodes) != 1 || !at.Equal(lastGood) || nodes[0].Config != jp.Config {
		t.Fatal("restart discarded or corrupted the cached catalog")
	}
	if count, err := m.refreshCatalog(false, func() ([]Node, []Node, error) {
		return nil, []Node{de}, failure
	}); count != 2 || err != nil {
		t.Fatalf("partial refresh discarded the previous country: count=%d, err=%v", count, err)
	}
	if state, _ := m.catalogStatus(); state != "partial" {
		t.Fatalf("partial refresh reported %s", state)
	}
	m.refreshAt = time.Now().Add(-catalogRetryRefresh - time.Minute)
	if count, err := m.refreshCatalog(true, func() ([]Node, []Node, error) {
		return []Node{de}, nil, nil
	}); count != 1 || err != nil {
		t.Fatalf("healthy refresh did not expire stale rows: count=%d, err=%v", count, err)
	}
	if state, fetched := m.catalogStatus(); state != "fresh" || !fetched.After(lastGood) {
		t.Fatalf("recovery did not publish the new timestamp: %s %v", state, fetched)
	}
}

func TestQualityPrefersWorkingNodeOverAdvertisedBandwidth(t *testing.T) {
	q := newQualityStore(t.TempDir())
	q.record("fast-dead", false, 0)
	q.record("working", true, 100)
	nodes := q.rank([]Node{{HostName: "fast-dead", SpeedMbps: 1000}, {HostName: "working", SpeedMbps: 100}})
	if nodes[0].HostName != "working" {
		t.Fatal("dead advertised-fast node selected first")
	}
}

func TestDiagnosticPreservesRealityFieldsAndUsesLocalEntry(t *testing.T) {
	cfg, err := diagnosticClientConfig("vless://test-id@1.2.3.4:1234?security=reality&type=tcp&sni=example.com&pbk=public&sid=abcd&flow=xtls-rprx-vision", 12345)
	if err != nil {
		t.Fatal(err)
	}
	blob, _ := json.Marshal(cfg)
	var decoded map[string]any
	_ = json.Unmarshal(blob, &decoded)
	out := decoded["outbounds"].([]any)[0].(map[string]any)
	v := out["settings"].(map[string]any)["vnext"].([]any)[0].(map[string]any)
	if v["address"] != "127.0.0.1" || v["port"] != float64(1234) {
		t.Fatal("diagnostic must target existing local entry")
	}
	if v["users"].([]any)[0].(map[string]any)["flow"] != "xtls-rprx-vision" {
		t.Fatal("flow lost")
	}
}

func TestTemplateRuntimeMatchesEquivalentJSONNumbers(t *testing.T) {
	expected := map[string]any{"routing": map[string]any{"rules": []any{}}, "outbounds": []any{map[string]any{"tag": "fanout-test", "settings": map[string]any{"port": 1080}}}}
	blob, _ := json.Marshal(expected)
	var actual map[string]any
	json.Unmarshal(blob, &actual)
	if !templateRuntimeMatches(actual, expected) {
		t.Fatal("equivalent int and JSON float port rejected")
	}
	actual["routing"] = map[string]any{"rules": []any{map[string]any{"outboundTag": "direct"}}}
	if templateRuntimeMatches(actual, expected) {
		t.Fatal("different routing incorrectly accepted")
	}
}

func TestHotUpdateRejectsUnrelatedGlobalChanges(t *testing.T) {
	old := map[string]any{"dns": map[string]any{"servers": []any{"1.1.1.1"}}, "routing": map[string]any{"rules": []any{}}}
	next := map[string]any{"dns": old["dns"], "routing": map[string]any{"rules": []any{"changed"}}}
	if !onlyHotFieldsChanged(old, next) {
		t.Fatal("routing-only change rejected")
	}
	next["dns"] = map[string]any{"servers": []any{"8.8.8.8"}}
	if onlyHotFieldsChanged(old, next) {
		t.Fatal("unrelated DNS change allowed")
	}
	if !coreCommand([]byte("bin/xray-linux-amd64\x00-c\x00bin/config.json\x00")) {
		t.Fatal("panel core not identified")
	}
	if coreCommand([]byte("xray\x00-c\x00/var/lib/fanout/diagnostic/client.json\x00")) {
		t.Fatal("temporary diagnostic mistaken for panel core")
	}
}
