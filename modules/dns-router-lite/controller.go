package lite

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	dr "github.com/Fifth-Ace/routerforge/modules/dns-router-runtime"
)

// A listener can fail while the management process remains alive. Supervision
// covers process death; this loop separately restores only the applied engine.
func (m *Manager) controllerTick(ctx context.Context) (err error) {
	if !m.operations.TryLock() {
		return nil
	}
	defer m.operations.Unlock()
	m.mu.Lock()
	s := m.intent
	eng := m.engine
	maintenance := m.maintenance
	attempts := m.recoveryAttempts
	nativeEnabled := m.native.Enabled
	retryNative := nativeEnabled && (m.nativeRetries < 4 || !time.Now().Before(m.nativeRetryAt)) && (m.nativeError != "" || m.nativeVerifiedAt.IsZero())
	checkNative := nativeEnabled && len(m.native.Owned) > 0 && !m.nativeVerifiedAt.IsZero() && time.Since(m.nativeVerifiedAt) >= time.Minute
	m.mu.Unlock()
	if !s.ServiceEnabled || maintenance {
		return nil
	}
	defer func() {
		if err != nil {
			m.mu.Lock()
			m.recoveryAttempts++
			m.lastError = fmt.Sprintf("listener recovery attempt %d: %v", m.recoveryAttempts, err)
			if m.recoveryAttempts == 1 || m.recoveryAttempts%6 == 0 {
				log.Printf("RF_DNS_LISTENER: %s", m.lastError)
			}
			m.mu.Unlock()
		}
	}()
	var failure error
	if eng != nil {
		// A temporary topology discovery failure does not imply a dead listener.
		// Still revalidate the service against a successfully discovered LAN plan.
		plan := eng.readinessPlan()
		if s.InterceptionEnabled && !nativeEnabled && m.Gate != nil {
			if next, planErr := m.Gate.makePlan(eng.cfg.Service.Listen); planErr == nil {
				plan = next
			}
		}
		failure = eng.GateReady(ctx, eng.cfg.Service.Listen, plan)
		if failure != nil && eng.ListenerReady() {
			// The sockets are still bound.  Keep the applied engine and let the
			// Gate worker retry its own readiness/reconcile path; a probe timeout
			// is not proof that the listener died.
			if s.InterceptionEnabled && !nativeEnabled && m.Gate != nil {
				m.Gate.Notify()
			}
			m.mu.Lock()
			m.lastError = fmt.Sprintf("listener readiness transient: %v", failure)
			m.mu.Unlock()
			return nil
		}
		if failure == nil {
			if s.InterceptionEnabled && !nativeEnabled && m.Gate != nil {
				m.Gate.mu.Lock()
				resumeGate := m.Gate.paused && m.Gate.desired && m.Gate.state != "CONFLICT"
				m.Gate.mu.Unlock()
				if resumeGate {
					// Restore starts the Gate worker on failure. Listener health is independent.
					_ = m.Gate.Restore(ctx, eng.cfg.Service.Listen)
				}
			}
			m.mu.Lock()
			if m.recoveryAttempts > 0 || strings.HasPrefix(m.lastError, "listener readiness transient:") {
				log.Printf("RF_DNS_LISTENER: ACTIVE recovered after %d attempts", m.recoveryAttempts)
				m.recoveryAttempts = 0
				m.lastError = ""
			}
			m.mu.Unlock()
			if retryNative {
				_ = m.reconcileNative(eng.cfg)
			} else if checkNative {
				m.checkNativeInventory(ctx)
			}
			return nil
		}
	} else {
		failure = errors.New("applied listener is not running")
	}
	if attempts == 0 {
		log.Printf("RF_DNS_LISTENER: DEGRADED: %v; interception desired=%t", failure, s.InterceptionEnabled)
	}
	if nativeEnabled {
		if err := m.reconcileNative(dr.Config{}); err != nil {
			return err
		}
	} else if m.Gate != nil {
		if e := m.Gate.Quiesce(ctx); e != nil {
			return fmt.Errorf("engine failed: %v; DNS deactivation blocked: %w", failure, e)
		}
	}
	if err := m.closeEngine(); err != nil {
		return err
	}
	c, err := m.intentStore().Applied(s)
	if err == nil {
		err = m.start(c, s.AppliedRevision, false)
	}

	if err != nil {
		return err
	}
	if s.InterceptionEnabled && !nativeEnabled && m.Gate != nil && m.Gate.Status()["state"] != "CONFLICT" {
		_ = m.Gate.Restore(ctx, c.Service.Listen)
	}
	if nativeEnabled {
		_ = m.reconcileNative(c)
	}
	m.mu.Lock()
	log.Printf("RF_DNS_LISTENER: ACTIVE restarted applied configuration")
	m.recoveryAttempts = 0
	m.lastError = ""
	m.mu.Unlock()
	return nil
}
func (m *Manager) RunController(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check, cancel := context.WithTimeout(ctx, 8*time.Second)
			_ = m.controllerTick(check)
			cancel()
		}
	}
}
