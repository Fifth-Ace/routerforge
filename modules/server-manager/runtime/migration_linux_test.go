package main

import (
	"encoding/json"
	"testing"
)

func TestMigrationExchange(t *testing.T) {
	for _, fail := range []bool{false, true} {
		calls := 0
		result := migrationExchange("resume", "job", binding{Host: "source.example", ConnectionID: "rfs-source"}, func(source bool, req map[string]any) managementResult {
			calls++
			if req["token"] != nil || req["password"] != nil || req["privateKey"] != nil {
				t.Fatal("credential forwarded")
			}
			switch calls {
			case 1:
				if source || req["action"] != "migration-issue" {
					t.Fatal(req)
				}
				return managementResult{OK: true, Result: json.RawMessage(`{"ticket":"t","public":"key"}`)}
			case 2:
				if !source || req["public"] != "key" || req["ticket"] != nil {
					t.Fatal(req)
				}
				return managementResult{OK: true, Result: json.RawMessage(`{"port":5000,"lease":"l","hostKey":"host"}`)}
			case 3:
				if source || req["action"] != "migration-resume" || req["id"] != "job" || req["host"] != "source.example" || req["ticket"] != "t" {
					t.Fatal(req)
				}
				if fail {
					return managementError("MIGRATION_STALE", false)
				}
			case 4:
				if !source || req["action"] != "migration-revoke" {
					t.Fatal(req)
				}
			}
			return managementResult{OK: true}
		})
		if result.OK == fail || (fail && calls != 4) || (!fail && calls != 3) {
			t.Fatal(result, calls)
		}
	}
}
