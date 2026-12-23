package main

import (
	"encoding/json"
	"slices"
	"time"
)

// snapshotMaxFrames bounds how many frames one snapshot reads.
const snapshotMaxFrames = 30

type frameTreeNode struct {
	Frame struct {
		ID string `json:"id"`
	} `json:"frame"`
	ChildFrames []frameTreeNode `json:"childFrames"`
}

// spliceFrame puts a frame's nodes after the element that holds it. Node ids
// are per tree, so the frame's are made distinct.
func spliceFrame(nodes, frame []axNode, frameID string, owner int64) []axNode {
	for i := range frame {
		frame[i].NodeID = frameID + ":" + frame[i].NodeID
		if frame[i].ParentID != "" {
			frame[i].ParentID = frameID + ":" + frame[i].ParentID
		}
	}
	at := slices.IndexFunc(nodes, func(n axNode) bool { return n.BackendDOMNodeId == owner })
	if at < 0 {
		at = len(nodes) - 1
	}
	return slices.Insert(nodes, at+1, frame...)
}

// appendFrames adds the content of the page's frames. A cross-site frame runs
// in another process and is not in this tree; it stays reachable by point only.
// A frame that cannot be read is left out rather than failing the snapshot.
func appendFrames(nodes []axNode) []axNode {
	raw, err := cdpClient.callWithResult("Page.getFrameTree", nil, 3*time.Second)
	if err != nil {
		return nodes
	}
	var tree struct {
		FrameTree frameTreeNode `json:"frameTree"`
	}
	if json.Unmarshal(raw, &tree) != nil {
		return nodes
	}
	left := snapshotMaxFrames
	var walk func([]frameTreeNode)
	walk = func(frames []frameTreeNode) {
		for _, f := range frames {
			if left == 0 {
				return
			}
			left--
			var owner struct {
				BackendNodeID int64 `json:"backendNodeId"`
			}
			raw, err := cdpClient.callWithResult("DOM.getFrameOwner", map[string]interface{}{"frameId": f.Frame.ID}, 3*time.Second)
			if err != nil || json.Unmarshal(raw, &owner) != nil {
				continue
			}
			raw, err = cdpClient.callWithResult("Accessibility.getFullAXTree", map[string]interface{}{"frameId": f.Frame.ID}, axTreeTimeout)
			if err != nil {
				continue
			}
			var sub struct {
				Nodes []axNode `json:"nodes"`
			}
			if json.Unmarshal(raw, &sub) != nil {
				continue
			}
			nodes = spliceFrame(nodes, sub.Nodes, f.Frame.ID, owner.BackendNodeID)
			walk(f.ChildFrames)
		}
	}
	walk(tree.FrameTree.ChildFrames)
	return nodes
}
