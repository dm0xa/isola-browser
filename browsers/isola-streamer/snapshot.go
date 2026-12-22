package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// snapshotDefaultLimit and snapshotMaxLimit bound one /snapshot page. The
	// whole tree is always read and filtered first; total says what was left out.
	snapshotDefaultLimit = 200
	snapshotMaxLimit     = 1000
	axTreeTimeout        = 10 * time.Second
)

// snapshotNode is a compact accessibility node for MCP / automation.
type snapshotNode struct {
	Ref   string `json:"ref"`
	Role  string `json:"role"`
	Name  string `json:"name,omitempty"`
	Value string `json:"value,omitempty"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
	W     int    `json:"w"`
	H     int    `json:"h"`
}

// Refs name one element of one document. A number is never handed out twice, so
// a ref from an earlier page or a removed element fails instead of silently
// naming something else, and re-reading the tree keeps the refs already given.
var (
	snapshotMu   sync.Mutex
	snapshotRefs = map[string]int64{} // ref -> backendDOMNodeId
	snapshotIDs  = map[int64]string{} // backendDOMNodeId -> ref
	snapshotSeq  int
	snapshotDoc  string // document the refs belong to, see documentKey
)

var interactiveRoles = map[string]bool{
	"button": true, "link": true, "textbox": true, "searchbox": true,
	"checkbox": true, "radio": true, "combobox": true, "listbox": true,
	"menuitem": true, "menuitemcheckbox": true, "menuitemradio": true,
	"option": true, "tab": true, "switch": true, "slider": true,
	"spinbutton": true, "treeitem": true,
}

func axValue(v *struct {
	Value any `json:"value"`
}) string {
	if v == nil {
		return ""
	}
	switch val := v.Value.(type) {
	case string:
		return val
	case float64:
		return fmt.Sprintf("%v", val)
	default:
		return ""
	}
}

func keepAXNode(role, name, value string) bool {
	if interactiveRoles[role] {
		return true
	}
	if name != "" || value != "" {
		return true
	}
	return false
}

// compactAXTree returns every node worth reporting and re-keys the ref map to
// them: a node seen before in the same document keeps its ref.
func compactAXTree(raw json.RawMessage, doc string) ([]snapshotNode, error) {
	var tree struct {
		Nodes []struct {
			BackendDOMNodeId int64 `json:"backendDOMNodeId"`
			Role             *struct {
				Value string `json:"value"`
			} `json:"role"`
			Name *struct {
				Value any `json:"value"`
			} `json:"name"`
			Value *struct {
				Value any `json:"value"`
			} `json:"value"`
			Bounds *struct {
				X      float64 `json:"x"`
				Y      float64 `json:"y"`
				Width  float64 `json:"width"`
				Height float64 `json:"height"`
			} `json:"bounds"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, err
	}

	snapshotMu.Lock()
	defer snapshotMu.Unlock()
	known := snapshotIDs
	if doc != snapshotDoc {
		// Backend node ids are only unique within one document's renderer.
		known = nil
	}
	refs := make(map[string]int64)
	ids := make(map[int64]string)
	out := make([]snapshotNode, 0, 256)
	for _, node := range tree.Nodes {
		if node.BackendDOMNodeId == 0 {
			continue
		}
		role := ""
		if node.Role != nil {
			role = node.Role.Value
		}
		name := axValue(node.Name)
		value := axValue(node.Value)
		if !keepAXNode(role, name, value) {
			continue
		}
		ref := ids[node.BackendDOMNodeId]
		if ref == "" {
			ref = known[node.BackendDOMNodeId]
		}
		if ref == "" {
			snapshotSeq++
			ref = fmt.Sprintf("e%d", snapshotSeq)
		}
		refs[ref] = node.BackendDOMNodeId
		ids[node.BackendDOMNodeId] = ref
		sn := snapshotNode{Ref: ref, Role: role, Name: name, Value: value}
		if node.Bounds != nil {
			sn.X = int(node.Bounds.X)
			sn.Y = int(node.Bounds.Y)
			sn.W = int(node.Bounds.Width)
			sn.H = int(node.Bounds.Height)
		}
		out = append(out, sn)
	}
	snapshotRefs, snapshotIDs, snapshotDoc = refs, ids, doc
	return out, nil
}

