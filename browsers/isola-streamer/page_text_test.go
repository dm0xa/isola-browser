package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSlicePageTextCountsCharacters(t *testing.T) {
	p := pageText{Text: "åäö €uro"}
	slicePageText(&p, pageTextQuery{offset: 2, limit: 3})
	if p.Text != "ö €" || p.Total != 8 || p.Offset != 2 {
		t.Errorf("got %+v", p)
	}
	p = pageText{Text: "abc"}
	if slicePageText(&p, pageTextQuery{offset: 9, limit: 3}); p.Text != "" || p.Offset != 3 {
		t.Errorf("past the end: %+v", p)
	}
}

func TestFindInText(t *testing.T) {
	text := strings.Repeat("å", 500) + "Price: 40" + strings.Repeat("ä", 500) + "price, price"
	got, count := findInText([]rune(text), "PRICE")
	if count != 3 || len(got) != 2 {
		t.Fatalf("count %d, passages %d; the two last matches share one", count, len(got))
	}
	if got[0].Offset != 500 || got[1].Offset != 1009 || !strings.Contains(got[0].Text, "Price: 40") {
		t.Errorf("got %+v", got)
	}
	if _, count := findInText([]rune(strings.Repeat("x ", 5000)), "x"); count != 5000 {
		t.Errorf("count = %d", count)
	}
}

func TestPageTextQuery(t *testing.T) {
	q, err := parsePageTextQuery(url.Values{"limit": {"999999"}, "whole": {"1"}, "find": {" a "}})
	if err != nil || q.limit != pageTextMaxLimit || !q.whole || q.find != "a" {
		t.Errorf("%+v %v", q, err)
	}
	for _, bad := range []string{"limit=0", "limit=x", "offset=-1"} {
		v, _ := url.ParseQuery(bad)
		if _, err := parsePageTextQuery(v); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestBlockedAddressesReachTheReport(t *testing.T) {
	_, _, seq := pageEventsSince(0)
	noteBlocked("https://a.test/")
	noteBlocked("https://a.test/") // Electron reports one click through two events
	noteBlocked("https://b.test/")
	if got, _, _ := pageEventsSince(seq); strings.Join(got, " ") != "https://a.test/ https://b.test/" {
		t.Errorf("blocked = %v", got)
	}
	if _, _, latest := pageEventsSince(seq); latest != seq+3 {
		t.Errorf("latest = %d", latest)
	}
}

func TestNewTabs(t *testing.T) {
	got := newTabs([]tabInfo{{ID: 1}, {ID: 2}}, []tabInfo{{ID: 2}, {ID: 3}})
	if len(got) != 1 || got[0].ID != 3 {
		t.Errorf("got %+v", got)
	}
}

func TestFillAndPointerValidation(t *testing.T) {
	saved := cdpClient
	cdpClient = nil
	t.Cleanup(func() { cdpClient = saved })
	for _, tc := range []struct {
		h    http.HandlerFunc
		body string
		want int
	}{
		{mcpFillHandler, `{"fields":[]}`, http.StatusBadRequest},
		{mcpFillHandler, `{"fields":[{"ref":"e1","value":"x"}]}`, http.StatusServiceUnavailable},
		{mcpClickHandler, `{"x":1}`, http.StatusBadRequest},
		{mcpHoverHandler, `{"x":1,"y":1}`, http.StatusServiceUnavailable},
	} {
		if got := post(t, tc.h, tc.body).Code; got != tc.want {
			t.Errorf("%s: %d, want %d", tc.body, got, tc.want)
		}
	}
	w := httptest.NewRecorder()
	if pageTextHandler(w, httptest.NewRequest(http.MethodGet, "/text", nil)); w.Code != http.StatusServiceUnavailable {
		t.Errorf("text without a browser: %d", w.Code)
	}
}
