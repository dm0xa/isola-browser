package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func resetSnapshotRefs(t *testing.T) {
	t.Helper()
	reset := func() {
		snapshotMu.Lock()
		snapshotRefs, snapshotIDs, snapshotSeq, snapshotDoc = map[string]int64{}, map[int64]string{}, 0, ""
		snapshotMu.Unlock()
	}
	reset()
	t.Cleanup(reset)
}

func axButtons(ids ...int) json.RawMessage {
	var parts []string
	for _, id := range ids {
		parts = append(parts, fmt.Sprintf(`{"backendDOMNodeId":%d,"role":{"value":"button"},"name":{"value":"B%d"}}`, id, id))
	}
	return json.RawMessage(`{"nodes":[` + strings.Join(parts, ",") + `]}`)
}

func refsByName(t *testing.T, raw json.RawMessage, doc string) map[string]string {
	t.Helper()
	nodes, err := compactAXTree(raw, doc)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, n := range nodes {
		out[n.Name] = n.Ref
	}
	return out
}

func TestRefsAreStableAndNeverReused(t *testing.T) {
	resetSnapshotRefs(t)
	first := refsByName(t, axButtons(10, 20), "doc1")
	// A banner appears first and button 10 goes away.
	second := refsByName(t, axButtons(30, 20), "doc1")
	if second["B20"] != first["B20"] {
		t.Errorf("B20 was %s, now %s: a ref must survive a re-read", first["B20"], second["B20"])
	}
	if second["B30"] == first["B10"] || second["B30"] == first["B20"] {
		t.Errorf("new element reused ref %s", second["B30"])
	}
	if _, _, err := aimAtRef(first["B10"]); err != errUnknownRef {
		t.Errorf("removed element: err = %v, want unknown ref", err)
	}
	// Another document may repeat backend ids; its elements are still new.
	if third := refsByName(t, axButtons(20), "doc2"); third["B20"] == first["B20"] {
		t.Errorf("ref %s carried over to another document", third["B20"])
	}
}

func TestSnapshotFiltersBeforeLimiting(t *testing.T) {
	var nodes []snapshotNode
	for i := range 500 {
		nodes = append(nodes, snapshotNode{Role: "StaticText", Name: fmt.Sprintf("line %d", i)})
	}
	nodes = append(nodes, snapshotNode{Role: "button", Name: "Checkout"})

	pick := func(raw string) ([]snapshotNode, int) {
		v, _ := url.ParseQuery(raw)
		q, err := parseSnapshotQuery(v)
		if err != nil {
			t.Fatal(err)
		}
		return selectNodes(nodes, q)
	}
	if got, total := pick("contains=CHECK&limit=5"); len(got) != 1 || total != 1 {
		t.Errorf("contains past the first page: %d nodes, total %d", len(got), total)
	}
	if got, total := pick("interactive_only=1"); len(got) != 1 || total != 1 {
		t.Errorf("interactive_only past the first page: %d nodes, total %d", len(got), total)
	}
	if got, total := pick("offset=490&limit=100"); len(got) != 11 || total != 501 || got[0].Name != "line 490" {
		t.Errorf("last page: %d nodes, total %d", len(got), total)
	}
	for _, bad := range []string{"limit=0", "limit=x", "offset=-1"} {
		v, _ := url.ParseQuery(bad)
		if _, err := parseSnapshotQuery(v); err == nil {
			t.Errorf("%s must be rejected", bad)
		}
	}
}

