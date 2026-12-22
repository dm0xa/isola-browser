package orchestrator

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"
)

func TestRestrictedSessionArgs(t *testing.T) {
	t.Parallel()
	if got := restrictedSessionArgs(false, []string{"example.com"}); len(got) != 0 {
		t.Errorf("a hostile session must get no arguments, got %v", got)
	}
	if got, want := restrictedSessionArgs(true, nil), []string{"-e", "ISOLA_STRICT_CERTS=1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	want := []string{"-e", "ISOLA_STRICT_CERTS=1", "-e", "ISOLA_ALLOWED_SITES=example.com,shop.test"}
	if got := restrictedSessionArgs(true, []string{"example.com", "shop.test"}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestConfirmRestricted(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		status int
		body   string
		sites  []string
		ok     bool
	}{
		{"enforced", 200, `{"strict_certs":true,"allowed_sites":["example.com"]}`, []string{"example.com"}, true},
		{"no site list", 200, `{"strict_certs":true}`, nil, true},
		{"older image", 404, `404 page not found`, nil, false},
		{"older image with a catch-all", 200, `ok`, nil, false},
		{"certificates not checked", 200, `{"strict_certs":false,"allowed_sites":["example.com"]}`, []string{"example.com"}, false},
		{"sites missing", 200, `{"strict_certs":true}`, []string{"example.com"}, false},
		{"other sites", 200, `{"strict_certs":true,"allowed_sites":["evil.test"]}`, []string{"example.com"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/limits" {
					t.Errorf("path = %s", r.URL.Path)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			host, portStr, _ := net.SplitHostPort(srv.Listener.Addr().String())
			port, _ := strconv.Atoi(portStr)
			err := (&Orchestrator{}).ConfirmRestricted(context.Background(), host, port, tc.sites)
			if tc.ok && err != nil {
				t.Fatal(err)
			}
			if !tc.ok && !errors.Is(err, ErrModeUnsupported) {
				t.Fatalf("err = %v, want ErrModeUnsupported", err)
			}
		})
	}
}
