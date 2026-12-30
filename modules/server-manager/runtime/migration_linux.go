package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
)

// Only the Server Manager daemon resolves the two independent management
// credentials. Neither peer nor the browser receives the other server's token.
func (m *monitor) migrationToken(s contract.State, dst binding, token string, raw []byte, r *http.Request) managementResult {
	var a struct {
		Action, Source, Operation, ID, Speed, RequestID string
		Defer, SpaceEfficient                           *bool
		DiskExclusions                                  []string
	}
	if json.Unmarshal(raw, &a) != nil || !rfsID.MatchString(a.Source) {
		return managementError("MIGRATION_SOURCE_REQUIRED", false)
	}
	if a.Speed != "" && a.Speed != "auto" && a.Speed != "single" && a.Speed != "fast" {
		return managementError("MIGRATION_OPTIONS", false)
	}
	src, ok := managementBinding(s, a.Source)
	if !ok || src.DeviceID == dst.DeviceID {
		return managementError("MIGRATION_SOURCE_REQUIRED", false)
	}
	sourceToken, err := m.managementStore().load(src)
	if err != nil {
		return managementError("RFS_MANAGEMENT_TOKEN_REQUIRED", false)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	// Do not accept an arbitrary firewall address from the browser.
	destination, err := resolve(ctx, dst.Host)
	if err != nil || !destination.Unmap().Is4() {
		return managementError("MIGRATION_DESTINATION_IP", false)
	}
	return migrationExchange(a.Operation, a.ID, src, destination.Unmap().String(), func(source bool, req map[string]any) managementResult {
		if !source && req["action"] == "migration-"+a.Operation {
			if a.Speed != "" {
				req["speed"] = a.Speed
			}
			if a.Defer != nil {
				req["defer"] = *a.Defer
			}
			if a.SpaceEfficient != nil {
				req["spaceEfficient"] = *a.SpaceEfficient
			}
			if a.DiskExclusions != nil {
				req["diskExclusions"] = a.DiskExclusions
			}
			if a.RequestID != "" {
				req["requestId"] = a.RequestID
			}
		}
		body, _ := json.Marshal(req)
		if req["action"] == "migration-revoke" || req["action"] == "migration-discard" {
			// The browser may already have disconnected. Bound the cleanup RPC independently.
			cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
			defer stop()
			if source {
				return managementCall(cleanup, src, sourceToken, body)
			}
			return managementCall(cleanup, dst, token, body)
		}
		if source {
			return managementCall(ctx, src, sourceToken, body)
		}
		return managementCall(ctx, dst, token, body)
	})
}

func migrationExchange(op, id string, src binding, destination string, send func(bool, map[string]any) managementResult) managementResult {
	switch op {
	case "restart", "verify", "activate", "prepare", "check", "start", "resume", "retry", "return", "source", "cancel", "cleanup":
	default:
		return managementError("MIGRATION_ACTION", false)
	}
	caps := send(true, map[string]any{"action": "migration-capabilities"})
	if !caps.OK {
		return caps
	}
	var capability struct{ ScopedTransport bool }
	if json.Unmarshal(caps.Result, &capability) != nil || !capability.ScopedTransport {
		return managementError("MIGRATION_UPDATE_REQUIRED", false)
	}
	issue := send(false, map[string]any{"action": "migration-issue"})
	if !issue.OK {
		return issue
	}
	var key struct {
		Ticket, Public string
		Scoped         bool
	}
	if json.Unmarshal(issue.Result, &key) != nil || key.Ticket == "" || key.Public == "" {
		return managementError("MIGRATION_KEY_INVALID", false)
	}
	if !key.Scoped {
		return managementError("MIGRATION_UPDATE_REQUIRED", false)
	}
	grant := send(true, map[string]any{"action": "migration-grant", "public": key.Public, "destination": destination})
	if !grant.OK {
		if !send(false, map[string]any{"action": "migration-discard", "ticket": key.Ticket}).OK {
			return managementError(grant.Error+" / MIGRATION_CLEANUP_FAILED", grant.Uncertain)
		}
		return grant
	}
	var lease struct {
		Lease, HostKey string
		Port           int
	}
	if json.Unmarshal(grant.Result, &lease) != nil || lease.Port < 1 || lease.Port > 65535 || lease.HostKey == "" || lease.Lease == "" {
		send(false, map[string]any{"action": "migration-discard", "ticket": key.Ticket})
		if lease.Lease != "" {
			send(true, map[string]any{"action": "migration-revoke", "lease": lease.Lease})
		}
		return managementError("MIGRATION_LEASE_INVALID", false)
	}
	req := map[string]any{"action": "migration-" + op, "host": src.Host, "source": src.ConnectionID, "port": lease.Port, "ticket": key.Ticket, "lease": lease.Lease, "hostKey": lease.HostKey}
	if id != "" {
		req["id"] = id
	}
	result := send(false, req)
	// A timeout can mean the destination already owns the live transport.
	if !result.OK && !result.Uncertain {
		discard := send(false, map[string]any{"action": "migration-discard", "ticket": key.Ticket})
		cleanup := send(true, map[string]any{"action": "migration-revoke", "lease": lease.Lease})
		var ack struct{ Revoked bool }
		if !discard.OK || !cleanup.OK || json.Unmarshal(cleanup.Result, &ack) != nil || !ack.Revoked {
			return managementError(result.Error+" / MIGRATION_CLEANUP_FAILED", false)
		}
	}
	return result
}
