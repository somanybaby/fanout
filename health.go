package main

import (
	"fmt"
	"log"
	"syscall"
	"time"
)

const (
	healthInterval       = 30 * time.Second
	healthFailures       = 5
	healthTimeout        = 10 * time.Second
	healthRecoveryReason = "连续五次健康检查失败"
)

type healthStreak struct {
	count  int
	since  time.Time
	detail string
}

func (h *healthStreak) record(detail string, now time.Time) bool {
	if detail == "" {
		*h = healthStreak{}
		return false
	}
	if h.count == 0 {
		h.since = now
	}
	h.count++
	h.detail = detail
	return h.count >= healthFailures
}

func (h healthStreak) reason() string {
	if h.detail == "" {
		return healthRecoveryReason
	}
	return fmt.Sprintf("连续 %d 次健康检查失败，最近一次为%s", h.count, h.detail)
}

// A slow exit must not delay checks on other countries, or stack up workers.
func (m *Manager) WatchHealth() {
	for range time.Tick(healthInterval) {
		for _, t := range m.Tunnels() {
			if t.checking.CompareAndSwap(false, true) {
				go func() {
					defer t.checking.Store(false)
					m.healthTick(t)
				}()
			}
		}
	}
}

func (m *Manager) healthTick(t *Tunnel) {
	if !t.opMu.TryLock() {
		return
	}
	if t.Status != "up" || t.cancelled.Load() || t.selectionPolicy().ProbeOnly {
		t.opMu.Unlock()
		return
	}
	if t.pending != nil {
		m.retryBinding(t)
		t.opMu.Unlock()
		return
	}
	if !t.egressReady.Load() && !t.healthGateClosed.Load() {
		// Policy/administrative pauses are not network failures.
		t.health = healthStreak{}
		t.opMu.Unlock()
		m.maybeCheckRisk(t)
		return
	}
	detail := m.healthDetail(t)
	if detail == "" && t.awaitingHealth != nil {
		m.finishBinding(t, t.awaitingHealth)
	}
	due := t.health.record(detail, time.Now())
	if detail != "" {
		log.Printf("出口 %d 健康检查失败 %d 次，%s", t.Slot, t.health.count, detail)
		if due {
			m.reconnectLocked(t, t.Node.HostName)
			return
		}
		t.opMu.Unlock()
		return
	}
	t.opMu.Unlock()
	m.maybeCheckRisk(t)
	m.maybeRotate(t)
}

func (m *Manager) healthDetail(t *Tunnel) string {
	probe := t
	if !t.egressReady.Load() {
		private, closeProbe, err := t.privateProbe()
		if err != nil {
			return "本地私有探测连接创建失败"
		}
		defer closeProbe()
		probe = private
	}
	socks, got := probeSOCKSExit(probe)
	web := ProbeResult{Detail: "未执行 HTTPS 检测"}
	if socks.OK && got == t.ExitIP {
		web = probeWeb(probe)
	}
	return m.recordHealth(t, socks, got, web)
}

func (m *Manager) recordHealth(t *Tunnel, socks ProbeResult, got string, web ProbeResult) string {
	blocked := m.selection != nil && m.selection.blocked(got)
	if blocked || (got != "" && (got != t.ExitIP || !socks.OK)) {
		t.egressReady.Store(false)
		t.healthGateClosed.Store(true)
		if blocked {
			socks.Detail = "当前出口 IP 已排除"
		} else if socks.OK {
			socks.Detail = "实际出口 IP 发生变化"
		}
		socks.OK = false
	}
	healthy := socks.OK && got != "" && got == t.ExitIP && web.OK
	if healthy && t.healthGateClosed.Load() && t.pending == nil && m.tunnelActive(t) && !(t.selectionPolicy().Mode == "strict" && t.riskMustRotate.Load()) {
		t.egressReady.Store(true)
		t.healthGateClosed.Store(false)
	}
	m.quality.record(t.Node.HostName, healthy, socks.LatencyMS)
	t.mu.Lock()
	t.LastDiagnostics = TunnelDiagnostics{CheckedAt: time.Now(), SOCKS: socks, HTTPS: web, Identity: t.Identity, Scope: "server_local"}
	t.mu.Unlock()
	if healthy {
		return ""
	}
	if !socks.OK && socks.Detail != "" {
		return socks.Detail
	}
	if web.Detail != "" {
		return web.Detail
	}
	return "出口核验失败"
}

