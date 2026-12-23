package main

import "testing"

func TestSpliceFrame(t *testing.T) {
	t.Parallel()
	page := []axNode{{NodeID: "1", BackendDOMNodeId: 10}, {NodeID: "2", ParentID: "1", BackendDOMNodeId: 11}, {NodeID: "3", ParentID: "1", BackendDOMNodeId: 12}}
	frame := []axNode{{NodeID: "1", BackendDOMNodeId: 20}, {NodeID: "2", ParentID: "1", BackendDOMNodeId: 21}}

	got := spliceFrame(page, frame, "F", 11)

	var order []int64
	ids := map[string]bool{}
	for _, n := range got {
		order = append(order, n.BackendDOMNodeId)
		if ids[n.NodeID] {
			t.Fatalf("node id %q used twice", n.NodeID)
		}
		ids[n.NodeID] = true
	}
	want := []int64{10, 11, 20, 21, 12}
	for i := range want {
		if len(order) != len(want) || order[i] != want[i] {
			t.Fatalf("order = %v, want the frame after its element: %v", order, want)
		}
	}
	if got[3].ParentID != got[2].NodeID {
		t.Fatalf("parent link broken: %q != %q", got[3].ParentID, got[2].NodeID)
	}
	if end := spliceFrame(page, frame, "F", 99); end[len(end)-1].BackendDOMNodeId != 21 {
		t.Fatal("a frame with an unlisted element goes at the end")
	}
}
