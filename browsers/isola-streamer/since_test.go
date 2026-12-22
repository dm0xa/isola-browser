package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An agent invited halfway must not read what was loaded before it came, in any
// of the views of the network log.
func TestSinceHidesEarlierTraffic(t *testing.T) {
	netMu.Lock()
	savedReq, savedOrder, savedOrdered := netRequests, netOrder, netOrdered
	netRequests = map[string]*netRequest{
		"a": {id: "a", url: "https://bank.test/private", typ: "Document", status: 200, startedAt: 1000, originHost: "bank.test", posture: &postureReport{}},
		"b": {id: "b", url: "https://shop.test/", typ: "Document", status: 200, startedAt: 2000, originHost: "shop.test", posture: &postureReport{}},
	}
	netOrder, netOrdered = []string{"a", "b"}, nil
	netMu.Unlock()
	cookieMu.Lock()
	savedCookies := cookieBuffer
	cookieBuffer = []cookieEntry{{Domain: "bank.test", Name: "_ga", setAt: 1000}, {Domain: "shop.test", Name: "_fbp", setAt: 2000}}
	cookieMu.Unlock()
	t.Cleanup(func() {
		netMu.Lock()
		netRequests, netOrder, netOrdered = savedReq, savedOrder, savedOrdered
		netMu.Unlock()
		cookieMu.Lock()
		cookieBuffer = savedCookies
		cookieMu.Unlock()
	})

	for path, h := range map[string]http.HandlerFunc{
		"/network": networkDumpHandler, "/posture": postureHandler, "/trackers": trackersHandler,
	} {
		get := func(query string) *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			h(w, httptest.NewRequest(http.MethodGet, path+query, nil))
			return w
		}
		if w := get(""); !strings.Contains(w.Body.String(), "bank.test") || w.Header().Get("X-Isola-Since") != "" {
			t.Errorf("%s without since: %s", path, w.Body)
		}
		w := get("?since=1500")
		if strings.Contains(w.Body.String(), "bank.test") || !strings.Contains(w.Body.String(), "shop.test") {
			t.Errorf("%s: %s", path, w.Body)
		}
		if w.Header().Get("X-Isola-Since") != "1500" {
			t.Errorf("%s does not confirm the limit", path)
		}
	}
	w := httptest.NewRecorder()
	graphHandler(w, httptest.NewRequest(http.MethodGet, "/graph.png?since=1500", nil))
	if w.Code != http.StatusOK || w.Header().Get("X-Isola-Since") != "1500" {
		t.Errorf("graph: %d %v", w.Code, w.Header())
	}
}