// reconnect 就地把一条隧道换到别的节点上，保持槽位与端口不变，
// 这样已经分发出去的客户端配置仍然可用。
//
// oldHost 必须是本次重连前那条隧道真正绑着的节点名。调用方若已经
// 改过 t.Node（比如手动换节点），就要把改之前的名字传进来，
// 否则 rebind 找不到旧绑定，入站会掉成孤儿。
func (m *Manager) reconnect(t *Tunnel, oldHost string) {
	if !t.opMu.TryLock() {
		return
	}
	m.reconnectLocked(t, oldHost)
}

func (m *Manager) reconnectLocked(t *Tunnel, oldHost string) {
	if t.pending != nil || t.Status != "up" {
		t.opMu.Unlock()
		return
	}
	if time.Since(t.lastRecoveryAttempt) < time.Minute {
		t.opMu.Unlock()
		return
	}
	t.lastRecoveryAttempt = time.Now()
	// HTTP failure alone does not prove the VPN process is dead. Keep it and
	// its routes intact until a replacement passes the normal admission gates.
	if t.ovpn != nil && t.ovpn.Process != nil && t.ovpn.Process.Signal(syscall.Signal(0)) == nil {
		p := t.selectionPolicy()
		if p.Mode == "strict" {
			m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: "recovery_wait", Reason: "严格锁定：保留原隧道等待恢复，不更换其他 IP", Country: p.Country, OldIP: t.ExitIP})
			t.opMu.Unlock()
			return
		}
		node, err := m.pickSwapTarget(t)
		if err != nil {
			m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: "recovery_wait", Reason: "暂无同国接替候选，保留原隧道等待恢复", Country: p.Country, OldIP: t.ExitIP})
			t.opMu.Unlock()
			return
		}
		m.prepareSwitch(t, node, p, t.health.reason())
		return
	}
	m.launchReconnect(t, oldHost, t.ExitIP, t.health.reason())
}

// Caller holds opMu. Ownership is transferred to the recovery goroutine.
func (m *Manager) launchReconnect(t *Tunnel, oldHost, oldIP, reason string) {
	t.egressReady.Store(false)
	m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: "switch_requested", Reason: reason, Country: t.selectionPolicy().Country, OldIP: oldIP})
	t.Status = "starting"
	t.Err = "正在换节点重连"
	t.ExitIP = ""

	// 动手之前先把"原来绑的是谁"落盘。
	//
	// 换节点是两步：连上新节点、再把入站改绑过来。两步之间崩溃或重启的话，
	// 存盘的隧道已经是新节点、入站却还指着旧节点，那个入站就成了孤儿。
	// 这条线索留在盘上，重启恢复时能照着把它接回来。
	if pending := t.prevHostOf(); pending != "" {
		oldHost = pending
	}
	t.setPrevHost(oldHost)
	if err := m.saveState(); err != nil {
		log.Printf("保存状态失败: %v", err)
	}

	if t.ovpn != nil && t.ovpn.Process != nil {
		_ = t.ovpn.Process.Kill()
		t.ovpn = nil
	}
	t.teardownNetns()

	go func() {
		defer t.opMu.Unlock()
		chosen := t.Node
		t.restoreFirst = &chosen
		defer func() { t.restoreFirst = nil }()
		// 通知延后到 rebind/resync 之后：那两步会把入站改绑到新节点，
		// 提前重建配置会因为入站还指着旧节点名而丢掉路由规则
		m.bringUpPersist(t, false, true)
		if t.Status != "up" {
			return
		}
		m.beginBinding(t, oldHost, oldIP, reason, oldHost == t.Node.HostName)
	}()
}

