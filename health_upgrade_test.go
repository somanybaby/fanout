package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestHealthStreakAndIdentity(t *testing.T) {
	if healthInterval != 30*time.Second || healthTimeout != 10*time.Second || healthFailures != 5 {
		t.Fatal("unexpected health policy")
	}
	m, tn := selectionFixture(t)
	tn.egressReady.Store(true)
	for i := 1; i <= 5; i++ {
		if tn.health.record("超时", time.Now()) != (i == 5) {
			t.Fatal("early or missing recovery")
		}
	}
	if !strings.Contains(tn.health.reason(), "5 次") || !strings.Contains(tn.health.reason(), "超时") {
		t.Fatal("missing reason")
	}
	tn.health.record("", time.Now())
	if tn.health.count != 0 || !tn.health.since.IsZero() {
		t.Fatal("healthy round did not reset streak")
	}
	ok := ProbeResult{OK: true}
	detail := m.recordHealth(tn, ProbeResult{Detail: "出口退回母机，已拒绝"}, "192.0.2.1", ProbeResult{})
	if !strings.Contains(detail, "母机") || tn.egressReady.Load() {
		t.Fatal("host route did not close immediately")
	}
	m.recordHealth(tn, ok, tn.ExitIP, ok)
	if !tn.egressReady.Load() {
		t.Fatal("verified original did not reopen")
	}
	m.recordHealth(tn, ok, "192.0.2.2", ok)
	if tn.egressReady.Load() {
		t.Fatal("identity change accepted")
	}
}

type healthTransport func(*http.Request) (*http.Response, error)

func (f healthTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHealthProviderFallbackAndFailureDetail(t *testing.T) {
	client := &http.Client{Transport: healthTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "cp.cloudflare.com" {
			return nil, context.DeadlineExceeded
		}
		return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
	})}
	if !checkWeb(client).OK {
		t.Fatal("second provider not used")
	}
	result, ip := queryExit(client, "192.0.2.5")
	if ip != "" || result.OK || !strings.Contains(result.Detail, "AWS 超时") || !strings.Contains(result.Detail, "ipify 超时") {
		t.Fatal(result)
	}
	client.Transport = healthTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("192.0.2.5"))}, nil
	})
	result, ip = queryExit(client, "192.0.2.5")
	if result.OK || ip != "192.0.2.5" {
		t.Fatal("host fallback was masked")
	}
	if r := checkWeb(client); r.OK || !strings.Contains(r.Detail, "Cloudflare HTTP 200") {
		t.Fatal("wrong status accepted")
	}
}

func TestHealthLocalPanelDial(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Host, "panel.invalid:") {
			t.Error("lost Host header")
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()
	c := localClient()
	defer c.CloseIdleConnections()
	r, err := c.Get(strings.Replace(srv.URL, "127.0.0.1", "panel.invalid", 1))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 204 {
		t.Fatal("panel did not use loopback")
	}
}

type healthBrokenPanel struct {
	fakePanel
	calls int
}

func (p *healthBrokenPanel) Rebind(string, *Tunnel, []*Tunnel) error {
	p.calls++
	return errors.New("panel unavailable")
}
func TestHealthBindingPauseDoesNotRotate(t *testing.T) {
	m, tn := selectionFixture(t)
	panel := &healthBrokenPanel{}
	usePanel(t, panel)
	tn.egressReady.Store(true)
	before := tn.Node.HostName
	m.beginBinding(tn, "previous", "192.0.2.2", "testing", false)
	for i := 0; i < 7; i++ {
		m.healthTick(tn)
	}
	if panel.calls != 8 || tn.health.count != 0 || tn.pending == nil || tn.egressReady.Load() || tn.Node.HostName != before || tn.prevHostOf() != "previous" || !tn.lastRecoveryAttempt.IsZero() {
		t.Fatal("panel pause leaked traffic or triggered a VPN switch")
	}
}

func TestHealthLiveHandoffKeepsListenerAndLeases(t *testing.T) {
	m, tn := selectionFixture(t)
	usePanel(t, &fakePanel{})
	oldID, port, cred := tn.networkSlot(), tn.Port, tn.Cred
	old := exec.Command("unused-old")
	tn.ovpn = old
	tn.egressReady.Store(true)
	// Optional isolated Linux fixture provides two distinct loopback HTTP
	// responders under private network namespaces. Never touch real exits.
	realSockets := os.Getenv("FANOUT_TEST_ISOLATED_HANDOFF") == "1"
	if realSockets {
		prev := instTag
		instTag = "lab"
		defer func() { instTag = prev }()
		if err := tn.serve(); err != nil {
			t.Fatal(err)
		}
		defer tn.listener.Close()
	}
	check := func(want string) {
		if !realSockets {
			return
		}
		client := proxyHTTPClient(port, cred, 2*time.Second)
		p, b := getProbe(client, "http://127.0.0.1:18443/", 200)
		if !p.OK || strings.TrimSpace(string(b)) != want {
			t.Fatalf("unexpected namespace response %q (%s)", b, p.Detail)
		}
	}
	check("before")
	probe, why := m.reserveProbe(m.nodes[1], true)
	if probe == nil {
		t.Fatal(why)
	}
	winner := exec.Command("unused-winner")
	probe.staged = true
	probe.ovpn = winner
	probe.ExitIP = "192.0.2.123"
	probe.Identity = ExitIdentity{IP: probe.ExitIP, Country: "US"}
	if m.adoptNetwork(tn, probe, tn.Policy) || !tn.egressReady.Load() {
		t.Fatal("cross-country probe changed the live exit")
	}
	probe.Identity.Country = "JP"
	newID := probe.networkSlot()
	if !m.adoptNetwork(tn, probe, tn.Policy) || tn.egressReady.Load() {
		t.Fatal("premature handoff")
	}
	if tn.networkSlot() != newID || probe.networkSlot() != oldID || tn.Port != port || tn.Cred != cred || tn.ovpn != winner || probe.ovpn != old || tn.Slot != 1 {
		t.Fatal("listener or network lease changed incorrectly")
	}
	m.beginBinding(tn, "current", "192.0.2.3", "test", false)
	if !tn.egressReady.Load() || tn.pending != nil || tn.prevHostOf() != "" {
		t.Fatal("binding did not settle")
	}
	check("after")
	delete(m.probes, probe.Slot)
	next, why := m.reserveProbe(m.nodes[2], true)
	if next == nil || next.networkSlot() == newID || next.nsName() == tn.nsName() || next.subnet() == tn.subnet() {
		t.Fatalf("new lease would destroy the live VPN: %s", why)
	}
}

func TestTelegramUnconfirmedDeliveryNotReplayed(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		m, tn := telegramFixture(t)
		m.notifyIPChange(tn, "192.0.2.4", "test")
		s := m.telegram
		if interrupted {
			s.data.Pending[0].InFlight = true
			if err := s.saveLocked(); err != nil {
				t.Fatal(err)
			}
			s = newTelegramStore(m.workDir)
		}
		calls := 0
		s.send = func(context.Context, string, string, string) (time.Duration, error) {
			calls++
			return 0, errTelegramUnconfirmed
		}
		s.deliverOnce(context.Background())
		s.deliverOnce(context.Background())
		if (interrupted && calls != 0) || (!interrupted && calls != 1) || len(s.data.Pending) > 0 || s.data.LastError == "" || !s.data.LastSentAt.IsZero() {
			t.Fatal("ambiguous delivery replayed or reported as confirmed")
		}
	}
}
