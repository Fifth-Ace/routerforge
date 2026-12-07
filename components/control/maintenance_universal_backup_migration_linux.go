//go:build linux

package main

import (
	"net/http"
	"strconv"

	ub "github.com/Fifth-Ace/routerforge/internal/platform/universalbackup"
)

// Results are bound to the last completed inspect job; avoid serializing a
// package inventory on every status poll. No key or raw package DB is exposed.
func (s *universalBackupService) migrationPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	offset, e := strconv.Atoi(q.Get("offset"))
	if len(q) != 2 || len(q["id"]) != 1 || len(q["offset"]) != 1 || e != nil || offset < 0 {
		writeJSON(w, 400, map[string]string{"error": "INVALID_QUERY"})
		return
	}
	s.mu.Lock()
	if s.cancel != nil || s.job.Kind != "inspect" || s.job.ID != q.Get("id") || s.job.Migration == nil || s.job.Result == nil || offset > len(s.migration) {
		s.mu.Unlock()
		writeJSON(w, 409, map[string]string{"error": "BACKUP_PREVIEW_EXPIRED"})
		return
	}
	total := len(s.migration)
	end := offset + 100
	if end > total {
		end = total
	}
	rows := append([]ub.MigrationRow{}, s.migration[offset:end]...)
	s.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"rows": rows, "total": total, "offset": offset})
}