func (m *Manager) maybeRotate(t *Tunnel) {
	p := t.selectionPolicy()
	if p.Mode == "strict" || p.ProbeOnly {
		return
	}
	if !t.opMu.TryLock() {
		return
	}
	t.mu.Lock()
	highRisk := riskFilterEnabled() && (t.riskMustRotate.Load() || runningRiskHigh(t.Risk))
	t.mu.Unlock()
	scheduled := p.RotateMinutes > 0 && time.Since(t.Since) >= time.Duration(p.RotateMinutes)*time.Minute
	if t.pending != nil || t.Status != "up" || (!highRisk && !scheduled) || time.Since(t.lastRotationAttempt) < time.Minute {
		t.opMu.Unlock()
		return
	}
	t.lastRotationAttempt = time.Now()
	node, err := m.pickSwapTarget(t)
	if err != nil {
		m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: "rotation_wait", Reason: "暂无其他同国合格候选，保留当前出口", Country: p.Country})
		t.opMu.Unlock()
		return
	}
	reason := "定时轮换：同地区优先、同国备用"
	if highRisk {
		reason = "当前 IP 风险分高于 20，提前轮换：同地区优先、同国备用"
	}
	m.prepareSwitch(t, node, p, reason)
}

func runningRiskHigh(r RiskAssessment) bool { return r.Score != nil && *r.Score > 20 }

// Current exits use an hourly review and a separate >20 replacement threshold.
// Candidate admission accepts scores <=20. A failed lookup preserves the exit.
func (m *Manager) maybeCheckRisk(t *Tunnel) {
	if !riskFilterEnabled() || t.selectionPolicy().ProbeOnly || !t.opMu.TryLock() {
		return
	}
	t.mu.Lock()
	due := t.nextRiskCheck
	if due.IsZero() {
		due = t.Risk.CheckedAt.Add(time.Hour)
	}
	if t.Status != "up" || time.Now().Before(due) {
		t.mu.Unlock()
		t.opMu.Unlock()
		return
	}
	t.nextRiskCheck = time.Now().Add(10 * time.Minute)
	t.mu.Unlock()
	go func() {
		defer t.opMu.Unlock()
		m.checkRunningRisk(t)
	}()
}

// Caller holds opMu, keeping the checked IP stable during the lookup.
func (m *Manager) checkRunningRisk(t *Tunnel) {
	r, err := m.risk.assess(t, t.ExitIP)
	p := t.selectionPolicy()
	if err != nil || r.Country != p.Country {
		m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: "risk_check_failed", Reason: "当前 IP 风险查询失败或国家不一致，保留出口并稍后重试", Country: p.Country, OldIP: t.ExitIP})
		return
	}
	t.mu.Lock()
	t.Risk = r
	t.nextRiskCheck = r.CheckedAt.Add(time.Hour)
	t.mu.Unlock()
	high := runningRiskHigh(r)
	wasHigh := t.riskMustRotate.Swap(high)
	if !high && wasHigh && p.Mode == "strict" && !t.egressReady.Load() && t.pending == nil {
		// Only a fresh identity/HTTPS check can reopen the paused strict exit.
		t.healthGateClosed.Store(true)
	}
	reason := fmt.Sprintf("每小时风险复查：%.2f；未高于 20，继续使用", *r.Score)
	if high {
		reason = fmt.Sprintf("每小时风险复查：%.2f，高于 20，等待同地区/同国且不高于 20 的接替 IP", *r.Score)
		if p.Mode == "strict" {
			t.egressReady.Store(false)
			reason += "；严格锁定仅暂停并重试原 IP"
		}
	}
	m.selection.addEvent(SelectionEvent{Slot: t.Slot, Kind: "risk_checked", Reason: reason, Country: p.Country, OldIP: t.ExitIP})
}
