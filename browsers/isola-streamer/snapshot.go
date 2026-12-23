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
	"unicode"
	"unicode/utf16"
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
	// State is what the name and value do not say: checked, not checked,
	// partly checked, selected or disabled, comma separated.
	State string `json:"state,omitempty"`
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
	// Chromium's own names for the date, time and colour inputs.
	"Date": true, "DateTime": true, "InputTime": true, "ColorWell": true,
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

type axProperty struct {
	Name  string `json:"name"`
	Value struct {
		Value any `json:"value"`
	} `json:"value"`
}

func axState(props []axProperty) string {
	var out []string
	for _, p := range props {
		switch v := fmt.Sprint(p.Value.Value); {
		case p.Name == "checked" && v == "true":
			out = append(out, "checked")
		case p.Name == "checked" && v == "false":
			out = append(out, "not checked")
		case p.Name == "checked" && v == "mixed":
			out = append(out, "partly checked")
		case (p.Name == "selected" || p.Name == "disabled") && v == "true":
			out = append(out, p.Name)
		}
	}
	return strings.Join(out, ", ")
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

type axNode struct {
	NodeID           string `json:"nodeId"`
	ParentID         string `json:"parentId"`
	BackendDOMNodeId int64  `json:"backendDOMNodeId"`
	Role             *struct {
		Value string `json:"value"`
	} `json:"role"`
	Name *struct {
		Value any `json:"value"`
	} `json:"name"`
	Value *struct {
		Value any `json:"value"`
	} `json:"value"`
	Properties []axProperty `json:"properties"`
	Bounds     *struct {
		X      float64 `json:"x"`
		Y      float64 `json:"y"`
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	} `json:"bounds"`
}

func (n *axNode) role() string {
	if n.Role == nil {
		return ""
	}
	return n.Role.Value
}

func (n *axNode) reported() bool {
	return n.BackendDOMNodeId != 0 && keepAXNode(n.role(), axValue(n.Name), axValue(n.Value))
}

// repeatsParent reports a piece of text that adds nothing to the list: blank, a
// bullet, or already part of the line of the element around it, as with
// 'link "Docs"' and the text "Docs" inside it.
func repeatsParent(n *axNode, byID map[string]*axNode) bool {
	text := strings.TrimSpace(axValue(n.Name))
	switch n.role() {
	case "ListMarker":
		return !strings.ContainsFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
	case "StaticText", "InlineTextBox":
	default:
		return false
	}
	if text == "" {
		return true
	}
	p := byID[n.ParentID]
	for p != nil && !p.reported() {
		p = byID[p.ParentID]
	}
	// The page's title is not its text.
	return p != nil && p.role() != "RootWebArea" &&
		(strings.Contains(axValue(p.Name), text) || strings.Contains(axValue(p.Value), text))
}

// compactAXTree returns every node worth reporting and re-keys the ref map to
// them: a node seen before in the same document keeps its ref.
func compactAXTree(raw json.RawMessage, doc string) ([]snapshotNode, error) {
	nodes, err := parseAXTree(raw)
	if err != nil {
		return nil, err
	}
	return compactAXNodes(nodes, doc), nil
}

func parseAXTree(raw json.RawMessage) ([]axNode, error) {
	var tree struct {
		Nodes []axNode `json:"nodes"`
	}
	err := json.Unmarshal(raw, &tree)
	return tree.Nodes, err
}

// compactAXNodes is compactAXTree on parsed nodes.
func compactAXNodes(nodes []axNode, doc string) []snapshotNode {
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
	byID := make(map[string]*axNode, len(nodes))
	for i := range nodes {
		byID[nodes[i].NodeID] = &nodes[i]
	}
	for i := range nodes {
		node := &nodes[i]
		if !node.reported() || repeatsParent(node, byID) {
			continue
		}
		role, name, value := node.role(), axValue(node.Name), axValue(node.Value)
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
		sn := snapshotNode{Ref: ref, Role: role, Name: name, Value: value, State: axState(node.Properties)}
		if node.Bounds != nil {
			sn.X = int(node.Bounds.X)
			sn.Y = int(node.Bounds.Y)
			sn.W = int(node.Bounds.Width)
			sn.H = int(node.Bounds.Height)
		}
		out = append(out, sn)
	}
	snapshotRefs, snapshotIDs, snapshotDoc = refs, ids, doc
	return out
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
	nodes, err := parseAXTree(raw)
	if err != nil {
		return nil, err
	}
	return compactAXNodes(appendFrames(nodes), doc), nil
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
	// A point inside a frame, as the page sees it. by is what covers the frame.
	function onPage(x, y){
		for (var w = window; w !== w.parent;) {
			var f = null;
			try { f = w.frameElement; } catch (e) {}
			if (!f) return {by: null};
			var up = w.parent, r = f.getBoundingClientRect(), s = up.getComputedStyle(f);
			x = Math.floor(x + r.left + f.clientLeft + parseFloat(s.paddingLeft));
			y = Math.floor(y + r.top + f.clientTop + parseFloat(s.paddingTop));
			var hit = up.document.elementFromPoint(x, y);
			while (hit && hit.shadowRoot) {
				var inner = hit.shadowRoot.elementFromPoint(x, y);
				if (!inner || inner === hit) break;
				hit = inner;
			}
			if (hit !== f) return {by: hit};
			w = up;
		}
		return {x: x, y: y};
	}
	for (var block of ['nearest', 'center']) for (var t of targets) {
		t.scrollIntoView({block: block, inline: 'nearest', behavior: 'instant'});
		for (var r of t.getClientRects()) {
			var l = Math.max(r.left, 0), p = Math.max(r.top, 0), rt = Math.min(r.right, vw), b = Math.min(r.bottom, vh);
			if (rt - l < 1 || b - p < 1) continue;
			var x = Math.floor((l + rt) / 2), y = Math.floor((p + b) / 2), hit = under(x, y);
			if (hit && reaches(hit, t)) {
				var at = onPage(x, y);
				if (at.by === undefined) return JSON.stringify(at);
				by = by || at.by;
				continue;
			}
			by = by || hit;
		}
	}
	if (!by) return JSON.stringify({err: 'invisible'});
	var text = by.getAttribute('aria-label') || by.innerText || '';
	return JSON.stringify({err: 'covered', by: by.tagName.toLowerCase() + (by.id ? '#' + by.id : ''), text: text.replace(/\s+/g, ' ').trim().slice(0, 80)});
}`

// callOnRef runs a function on the ref's element and returns its string result.
// A ref from another document, or whose element left the page, is unknown.
func callOnRef(ref, function string, args ...any) (string, error) {
	return callOnRefIn(0, ref, function, args...)
}

// callOnRefIn is callOnRef in the given execution context, or in the page's own
// when world is 0. An element of another frame is unknown to a given context.
func callOnRefIn(world int, ref, function string, args ...any) (string, error) {
	snapshotMu.Lock()
	backendID, doc := snapshotRefs[ref], snapshotDoc
	snapshotMu.Unlock()
	if backendID == 0 {
		return "", errUnknownRef
	}
	if cdpClient == nil || !cdpClient.Available() {
		return "", errCDPUnavailable
	}
	now, err := documentKey()
	if err != nil {
		return "", err
	}
	if now != doc {
		return "", errUnknownRef
	}
	resolve := map[string]interface{}{"backendNodeId": backendID}
	if world != 0 {
		resolve["executionContextId"] = world
	}
	raw, err := cdpClient.callWithResult("DOM.resolveNode", resolve, 3*time.Second)
	if err != nil {
		if strings.Contains(err.Error(), "cdp error") {
			return "", errUnknownRef // the element left the page
		}
		return "", err
	}
	var node struct {
		Object struct {
			ObjectID string `json:"objectId"`
		} `json:"object"`
	}
	if json.Unmarshal(raw, &node) != nil || node.Object.ObjectID == "" {
		return "", errUnknownRef
	}
	defer func() {
		_ = cdpClient.send("Runtime.releaseObject", map[string]interface{}{"objectId": node.Object.ObjectID})
	}()
	callArgs := make([]map[string]any, len(args))
	for i, a := range args {
		callArgs[i] = map[string]any{"value": a}
	}
	raw, err = cdpClient.callWithResult("Runtime.callFunctionOn", map[string]interface{}{
		"objectId":            node.Object.ObjectID,
		"functionDeclaration": function,
		"arguments":           callArgs,
		"returnByValue":       true,
	}, 3*time.Second)
	if err != nil {
		return "", err
	}
	return parseEvaluateString(raw)
}

// aimAtRef brings the ref's element into view and returns a viewport point that
// input will reach it at.
func aimAtRef(ref string) (int, int, error) {
	out, err := callOnRef(ref, aimScript)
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

// viewportScript reports the size of the page area, for checking a point.
const viewportScript = `JSON.stringify({w: innerWidth, h: innerHeight})`

// aimAtPoint checks a point an agent read off a screenshot.
func aimAtPoint(x, y int) error {
	if cdpClient == nil || !cdpClient.Available() {
		return errCDPUnavailable
	}
	raw, err := cdpClient.evaluateStringTimeout(viewportScript, 2*time.Second)
	if err != nil {
		return err
	}
	var view struct{ W, H int }
	if json.Unmarshal([]byte(raw), &view) != nil {
		return errBadResultShape
	}
	if x < 0 || y < 0 || x >= view.W || y >= view.H {
		return fmt.Errorf("point %d,%d is outside the page area (%dx%d)", x, y, view.W, view.H)
	}
	cdpClient.frames.forgetHit()
	return nil
}

// mcpClickHandler clicks a ref, or a point as on the last screenshot.
func mcpClickHandler(w http.ResponseWriter, r *http.Request) { mcpPointerHandler(w, r, clickAt) }

// mcpHoverHandler moves the pointer there without pressing, for menus and
// tooltips that open on hover.
func mcpHoverHandler(w http.ResponseWriter, r *http.Request) {
	mcpPointerHandler(w, r, func(x, y int) {
		handleInputEvent(mustJSON(inputEvent{Type: "mousemove", X: x, Y: y}))
	})
}

func mcpPointerHandler(w http.ResponseWriter, r *http.Request, act func(x, y int)) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Ref string `json:"ref"`
		X   *int   `json:"x"`
		Y   *int   `json:"y"`
		dialogChoice
	}
	err := json.NewDecoder(r.Body).Decode(&body)
	ref := strings.TrimSpace(body.Ref)
	if err != nil || (ref == "" && (body.X == nil || body.Y == nil)) {
		http.Error(w, "ref, or x and y, required", http.StatusBadRequest)
		return
	}
	rep, err := reportAnswered(body.dialogChoice, func() error {
		if ref == "" {
			x, y := pointOnPage(*body.X, *body.Y)
			if err := aimAtPoint(x, y); err != nil {
				return err
			}
			act(x, y)
			return nil
		}
		x, y, err := aimAtRef(ref)
		if err == nil {
			act(x, y)
		}
		return err
	})
	if err != nil {
		writeAimError(w, err)
		return
	}
	writeReport(w, rep)
}

// fieldScript reads the focused field, following shadow roots. A password is
// reported by length only.
const fieldScript = `(function(){
	var el = document.activeElement;
	for (;;) {
		var inner = el && el.shadowRoot && el.shadowRoot.activeElement;
		if (!inner && el && el.contentDocument) inner = el.contentDocument.activeElement;
		if (!inner) break;
		el = inner;
	}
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

func readField() *typedField {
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

// typedSettle is how long typed text may take to show up in the field. Typing
// and reading reach the page by different routes, so a read can come first.
const typedSettle = 300 * time.Millisecond

// readTypedField returns the field once it holds text (and nothing else, when
// whole is set), or as it is after typedSettle: a page may reformat, shorten or
// refuse what was typed.
func readTypedField(text string, whole bool) *typedField {
	for deadline := time.Now().Add(typedSettle); ; time.Sleep(20 * time.Millisecond) {
		f := readField()
		if f == nil || f.shows(text, whole) || time.Now().After(deadline) {
			return f
		}
	}
}

// shows reports whether the field holds text. Of a password only the length is
// known, and of a long value only the start.
func (f *typedField) shows(text string, whole bool) bool {
	units := len(utf16.Encode([]rune(text)))
	switch {
	case whole && f.Length != units, f.Length < units:
		return false
	case f.Hidden, f.Length > 200:
		return true
	}
	return strings.Contains(f.Value, text)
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
		field, err := typeIntoRef(ref, body.Text, body.Append)
		if err != nil {
			writeAimError(w, err)
			return
		}
		writeTyped(w, field)
		return
	}
	if cdpClient == nil || !cdpClient.Available() {
		writeAimError(w, errCDPUnavailable)
		return
	}
	typeAgentText(body.Text)
	writeTyped(w, readTypedField(body.Text, false))
}

func writeTyped(w http.ResponseWriter, field *typedField) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"field": field})
}

// typeIntoRef clicks the field and types, replacing its content unless add is
// set. Empty text clears it.
func typeIntoRef(ref, text string, add bool) (*typedField, error) {
	x, y, err := aimAtRef(ref)
	if err != nil {
		return nil, err
	}
	clickAt(x, y)
	// The click leaves the caret where it landed, so place it explicitly.
	combo := "ctrl+a"
	if add {
		combo = "ctrl+End"
	}
	handleInputEvent(mustJSON(inputEvent{Type: "chord", Combo: combo}))
	if text == "" {
		handleInputEvent(mustJSON(inputEvent{Type: "chord", Combo: "Backspace"}))
	} else {
		typeAgentText(text)
	}
	return readTypedField(text, !add), nil
}
