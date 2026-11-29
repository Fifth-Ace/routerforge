package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
)

type fixed struct {
	state contract.State
	err   error
}

func (f fixed) Get() (contract.State, error) { return f.state, f.err }
func testCatalogue(t *testing.T) json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile("../../../internal/platform/contract/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Catalog json.RawMessage `json:"catalog"`
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f.Catalog
}
func request(h interface {
	ServeHTTP(http.ResponseWriter, *http.Request)
}, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}
func TestProjectionAndReadOnly(t *testing.T) {
	s := contract.State{Current: contract.Revision{Generation: 8, Catalog: testCatalogue(t)}}
	h := handler(fixed{state: s})
	w := request(h, "GET", "/v1/devices")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var out response
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Generation != 8 || len(out.Devices) != 1 || len(out.Devices[0].Connections) != 1 || out.Devices[0].Connections[0].AdapterID != "rfs-api" {
		t.Fatal(out)
	}
	for _, forbidden := range []string{"vps.example", "credentialRef", "trustProfileRef", "publicPath", "policyObjects", "deviceId"} {
		if strings.Contains(w.Body.String(), forbidden) {
			t.Fatalf("unexpected projection field: %s", forbidden)
		}
	}
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		if w = request(h, method, "/v1/devices"); w.Code != 405 {
			t.Fatal(method, w.Code)
		}
	}
	if w = request(h, "HEAD", "/v1/devices"); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = request(h, "GET", "/v1/devices?host=127.0.0.1"); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w = request(h, "GET", "/v1/ssh"); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w = request(h, "GET", "/v1/health"); w.Code != 200 || !strings.Contains(w.Body.String(), `"monitoring":false`) {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestStoreEmptyAndCorrupt(t *testing.T) {
	p := filepath.Join(t.TempDir(), "catalog.json")
	h := handler(contract.NewStore(p))
	w := request(h, "GET", "/v1/devices")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"devices":[]`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("GET created state")
	}
	if err := os.WriteFile(p, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	w = request(h, "GET", "/v1/devices")
	if w.Code != 503 || !strings.Contains(w.Body.String(), "CATALOG_UNAVAILABLE") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request(handler(fixed{err: errors.New("secret-path")}), "GET", "/v1/devices")
	if w.Code != 503 || strings.Contains(w.Body.String(), "secret-path") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestCommittedCatalogueReadOnly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "catalog.json")
	store := contract.NewStore(p)
	state, err := store.Get()
	if err != nil {
		t.Fatal(err)
	}
	raw := strings.ReplaceAll(string(testCatalogue(t)), `"/api"`, `"/"`)
	preview, err := store.Preview(state.Current.ETag, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	next, changed, err := store.Commit(state.Current.ETag, preview.Candidate.ETag, []byte(raw))
	if err != nil || !changed {
		t.Fatal(err, changed)
	}
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	w := request(handler(contract.NewStore(p)), "GET", "/v1/devices")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var out response
	if err = json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Generation != next.Current.Generation || len(out.Devices) != 1 {
		t.Fatal(out, err)
	}
	after, err := os.ReadFile(p)
	if err != nil || string(before) != string(after) {
		t.Fatal("catalogue changed")
	}
}