// snapshotQuery selects a page of nodes: filters first, then offset and limit.
type snapshotQuery struct {
	interactiveOnly bool
	contains        string
	offset, limit   int
}

func parseSnapshotQuery(q url.Values) (snapshotQuery, error) {
	out := snapshotQuery{
		interactiveOnly: q.Get("interactive_only") == "1" || q.Get("interactive_only") == "true",
		contains:        strings.ToLower(strings.TrimSpace(q.Get("contains"))),
		limit:           snapshotDefaultLimit,
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return out, fmt.Errorf("invalid limit")
		}
		out.limit = min(n, snapshotMaxLimit)
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return out, fmt.Errorf("invalid offset")
		}
		out.offset = n
	}
	return out, nil
}

// selectNodes returns the requested page and how many nodes matched in all.
func selectNodes(nodes []snapshotNode, q snapshotQuery) ([]snapshotNode, int) {
	out := make([]snapshotNode, 0, min(len(nodes), q.limit))
	total := 0
	for _, n := range nodes {
		if q.interactiveOnly && !interactiveRoles[n.Role] {
			continue
		}
		if q.contains != "" && !strings.Contains(strings.ToLower(n.Name+" "+n.Value), q.contains) {
			continue
		}
		if total >= q.offset && len(out) < q.limit {
			out = append(out, n)
		}
		total++
	}
	return out, total
}

func snapshotHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if cdpClient == nil || !cdpClient.Available() {
		http.Error(w, "cdp not available", http.StatusServiceUnavailable)
		return
	}
	q, err := parseSnapshotQuery(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	nodes, err := refreshSnapshotRefs()
	if err != nil {
		log.Printf("snapshot: %v", err)
		http.Error(w, "snapshot failed", http.StatusInternalServerError)
		return
	}
	page, total := selectNodes(nodes, q)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"nodes": page, "total": total})
}

// refreshSnapshotRefs reads the current accessibility tree and repopulates the
// ref map, returning the compact nodes. Both /snapshot and /links use it: links
// refresh first so any ref they return is actionable for click on this page
// state, rather than a leftover from an earlier navigation.
func refreshSnapshotRefs() ([]snapshotNode, error) {
	if cdpClient == nil || !cdpClient.Available() {
		return nil, fmt.Errorf("cdp not available")
	}
	// Read before the tree: if a navigation lands in between, the refs carry the
	// old document's key and are refused, never aimed at the new page.
	doc, err := documentKey()
	if err != nil {
		return nil, err
	}
	_ = cdpClient.send("Accessibility.enable", map[string]interface{}{})
	raw, err := cdpClient.callWithResult("Accessibility.getFullAXTree", map[string]interface{}{}, axTreeTimeout)
	if err != nil {
		return nil, fmt.Errorf("getFullAXTree: %w", err)
	}
	return compactAXTree(raw, doc)
}

