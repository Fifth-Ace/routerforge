package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const dashboardFixture = `{"schemaVersion":1,"active":"home","spaces":[{"id":"home","name":"","profile":"default","tiles":[{"id":"cpu","size":"1x1","x":0,"y":0},{"id":"widget-a","kind":"cpu","size":"2x1","x":1,"y":0,"title":"Other CPU"},{"id":"widget-b","kind":"server-storage","size":"2x2","x":0,"y":1,"source":"server-a","allVolumes":false,"volumes":["mount:/"]}]}]}`

func TestDashboardSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.json")
	handler := dashboardSettings(path, func(*http.Request) bool { return true })
	call := func(method, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "http://router.test/api/settings/dashboard", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "http://router.test")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	if w := call("GET", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"layout":null`) {
		t.Fatalf("initial GET: %d %s", w.Code, w.Body)
	}
	if w := call("POST", strings.Replace(dashboardFixture, `"source":"server-a"`, `"source":"server-a","token":"unexpected"`, 1)); w.Code != http.StatusBadRequest {
		t.Fatalf("unexpected settings field: %d %s", w.Code, w.Body)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if w := call("POST", dashboardFixture); w.Code != http.StatusOK {
			t.Fatalf("POST: %d %s", w.Code, w.Body)
		}
	} else if err := os.WriteFile(path, []byte(dashboardFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if w := call("GET", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"volumes":["mount:/"]`) {
		t.Fatalf("GET saved layout: %d %s", w.Code, w.Body)
	}
}

func TestDashboardVolumeAliases(t *testing.T) {
	raw := strings.Replace(dashboardFixture, `"volumes":`, `"volumeAliases":{"uuid:usb":" Фото ","mount:/":"  "},"volumes":`, 1)
	doc, err := decodeDashboard(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	tile := doc.Spaces[0].Tiles[2]
	if len(tile.VolumeAliases) != 1 || tile.VolumeAliases["uuid:usb"] != "Фото" || tile.Volumes[0] != "mount:/" || tile.Source != "server-a" {
		t.Fatalf("unexpected storage tile: %#v", tile)
	}
}
