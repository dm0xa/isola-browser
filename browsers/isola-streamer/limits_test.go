package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLimitsHandler(t *testing.T) {
	get := func() string {
		w := httptest.NewRecorder()
		limitsHandler(w, httptest.NewRequest(http.MethodGet, "/limits", nil))
		return strings.TrimSpace(w.Body.String())
	}
	t.Setenv("ISOLA_STRICT_CERTS", "")
	t.Setenv("ISOLA_ALLOWED_SITES", "")
	if got := get(); got != `{"allowed_sites":null,"strict_certs":false}` {
		t.Errorf("hostile session: %s", got)
	}
	t.Setenv("ISOLA_STRICT_CERTS", "1")
	t.Setenv("ISOLA_ALLOWED_SITES", "example.com,shop.test")
	if got := get(); got != `{"allowed_sites":["example.com","shop.test"],"strict_certs":true}` {
		t.Errorf("restricted session: %s", got)
	}
}
