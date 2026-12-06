package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Fifth-Ace/routerforge/internal/platform/contract"
	"github.com/Fifth-Ace/routerforge/internal/platform/policy"
)

type foundationNativeRead func(context.Context, string, string) ([]byte, error)

// Only fixed authenticated local Unix socket endpoints; never a user supplied
// URL, external HTTP request, shell command, or module write.
func foundationReadNative(ctx context.Context, module, target string) ([]byte, error) {
	socket, ok := activeModuleSocket(module)
	if !ok {
		return nil, contract.ErrNativeList
	}
	tr := moduleTransport(socket)
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix"+target, nil)
	if e != nil {
		return nil, contract.ErrNativeList
	}
	req.Header.Set("Accept", "application/json")
	resp, e := client.Do(req)
	if e != nil {
		return nil, contract.ErrNativeList
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, contract.ErrNativeList
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, contract.NativePayloadLimit+1))
	if e != nil || len(b) > contract.NativePayloadLimit {
		return nil, contract.ErrNativeList
	}
	return b, nil
}
func foundationNativeResolver(ctx context.Context, read foundationNativeRead) contract.NativeListResolver {
	var dns []byte
	var dnsErr error
	dnsRead := false
	return func(ref policy.NativeListReference) (contract.NativeList, error) {
		switch ref.Module {
		case "dns":
			if !dnsRead {
				dnsRead = true
				dns, dnsErr = read(ctx, "dns-router", "/v1/config")
			}
			if dnsErr != nil {
				return contract.NativeList{}, contract.ErrNativeList
			}
			return contract.DNSNativeList(dns, ref.Name)
		case "nfqws":
			b, e := read(ctx, "nfqws-manager", "/v1/list?"+url.Values{"name": []string{ref.Name}}.Encode())
			if e != nil {
				return contract.NativeList{}, contract.ErrNativeList
			}
			return contract.NFQWSNativeList(b, ref.Name)
		}
		return contract.NativeList{}, contract.ErrNativeList
	}
}

// A bounded user-initiated check. It returns a candidate pin, never edits the
// catalogue. Stale pins are deliberately not updated by the server.
func registerFoundationNative(mux *http.ServeMux, s *contract.Store, read foundationNativeRead) {
	registerFoundationNativeInventory(mux, read)
	mux.HandleFunc(foundationPath+"/native-reference", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowedJSON(w, http.MethodGet)
			return
		}
		q := r.URL.Query()
		if len(q) != 1 || len(q["ref"]) != 1 || len(q.Get("ref")) > 253 {
			writeAuthJSON(w, 400, map[string]string{"error": "INVALID_QUERY"})
			return
		}
		ref, ok := policy.ParseNativeListReference(q.Get("ref"))
		if !ok {
			writeAuthJSON(w, 400, map[string]string{"error": "INVALID_REFERENCE"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		list, e := foundationNativeResolver(ctx, read)(ref)
		if e != nil {
			writeAuthJSON(w, 409, map[string]string{"error": "NATIVE_LIST_UNAVAILABLE_OR_UNSUPPORTED"})
			return
		}
		status := "unpinned"
		if ref.SHA256 != "" {
			status = "current"
			if ref.SHA256 != list.SHA256 {
				status = "stale"
			}
		}
		writeAuthJSON(w, 200, map[string]any{"schemaVersion": 1, "ref": ref.Key(), "pin": ref.Pinned(list.SHA256), "sha256": list.SHA256, "count": len(list.Values), "status": status, "scope": "domain-membership-only"})
	})
	mux.HandleFunc(foundationPath+"/native-references", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowedJSON(w, http.MethodGet)
			return
		}
		if r.URL.RawQuery != "" {
			writeAuthJSON(w, 400, map[string]string{"error": "INVALID_QUERY"})
			return
		}
		st, e := s.Get()
		if e != nil {
			foundationError(w, e)
			return
		}
		refs, e := contract.NativeReferenceIndex(st.Current)
		if e != nil {
			foundationError(w, e)
			return
		}
		writeAuthJSON(w, 200, map[string]any{"schemaVersion": 1, "etag": st.Current.ETag, "references": refs})
	})
}

// The inventory exposes only list identifiers and display names. Selecting a
// list still uses the existing native resolver to validate its exact contents.
type foundationNativeChoice struct {
	Ref    string `json:"ref"`
	Name   string `json:"name"`
	Module string `json:"module"`
}

func foundationNativeChoices(module string, raw []byte) ([]foundationNativeChoice, error) {
	if len(raw) > contract.NativePayloadLimit {
		return nil, contract.ErrNativeList
	}
	type row struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var rows []row
	switch module {
	case "dns":
		var p struct {
			Revision string `json:"revision"`
			Config   struct {
				SchemaVersion int   `json:"schema_version"`
				Lists         []row `json:"lists"`
			} `json:"config"`
		}
		if json.Unmarshal(raw, &p) != nil || p.Revision == "" || p.Config.SchemaVersion != 1 {
			return nil, contract.ErrNativeList
		}
		rows = p.Config.Lists
	case "nfqws":
		var p struct {
			Lists []row `json:"lists"`
		}
		if json.Unmarshal(raw, &p) != nil || p.Lists == nil {
			return nil, contract.ErrNativeList
		}
		rows = p.Lists
	default:
		return nil, contract.ErrNativeList
	}
	out := []foundationNativeChoice{}
	seen := map[string]bool{}
	for _, r := range rows {
		id := r.ID
		if module == "nfqws" {
			id = r.Name
		}
		ref, ok := policy.ParseNativeListReference(module + "." + id)
		if !ok || ref.SHA256 != "" || seen[ref.Key()] {
			continue
		}
		seen[ref.Key()] = true
		name := strings.TrimSpace(r.Name)
		if name == "" || len(name) > 160 {
			name = id
		}
		out = append(out, foundationNativeChoice{Ref: ref.Key(), Name: name, Module: module})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ref < out[j].Ref })
	return out, nil
}

func registerFoundationNativeInventory(mux *http.ServeMux, read foundationNativeRead) {
	mux.HandleFunc(foundationPath+"/native-lists", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowedJSON(w, http.MethodGet)
			return
		}
		if r.URL.RawQuery != "" {
			writeAuthJSON(w, 400, map[string]string{"error": "INVALID_QUERY"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		out := []foundationNativeChoice{}
		sources := map[string]string{}
		for _, source := range []struct{ module, native, path string }{{"dns", "dns-router", "/v1/config"}, {"nfqws", "nfqws-manager", "/v1/status"}} {
			sources[source.module] = "unavailable"
			b, err := read(ctx, source.native, source.path)
			if err != nil {
				continue
			}
			choices, err := foundationNativeChoices(source.module, b)
			if err != nil {
				continue
			}
			out = append(out, choices...)
			sources[source.module] = "ready"
		}
		writeAuthJSON(w, 200, map[string]any{"schemaVersion": 1, "lists": out, "sources": sources})
	})
}
