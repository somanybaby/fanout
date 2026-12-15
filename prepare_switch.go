package main

import (
	"errors"
	"syscall"
	"time"
)

// Caller holds m.mu and has already reserved capacity for one more slot.
// A live handoff swaps network resources, never client ports or credentials.
func (m *Manager) assignNetworkLocked(t *Tunnel) {
	used := map[int]bool{}
	for _, other := range m.tunnels {
		used[other.networkSlot()] = true
	}
	for _, other := range m.probes {
		used[other.networkSlot()] = true
	}
	if !used[t.Slot] {
		return
	}
	for i := 1; i <= m.maxSlots; i++ {
		if !used[i] {
			t.netSlot.Store(int32(i))
			return
		}
	}
}

// Isolated leases use only a private loopback listener. The winner retains
// the same OpenVPN process and firewall that passed the admission checks.
func (m *Manager) prepareSwitch(t *Tunnel, chosen Node, policy SelectionPolicy, reason string) {
	oldHost, oldIP := t.Node.HostName, t.ExitIP
	m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: "preparing", Reason: reason + "，先试连核验", Country: policy.Country, OldIP: oldIP})
	go func() {
		defer t.opMu.Unlock()
		shadow := &Tunnel{Slot: t.Slot, Node: chosen, Policy: policy, skipHostOnce: oldHost}
		var fallback *Tunnel
		defer func() {
			if fallback != nil {
				m.releaseVerification(fallback)
			}
		}()
		waitingForRisk := false
		nextCheck := time.Now().Add(healthInterval)
		recovering := t.health.count >= healthFailures
		for _, n := range m.policyCandidates(shadow) {
			if !m.tunnelActive(t) {
				return
			}
			if !m.risk.queryWait(n.IP, m.quality.snapshot(n.HostName).Identity.IP).IsZero() {
				waitingForRisk = true
				continue
			}
			probe, why := m.reserveProbe(n, true)
			if probe == nil {
				if why == "capacity" {
					break
				}
				continue
			}
			p := policy
			p.ProbeOnly = true
			p.RotateMinutes = 0
			probe.setPolicy(p)
			probe.staged = true
			// The normal ticker skips exits locked for a switch. Keep checking
			// the active IP while a slow candidate is being verified.
			ready := make(chan error, 1)
			go func() { ready <- m.tryNode(probe) }()
			var err error
		wait:
			for {
				select {
				case err = <-ready:
					break wait
				case <-t.stopCh:
					probe.cancelled.Store(true)
					<-ready
					m.releaseVerification(probe)
					return
				case <-time.After(time.Until(nextCheck)):
					detail := m.healthDetail(t)
					nextCheck = time.Now().Add(healthInterval)
					if recovering && detail == "" && !t.riskMustRotate.Load() {
						probe.cancelled.Store(true)
						<-ready
						m.releaseVerification(probe)
						m.cancelRecovery(t, policy)
						return
					}
				}
			}
			if err != nil {
				var score *candidateRiskError
				if !errors.As(err, &score) {
					m.quality.record(n.HostName, false, 0)
				}
				var wait *riskWaitError
				if errors.As(err, &wait) {
					waitingForRisk = true
				}
				m.releaseVerification(probe)
				continue
			}
			identity := probe.Identity
			same := policy.Region == "" && policy.RegionCode == "" || sameRegion(policy.Country, policy.RegionCode, policy.Region, identity.RegionCode, identity.Region)
			if same || policy.Mode == "strict" {
				done := m.handoff(t, probe, policy, reason)
				m.releaseVerification(probe)
				if done {
					return
				}
			} else if fallback == nil {
				fallback = probe
			} else {
				m.releaseVerification(probe)
			}
		}
		if fallback != nil && m.handoff(t, fallback, policy, reason+"，本轮无同地区合格节点，使用同国备用") {
			return
		}
		if !m.tunnelActive(t) {
			return
		}
		kind, msg := "prepare_failed", "本轮没有核验通过的候选，保留当前出口"
		if waitingForRisk {
			kind, msg = "prepare_wait", "IPPure 查询冷却中，保留当前出口，稍后重试"
		}
		m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: kind, Reason: msg, Country: policy.Country, OldIP: oldIP})
	}()
}