// Typing with no browser attached used to answer ok.
func TestTypeWithoutBrowserFails(t *testing.T) {
	prev := cdpClient
	cdpClient = nil
	t.Cleanup(func() { cdpClient = prev })
	rec := httptest.NewRecorder()
	mcpTypeHandler(rec, httptest.NewRequest(http.MethodPost, "/type", strings.NewReader(`{"text":"x"}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", rec.Code)
	}
}

func TestCompactAXTreeDropsUnnamedGeneric(t *testing.T) {
	raw := json.RawMessage(`{
		"nodes": [
			{"backendDOMNodeId": 1, "role": {"value": "generic"}},
			{"backendDOMNodeId": 2, "role": {"value": "button"}, "name": {"value": "Go"}, "bounds": {"x": 1, "y": 2, "width": 10, "height": 20}}
		]
	}`)
	resetSnapshotRefs(t)
	nodes, err := compactAXTree(raw, "doc")
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 {
		t.Fatalf("nodes = %d, want 1", len(nodes))
	}
	if nodes[0].Ref != "e1" || nodes[0].Role != "button" || nodes[0].Name != "Go" {
		t.Fatalf("unexpected node: %+v", nodes[0])
	}
	snapshotMu.Lock()
	id := snapshotRefs["e1"]
	snapshotMu.Unlock()
	if id != 2 {
		t.Errorf("backend id = %d, want 2", id)
	}
}

func TestKeepAXNode(t *testing.T) {
	if keepAXNode("generic", "", "") {
		t.Error("generic with no name should be dropped")
	}
	if !keepAXNode("link", "Home", "") {
		t.Error("named link should be kept")
	}
}

func TestSnapshotReportsState(t *testing.T) {
	resetSnapshotRefs(t)
	nodes, err := compactAXTree(json.RawMessage(`{"nodes":[
		{"backendDOMNodeId":1,"role":{"value":"radio"},"properties":[{"name":"checked","value":{"value":"true"}}]},
		{"backendDOMNodeId":2,"role":{"value":"checkbox"},"properties":[{"name":"focusable","value":{"value":true}},{"name":"checked","value":{"value":"false"}},{"name":"disabled","value":{"value":true}}]},
		{"backendDOMNodeId":3,"role":{"value":"checkbox"},"properties":[{"name":"checked","value":{"value":"mixed"}}]},
		{"backendDOMNodeId":4,"role":{"value":"option"},"properties":[{"name":"selected","value":{"value":true}}]},
		{"backendDOMNodeId":5,"role":{"value":"tab"},"properties":[{"name":"selected","value":{"value":false}}]}]}`), "doc")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"checked", "not checked, disabled", "partly checked", "selected", ""} {
		if nodes[i].State != want {
			t.Errorf("node %d: state %q, want %q", i, nodes[i].State, want)
		}
	}
}

func TestTypedFieldShows(t *testing.T) {
	for _, c := range []struct {
		field typedField
		text  string
		whole bool
		want  bool
	}{
		{typedField{Value: "Kettle 100", Length: 10}, "Kettle", true, false}, // the old value, not yet replaced
		{typedField{Value: "Kettle", Length: 6}, "Kettle", true, true},
		{typedField{Value: "a@b.com.au", Length: 10}, ".au", false, true},
		{typedField{Hidden: true, Length: 3}, "hunter2", true, false},
		{typedField{Hidden: true, Length: 7}, "hunter2", true, true},
		{typedField{Value: "\U0001F44D", Length: 2}, "\U0001F44D", true, true},
		{typedField{Value: "x", Length: 1}, "", true, false},
		{typedField{}, "", true, true},
	} {
		if got := c.field.shows(c.text, c.whole); got != c.want {
			t.Errorf("%+v shows(%q, %v) = %v", c.field, c.text, c.whole, got)
		}
	}
}

func TestSnapshotLeavesOutRepeatedText(t *testing.T) {
	resetSnapshotRefs(t)
	nodes, err := compactAXTree(json.RawMessage(`{"nodes":[
		{"nodeId":"1","backendDOMNodeId":1,"role":{"value":"RootWebArea"},"name":{"value":"Shop news"}},
		{"nodeId":"2","parentId":"1","backendDOMNodeId":2,"role":{"value":"link"},"name":{"value":"Read the docs"}},
		{"nodeId":"3","parentId":"2","backendDOMNodeId":3,"role":{"value":"generic"}},
		{"nodeId":"4","parentId":"3","backendDOMNodeId":4,"role":{"value":"StaticText"},"name":{"value":"docs "}},
		{"nodeId":"5","parentId":"1","backendDOMNodeId":5,"role":{"value":"StaticText"},"name":{"value":"news"}},
		{"nodeId":"6","parentId":"1","backendDOMNodeId":6,"role":{"value":"button"},"name":{"value":"Close"}},
		{"nodeId":"7","parentId":"6","backendDOMNodeId":7,"role":{"value":"StaticText"},"name":{"value":"3 unread"}},
		{"nodeId":"8","parentId":"1","backendDOMNodeId":8,"role":{"value":"textbox"},"name":{"value":"Search"},"value":{"value":"red shoes"}},
		{"nodeId":"9","parentId":"8","backendDOMNodeId":9,"role":{"value":"StaticText"},"name":{"value":"red shoes"}},
		{"nodeId":"10","parentId":"1","backendDOMNodeId":10,"role":{"value":"ListMarker"},"name":{"value":"• "}},
		{"nodeId":"11","parentId":"1","backendDOMNodeId":11,"role":{"value":"ListMarker"},"name":{"value":"2. "}},
		{"nodeId":"12","parentId":"1","backendDOMNodeId":12,"role":{"value":"StaticText"},"name":{"value":" "}}]}`), "doc")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range nodes {
		got = append(got, n.Role+" "+strings.TrimSpace(n.Name))
	}
	want := "RootWebArea Shop news|link Read the docs|StaticText news|button Close|StaticText 3 unread|textbox Search|ListMarker 2."
	if strings.Join(got, "|") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, "|"), want)
	}
}
