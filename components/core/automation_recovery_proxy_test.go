package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAutomationPrivateRecoveryProxyDenied(t *testing.T) {
	for _, path := range []string{"/api/modules/admin/automation-recovery", "/api/modules/admin/automation-recovery/", "/api/modules/admin//automation-recovery", "/api/modules/admin/./automation-recovery"} {
		for _, method := range []string{"GET", "POST"} {
			req := httptest.NewRequest(method, path, nil)
			req.Header.Set(adminMutationAuthorizationHeader, adminMutationAuthorizationValue)
			w := httptest.NewRecorder()
			proxyModuleAPI(w, markAdminMutationAuthorized(req))
			if w.Code != http.StatusNotFound {
				t.Fatalf("%s %s = %d", method, path, w.Code)
			}
		}
	}
}
