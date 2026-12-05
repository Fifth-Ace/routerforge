package main

import (
	"net/http/httptest"
	"testing"
)

func TestServerManagerDoctorExactProtectedRoute(t *testing.T) {
	base := "/api/modules/server-manager/network-doctor"
	r := httptest.NewRequest("POST", base, nil)
	if !serverManagerProtectedWrite(r) || moduleMutationBodyLimitForRequest(r, "server-manager") != 64<<10 {
		t.Fatal("doctor route not protected or wrong request bound")
	}
	for _, x := range []struct{ method, path string }{{"GET", base}, {"POST", base + "/"}, {"POST", base + "?x=1"}, {"POST", base + "/other"}} {
		if serverManagerDoctorRequest(httptest.NewRequest(x.method, x.path, nil)) {
			t.Fatalf("unexpected route admitted: %+v", x)
		}
	}
}