// documentKey identifies the document the page target shows now: the target
// itself plus its loader id, which changes on every new document.
func documentKey() (string, error) {
	cdpClient.mu.Lock()
	target := cdpClient.attachedTarget
	cdpClient.mu.Unlock()
	raw, err := cdpClient.callWithResult("Page.getFrameTree", nil, 3*time.Second)
	if err != nil {
		return "", fmt.Errorf("getFrameTree: %w", err)
	}
	var tree struct {
		FrameTree struct {
			Frame struct {
				LoaderID string `json:"loaderId"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if json.Unmarshal(raw, &tree) != nil {
		return "", errBadResultShape
	}
	return target + "#" + tree.FrameTree.Frame.LoaderID, nil
}

var errUnknownRef = errors.New("unknown ref")

// aimScript runs on the ref's element. It scrolls the element into view and
// returns a point where a click reaches it, or why there is none. A form control
// drawn by its label (the usual custom checkbox) is reached through the label.
const aimScript = `function(){
	var el = this.nodeType === 9 ? this.documentElement : this.nodeType === 1 ? this : this.parentElement;
	if (!el || !el.isConnected) return JSON.stringify({err: 'gone'});
	var vw = innerWidth, vh = innerHeight, targets = [el].concat(Array.from(el.labels || [])), by = null;
	function under(x, y){
		var hit = document.elementFromPoint(x, y);
		while (hit && hit.shadowRoot) {
			var inner = hit.shadowRoot.elementFromPoint(x, y);
			if (!inner || inner === hit) break;
			hit = inner;
		}
		return hit;
	}
	function within(node, outer){
		for (; node; node = node.assignedSlot || node.parentNode || node.host) if (node === outer) return true;
		return false;
	}
	function reaches(hit, t){
		if (within(hit, t)) return true;
		return hit !== document.body && hit !== document.documentElement && within(t, hit);
	}
	for (var block of ['nearest', 'center']) for (var t of targets) {
		t.scrollIntoView({block: block, inline: 'nearest', behavior: 'instant'});
		for (var r of t.getClientRects()) {
			var l = Math.max(r.left, 0), p = Math.max(r.top, 0), rt = Math.min(r.right, vw), b = Math.min(r.bottom, vh);
			if (rt - l < 1 || b - p < 1) continue;
			var x = Math.floor((l + rt) / 2), y = Math.floor((p + b) / 2), hit = under(x, y);
			if (hit && reaches(hit, t)) return JSON.stringify({x: x, y: y});
			by = by || hit;
		}
	}
	if (!by) return JSON.stringify({err: 'invisible'});
	var text = by.getAttribute('aria-label') || by.innerText || '';
	return JSON.stringify({err: 'covered', by: by.tagName.toLowerCase() + (by.id ? '#' + by.id : ''), text: text.replace(/\s+/g, ' ').trim().slice(0, 80)});
}`

// aimAtRef brings the ref's element into view and returns a viewport point that
// input will reach it at.
func aimAtRef(ref string) (int, int, error) {
	snapshotMu.Lock()
	backendID, doc := snapshotRefs[ref], snapshotDoc
	snapshotMu.Unlock()
	if backendID == 0 {
		return 0, 0, errUnknownRef
	}
	if cdpClient == nil || !cdpClient.Available() {
		return 0, 0, errCDPUnavailable
	}
	now, err := documentKey()
	if err != nil {
		return 0, 0, err
	}
	if now != doc {
		return 0, 0, errUnknownRef
	}
	raw, err := cdpClient.callWithResult("DOM.resolveNode", map[string]interface{}{"backendNodeId": backendID}, 3*time.Second)
	if err != nil {
		if strings.Contains(err.Error(), "cdp error") {
			return 0, 0, errUnknownRef // the element left the page
		}
		return 0, 0, err
	}
	var node struct {
		Object struct {
			ObjectID string `json:"objectId"`
		} `json:"object"`
	}
	if json.Unmarshal(raw, &node) != nil || node.Object.ObjectID == "" {
		return 0, 0, errUnknownRef
	}
	defer func() {
		_ = cdpClient.send("Runtime.releaseObject", map[string]interface{}{"objectId": node.Object.ObjectID})
	}()
	raw, err = cdpClient.callWithResult("Runtime.callFunctionOn", map[string]interface{}{
		"objectId":            node.Object.ObjectID,
		"functionDeclaration": aimScript,
		"returnByValue":       true,
	}, 3*time.Second)
	if err != nil {
		return 0, 0, err
	}
	out, err := parseEvaluateString(raw)
	if err != nil {
		return 0, 0, err
	}
	var aim struct {
		X, Y          int
		Err, By, Text string
	}
	if json.Unmarshal([]byte(out), &aim) != nil {
		return 0, 0, errBadResultShape
	}
	switch aim.Err {
	case "":
		// The scroll may have moved another frame under the cached rectangle.
		cdpClient.frames.forgetHit()
		return aim.X, aim.Y, nil
	case "gone":
		return 0, 0, errUnknownRef
	case "covered":
		return 0, 0, fmt.Errorf("element %s is covered by %q %q; close or act on that first", ref, aim.By, aim.Text)
	default:
		return 0, 0, fmt.Errorf("element %s has no visible area to click", ref)
	}
}

// writeAimError reports why a ref could not be acted on. Nothing was clicked.
func writeAimError(w http.ResponseWriter, err error) {
	code := http.StatusConflict
	switch {
	case errors.Is(err, errUnknownRef):
		code = http.StatusBadRequest
	case errors.Is(err, errCDPUnavailable):
		code = http.StatusServiceUnavailable
	}
	http.Error(w, err.Error(), code)
}

func clickAt(x, y int) {
	ev := inputEvent{Type: "mousedown", Button: "left", X: x, Y: y}
	handleInputEvent(mustJSON(ev))
	ev.Type = "mouseup"
	handleInputEvent(mustJSON(ev))
}

func mcpClickHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Ref string `json:"ref"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Ref) == "" {
		http.Error(w, "ref required", http.StatusBadRequest)
		return
	}
	x, y, err := aimAtRef(strings.TrimSpace(body.Ref))
	if err != nil {
		writeAimError(w, err)
		return
	}
	clickAt(x, y)
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("ok"))
}

// fieldScript reads the focused field, following shadow roots. A password is
// reported by length only.
const fieldScript = `(function(){
	var el = document.activeElement;
	while (el && el.shadowRoot && el.shadowRoot.activeElement) el = el.shadowRoot.activeElement;
	if (!el) return '';
	var v = 'value' in el ? String(el.value) : el.isContentEditable ? el.innerText : null;
	if (v === null) return '';
	if (el.type === 'password') return JSON.stringify({hidden: true, length: v.length});
	return JSON.stringify({value: v.slice(0, 200), length: v.length});
})()`

// typedField is what the focused field holds after typing. Nil when it cannot
// be read, such as a field inside a cross-origin frame.
type typedField struct {
	Value  string `json:"value"`
	Hidden bool   `json:"hidden,omitempty"`
	Length int    `json:"length"`
}

func readTypedField() *typedField {
	if cdpClient.iframeHasKeyFocus() {
		return nil
	}
	raw, err := cdpClient.evaluateStringTimeout(fieldScript, 2*time.Second)
	if err != nil || raw == "" {
		return nil
	}
	var f typedField
	if json.Unmarshal([]byte(raw), &f) != nil {
		return nil
	}
	return &f
}

// mcpTypeHandler types into the focused field, or into ref. With a ref the text
// replaces what the field holds unless append is set.
func mcpTypeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Ref    string `json:"ref"`
		Text   string `json:"text"`
		Append bool   `json:"append"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Text == "" {
		http.Error(w, "text required", http.StatusBadRequest)
		return
	}
	if ref := strings.TrimSpace(body.Ref); ref != "" {
		x, y, err := aimAtRef(ref)
		if err != nil {
			writeAimError(w, err)
			return
		}
		clickAt(x, y)
		// The click leaves the caret where it landed, so place it explicitly.
		combo := "ctrl+a"
		if body.Append {
			combo = "ctrl+End"
		}
		handleInputEvent(mustJSON(inputEvent{Type: "chord", Combo: combo}))
	} else if cdpClient == nil || !cdpClient.Available() {
		writeAimError(w, errCDPUnavailable)
		return
	}
	handleInputEvent(mustJSON(inputEvent{Type: "type", Text: body.Text}))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"field": readTypedField()})
}
