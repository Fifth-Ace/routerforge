package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServerManagerProxyReadOnly(t *testing.T) {
	if moduleSockets["server-manager"][0] != "/opt/var/run/routerforge-server-manager.sock" || modulePackageNames["server-manager"] != "routerforge-server-manager" || moduleMutationAPI("server-manager") {
		t.Fatal("server manager module contract")
	}
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		w := httptest.NewRecorder()
		proxyModuleAPI(w, httptest.NewRequest(method, "/api/modules/server-manager/devices", nil))
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatal(method, w.Code)
		}
	}
}
