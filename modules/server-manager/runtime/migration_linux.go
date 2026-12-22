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
	var a struct{ Action, Source, Operation, ID string }
	if json.Unmarshal(raw, &a) != nil || !rfsID.MatchString(a.Source) {
		return managementError("MIGRATION_SOURCE_REQUIRED", false)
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
	return migrationExchange(a.Operation, a.ID, src, func(source bool, req map[string]any) managementResult {
		body, _ := json.Marshal(req)
		if source {
			return managementCall(ctx, src, sourceToken, body)
		}
		return managementCall(ctx, dst, token, body)
	})
}

func migrationExchange(op, id string, src binding, send func(bool, map[string]any) managementResult) managementResult {
	switch op {
	case "prepare", "check", "start", "resume", "retry", "return", "source", "cancel":
	default:
		return managementError("MIGRATION_ACTION", false)
	}
	issue := send(false, map[string]any{"action": "migration-issue"})
	if !issue.OK {
		return issue
	}
	var key struct{ Ticket, Public string }
	if json.Unmarshal(issue.Result, &key) != nil || key.Ticket == "" || key.Public == "" {
		return managementError("MIGRATION_KEY_INVALID", false)
	}
	grant := send(true, map[string]any{"action": "migration-grant", "public": key.Public})
	if !grant.OK {
		return grant
	}
	var lease struct {
		Lease, HostKey string
		Port           int
	}
	if json.Unmarshal(grant.Result, &lease) != nil || lease.Port < 1 || lease.Port > 65535 || lease.HostKey == "" || lease.Lease == "" {
		return managementError("MIGRATION_LEASE_INVALID", false)
	}
	req := map[string]any{"action": "migration-" + op, "host": src.Host, "source": src.ConnectionID, "port": lease.Port, "ticket": key.Ticket, "lease": lease.Lease, "hostKey": lease.HostKey}
	if id != "" {
		req["id"] = id
	}
	result := send(false, req)
	// A timeout can mean the destination already owns the live transport.
	if !result.OK && !result.Uncertain {
		send(true, map[string]any{"action": "migration-revoke", "lease": lease.Lease})
	}
	return result
}
