package main

import (
	"fmt"
	"log"
	"time"
)

// The existing persisted prevHost marker covers process restarts. While the
// process runs, keep the original notification context across panel retries.
type pendingBinding struct {
	oldHost, oldIP, reason string
	resync                 bool
	attempts               int
}

func (m *Manager) beginBinding(t *Tunnel, oldHost, oldIP, reason string, resync bool) {
	t.egressReady.Store(false)
	t.healthGateClosed.Store(false)
	t.awaitingHealth = nil
	t.setPrevHost(oldHost)
	t.pending = &pendingBinding{oldHost: oldHost, oldIP: oldIP, reason: reason, resync: resync}
	m.retryBinding(t)
}

// Called under opMu. A failed panel API request must not initiate VPN rotation.
func (m *Manager) retryBinding(t *Tunnel) {
	b := t.pending
	if b == nil || !m.tunnelActive(t) {
		return
	}
	var err error
	if b.attempts > 0 && m.saveState() != nil {
		return
	}
	if b.resync {
		err = m.resync(t)
	} else {
		err = m.rebind(b.oldHost, t)
	}
	if err != nil {
		b.attempts++
		if b.attempts == 1 || b.attempts%10 == 0 {
			msg := fmt.Sprintf("面板绑定同步失败 %d 次，暂停转发，保留隧道并独立重试", b.attempts)
			log.Printf("出口 %d %s", t.Slot, msg)
			m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: "binding_failed", Reason: msg, Country: t.selectionPolicy().Country})
			t.mu.Lock()
			t.LastDiagnostics = TunnelDiagnostics{CheckedAt: time.Now(), SOCKS: ProbeResult{Detail: msg}, Scope: "server_local"}
			t.mu.Unlock()
		}
		return
	}
	if !m.tunnelActive(t) {
		return
	}
	t.setPrevHost("")
	if err := m.saveState(); err != nil {
		log.Print("绑定已完成，保存状态失败")
	}
	if b.attempts > 0 {
		// Revalidate privately after a long pause before exposing the port.
		t.healthGateClosed.Store(true)
		if detail := m.healthDetail(t); detail != "" {
			t.pending = nil
			t.awaitingHealth = b
			t.health = healthStreak{}
			t.health.record(detail, time.Now())
			log.Printf("出口 %d 绑定已恢复，等待私有探测通过，%s", t.Slot, detail)
			return
		}
	}
	t.pending = nil
	m.finishBinding(t, b)
}

func (m *Manager) finishBinding(t *Tunnel, b *pendingBinding) {
	t.awaitingHealth = nil
	reason := b.reason
	if !t.health.since.IsZero() {
		reason += fmt.Sprintf("，从首次失败到恢复耗时 %s", time.Since(t.health.since).Round(time.Second))
	}
	t.health = healthStreak{}
	if t.cancelled.Load() || (t.selectionPolicy().Mode == "strict" && t.riskMustRotate.Load()) {
		return
	}
	t.healthGateClosed.Store(false)
	t.egressReady.Store(true)
	if b.oldIP != t.ExitIP && b.oldIP != "" {
		m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: "switched", Reason: reason, Country: t.selectionPolicy().Country, OldIP: b.oldIP, NewIP: t.ExitIP})
		m.notifyIPChange(t, b.oldIP, reason)
	} else if b.attempts > 0 {
		m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: "binding_restored", Reason: "面板绑定已恢复，出口未更换", Country: t.selectionPolicy().Country})
	}
}