func (m *Manager) cancelRecovery(t *Tunnel, policy SelectionPolicy) {
	t.health = healthStreak{}
	m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: "recovery_cancelled", Reason: "原出口复查已恢复，取消更换", Country: policy.Country})
}

func (m *Manager) handoff(t, probe *Tunnel, policy SelectionPolicy, reason string) bool {
	if !m.tunnelActive(t) {
		return true
	}
	// Transient outages often clear while finding a backup.
	if t.health.count >= healthFailures && m.healthDetail(t) == "" && !t.riskMustRotate.Load() {
		m.cancelRecovery(t, policy)
		return true
	}
	if probe.ovpn == nil || probe.ovpn.Process == nil || probe.ovpn.Process.Signal(syscall.Signal(0)) != nil {
		return false
	}
	private, closeProbe, err := probe.privateProbe()
	if err != nil {
		return false
	}
	defer closeProbe()
	result, ip := probeSOCKSExit(private)
	if !result.OK || ip != probe.ExitIP || !probeWeb(private).OK || m.checkExitPolicy(probe, ip, probe.Identity.Country) != nil {
		return false
	}
	if riskFilterEnabled() && (probe.Risk.IP != ip || probe.Risk.Country != policy.Country || probe.Risk.Status != "pass" || time.Now().After(probe.Risk.ExpiresAt) || !riskScoreAccepted(probe.Risk.Score) || m.risk.denied(ip)) {
		return false
	}
	if residentialOnly() && probe.Identity.Residential == "hosting" {
		return false
	}
	oldHost, oldIP := t.Node.HostName, t.ExitIP
	if !m.adoptNetwork(t, probe, policy) {
		return false
	}
	if err := m.saveState(); err != nil {
		// Never change a panel binding without its persisted recovery marker.
		m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: "binding_failed", Reason: "切换状态未保存，等待重试", Country: policy.Country})
		t.pending = &pendingBinding{oldHost: oldHost, oldIP: oldIP, reason: reason, attempts: 1}
		return true
	}
	m.beginBinding(t, oldHost, oldIP, reason, false)
	return true
}

// Caller holds t.opMu and owns the probe. The probe lease now owns the
// retired namespace and process, so its deferred cleanup cannot kill the winner.
func (m *Manager) adoptNetwork(t, probe *Tunnel, policy SelectionPolicy) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tunnels[t.Slot] != t || m.probes[probe.Slot] != probe || t.cancelled.Load() || !probe.staged || probe.cancelled.Load() || t.pending != nil {
		return false
	}
	if policy.Country != probe.Identity.Country || probe.ExitIP == "" || probe.ExitIP != probe.Identity.IP {
		return false
	}
	t.egressReady.Store(false)
	t.healthGateClosed.Store(false)
	oldID, newID := t.networkSlot(), probe.networkSlot()
	t.netSlot.Store(int32(newID))
	probe.netSlot.Store(int32(oldID))
	t.ovpn, probe.ovpn = probe.ovpn, t.ovpn
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prevHost = t.Node.HostName
	t.Node, probe.Node = probe.Node, t.Node
	t.Identity, t.ExitIP, t.lastVerifiedIP = probe.Identity, probe.ExitIP, probe.ExitIP
	t.Since = time.Now()
	t.Risk = probe.Risk
	t.riskMustRotate.Store(false)
	t.nextRiskCheck = time.Time{}
	t.LastDiagnostics = TunnelDiagnostics{}
	if policy.Region == "" && policy.RegionCode == "" {
		policy.Region, policy.RegionCode = probe.Identity.Region, probe.Identity.RegionCode
	}
	t.Policy = policy
	return true
}
