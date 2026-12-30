package main

import (
	"encoding/json"
	"testing"
)

func TestMigrationExchange(t *testing.T) {
	for _, operation := range []string{"resume", "verify", "restart", "cleanup"} {
		t.Run(operation, func(t *testing.T) {
			testMigrationExchange(t, operation)
		})
	}
}

func testMigrationExchange(t *testing.T, operation string) {
	for _, scenario := range []int{0, 1, 2, 3, 4} {
		fail := scenario > 0
		calls := 0
		discarded := false
		result := migrationExchange(operation, "job", binding{Host: "source.example", ConnectionID: "rfs-source"}, "192.0.2.2", func(source bool, req map[string]any) managementResult {
			if req["action"] == "migration-capabilities" {
				if !source {
					t.Fatal(req)
				}
				return managementResult{OK: true, Result: json.RawMessage([]byte("{\"scopedTransport\":true}"))}
			}
			if req["action"] == "migration-discard" {
				if source || req["ticket"] != "t" {
					t.Fatal(req)
				}
				discarded = true
				return managementResult{OK: true}
			}
			calls++
			if req["token"] != nil || req["password"] != nil || req["privateKey"] != nil {
				t.Fatal("credential forwarded")
			}
			switch calls {
			case 1:
				if source || req["action"] != "migration-issue" {
					t.Fatal(req)
				}
				return managementResult{OK: true, Result: json.RawMessage(`{"scoped":true,"ticket":"t","public":"key"}`)}
			case 2:
				if scenario == 3 {
					return managementError("MIGRATION_LISTENER_FAILED", false)
				}
				if !source || req["public"] != "key" || req["ticket"] != nil || req["destination"] != "192.0.2.2" {
					t.Fatal(req)
				}
				return managementResult{OK: true, Result: json.RawMessage(`{"port":5000,"lease":"l","hostKey":"host"}`)}
			case 3:
				if source || req["action"] != "migration-"+operation || req["id"] != "job" || req["host"] != "source.example" || req["ticket"] != "t" {
					t.Fatal(req)
				}
				if scenario == 4 {
					return managementError("MANAGEMENT_OUTCOME_UNKNOWN", true)
				}
				if fail {
					return managementError("MIGRATION_SSH_TIMEOUT", false)
				}
			case 4:
				if scenario == 2 {
					return managementError("offline", true)
				}
				if !source || req["action"] != "migration-revoke" || req["lease"] != "l" {
					t.Fatal(req)
				}
			}
			return managementResult{OK: true, Result: json.RawMessage([]byte("{\"revoked\":true}"))}
		})
		if scenario == 2 && result.Error != "MIGRATION_SSH_TIMEOUT / MIGRATION_CLEANUP_FAILED" {
			t.Fatal(result)
		}
		if scenario == 4 {
			if discarded || calls != 3 || !result.Uncertain || result.Error != "MANAGEMENT_OUTCOME_UNKNOWN" {
				t.Fatal(result, calls, discarded)
			}
			continue
		}
		if discarded != fail {
			t.Fatal("unexpected ticket cleanup")
		}
		if scenario == 3 {
			if calls != 2 || result.Error != "MIGRATION_LISTENER_FAILED" {
				t.Fatal(result, calls)
			}
			continue
		}
		if result.OK == fail || (fail && calls != 4) || (!fail && calls != 3) {
			t.Fatal(result, calls)
		}
	}
}
