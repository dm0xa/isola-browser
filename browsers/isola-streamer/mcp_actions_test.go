package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestKeyKnown(t *testing.T) {
	for _, k := range []string{"Enter", "Tab", "Escape", "ArrowDown", "PageDown", "Backspace", "ctrl+a", "shift+Tab", "a", "7"} {
		if !keyKnown(k) {
			t.Errorf("%q should be a known key", k)
		}
	}
	for _, k := range []string{"Enterr", "ctrl+NoSuchKey", "F99"} {
		if keyKnown(k) {
			t.Errorf("%q should be rejected", k)
		}
	}
}

func post(t *testing.T, h http.HandlerFunc, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
	return rec
}

func TestMCPActionValidation(t *testing.T) {
	cases := []struct {
		name string
		h    http.HandlerFunc
		body string
		want int
	}{
		{"key missing", mcpKeyHandler, `{}`, http.StatusBadRequest},
		{"key unknown", mcpKeyHandler, `{"key":"Enterr"}`, http.StatusBadRequest},
		{"key stale ref", mcpKeyHandler, `{"key":"Enter","ref":"e999999"}`, http.StatusBadRequest},
		{"scroll without delta", mcpScrollHandler, `{}`, http.StatusBadRequest},
		{"tabs bad action", mcpTabsHandler, `{"action":"explode"}`, http.StatusBadRequest},
		{"tabs switch without id", mcpTabsHandler, `{"action":"switch"}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		if got := post(t, tc.h, tc.body).Code; got != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestMCPTabsListsRunnerTabs(t *testing.T) {
	tabMu.Lock()
	saved := runnerTabs
	runnerTabs = []tabInfo{{ID: 1, URL: "https://a.example/", Title: "A", Active: true}, {ID: 2, URL: "https://b.example/"}}
	tabMu.Unlock()
	t.Cleanup(func() {
		tabMu.Lock()
		runnerTabs = saved
		tabMu.Unlock()
	})

	rec := httptest.NewRecorder()
	mcpTabsHandler(rec, httptest.NewRequest(http.MethodGet, "/tabs", nil))
	var out struct {
		Tabs []tabInfo `json:"tabs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Tabs) != 2 || !out.Tabs[0].Active {
		t.Fatalf("tabs = %s (%v)", rec.Body.String(), err)
	}
}

// A tab command with no runner socket must fail visibly, not report ok.
func TestMCPTabsWithoutRunnerFails(t *testing.T) {
	if rec := post(t, mcpTabsHandler, `{"action":"back"}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503 when the runner control socket is down", rec.Code)
	}
}

func TestMCPTabsEmptyIsList(t *testing.T) {
	tabMu.Lock()
	saved := runnerTabs
	runnerTabs = nil
	tabMu.Unlock()
	t.Cleanup(func() {
		tabMu.Lock()
		runnerTabs = saved
		tabMu.Unlock()
	})
	rec := httptest.NewRecorder()
	mcpTabsHandler(rec, httptest.NewRequest(http.MethodGet, "/tabs", nil))
	if got := strings.TrimSpace(rec.Body.String()); got != `{"tabs":[]}` {
		t.Fatalf("empty tabs = %s", got)
	}
}
