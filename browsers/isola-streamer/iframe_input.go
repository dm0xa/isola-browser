package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/url"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Cross-origin iframe input.
//
// Input.dispatchMouseEvent on the page target stays in that frame. Electron's
// offscreen widget does not route those events into out-of-process iframes, so
// a click on an embedded player (a video embed inside a search-results pane,
// for one) hits the parent <iframe> element and the player's own controls never
// see it. The picture still updates, because paint composites the child frame;
// only the hit testing is wrong.
//
// When the pointer is over a cross-origin iframe we translate into that
// frame's viewport and dispatch on the iframe's own CDP target. The browser's
// hit test finds the frame: it sees through same-origin frames and closed
// shadow roots, which page script cannot. Its frame id is also the target id in
// /json/list. The address would not do: a captcha's checkbox and its hidden
// challenge are the same page.

const (
	// iframeCacheTTL is how long a probed iframe rectangle may be reused.
	// The embed's box is stable while the pointer stays on it; a scroll or
	// layout change is picked up on the next probe.
	iframeCacheTTL = 400 * time.Millisecond
	// iframeProbeGap caps how often a miss probes the page. A hit is cached,
	// so the steady state over a player does not evaluate on every move.
	iframeProbeGap     = 90 * time.Millisecond
	iframeProbeTimeout = 150 * time.Millisecond
)

// iframePlan is the routing decision for one pointer event before any CDP
// call: reuse the cached frame, ask the page what is under the pointer, or
// leave the event on the parent frame.
type iframePlan int

const (
	planParent iframePlan = iota
	planCached
	planProbe
)

type iframeHit struct {
	Hit   bool
	Frame string // frame id, the same as its target id
	L     float64
	T     float64
	W     float64
	H     float64
}

func (h iframeHit) contains(x, y int) bool {
	if !h.Hit || h.W < 2 || h.H < 2 {
		return false
	}
	fx, fy := float64(x), float64(y)
	return fx >= h.L && fx < h.L+h.W && fy >= h.T && fy < h.T+h.H
}

func (h iframeHit) local(x, y int) (int, int) {
	return int(math.Round(float64(x) - h.L)), int(math.Round(float64(y) - h.T))
}

// boxFromQuad turns the content quad of a frame element into its rectangle.
func boxFromQuad(frame string, quad []float64) (iframeHit, bool) {
	if frame == "" || len(quad) != 8 {
		return iframeHit{}, false
	}
	l, r := quad[0], quad[0]
	t, b := quad[1], quad[1]
	for i := 2; i < 8; i += 2 {
		l, r = min(l, quad[i]), max(r, quad[i])
		t, b = min(t, quad[i+1]), max(b, quad[i+1])
	}
	h := iframeHit{Hit: true, Frame: frame, L: l, T: t, W: r - l, H: b - t}
	return h, h.W >= 2 && h.H >= 2
}

// iframeRoutePlan decides where a pointer event goes.
//
// captured is set for the whole press-move-release gesture that began on an
// iframe, so a seek drag keeps updating that frame after the pointer leaves
// its box. mouseup outside a gesture stays on the parent: a release with no
// matching press must not be delivered to a different frame.
func iframeRoutePlan(now time.Time, cache iframeHit, cacheAt, lastProbe time.Time, captured bool, evType string, x, y int) iframePlan {
	switch evType {
	case "mouseup":
		if captured && cache.Hit {
			return planCached
		}
		return planParent
	case "mousemove":
		if captured && cache.Hit {
			return planCached
		}
		if cache.Hit && now.Sub(cacheAt) < iframeCacheTTL && cache.contains(x, y) {
			return planCached
		}
		if now.Sub(lastProbe) < iframeProbeGap {
			return planParent
		}
		return planProbe
	case "mousedown", "mousewheel":
		if cache.Hit && now.Sub(cacheAt) < iframeCacheTTL && cache.contains(x, y) {
			return planCached
		}
		return planProbe
	default:
		return planParent
	}
}

// frameTarget finds the frame's own target. A frame that shares the page's
// renderer has none, and takes its input through the page.
func frameTarget(targets []cdpTarget, frame string) (cdpTarget, bool) {
	for _, t := range targets {
		if t.ID == frame && t.Type != "page" && t.WebSocketDebuggerURL != "" {
			return t, true
		}
	}
	return cdpTarget{}, false
}

// frameAt asks the browser which frame element is under a viewport position.
func (c *CDPClient) frameAt(x, y int, deadline time.Time) (iframeHit, bool) {
	step := func(method string, params map[string]interface{}, out interface{}) bool {
		raw, err := c.callWithResult(method, params, time.Until(deadline))
		return err == nil && json.Unmarshal(raw, out) == nil
	}
	// The hit test takes document coordinates.
	raw, err := c.evaluateStringTimeout(`JSON.stringify([scrollX, scrollY])`, time.Until(deadline))
	var scroll [2]float64
	if err != nil || json.Unmarshal([]byte(raw), &scroll) != nil {
		return iframeHit{}, false
	}
	var at struct {
		BackendNodeID int64 `json:"backendNodeId"`
	}
	if !step("DOM.getNodeForLocation", map[string]interface{}{
		"x": x + int(math.Round(scroll[0])), "y": y + int(math.Round(scroll[1])),
	}, &at) || at.BackendNodeID == 0 {
		return iframeHit{}, false
	}
	node := map[string]interface{}{"backendNodeId": at.BackendNodeID}
	var desc struct {
		Node struct {
			FrameID string `json:"frameId"`
		} `json:"node"`
	}
	if !step("DOM.describeNode", node, &desc) || desc.Node.FrameID == "" {
		return iframeHit{}, false
	}
	var box struct {
		Model struct {
			Content []float64 `json:"content"`
		} `json:"model"`
	}
	if !step("DOM.getBoxModel", node, &box) {
		return iframeHit{}, false
	}
	return boxFromQuad(desc.Node.FrameID, box.Model.Content)
}

// iframeConn is a CDP session on one cross-origin frame target. Input commands
// are fire-and-forget, but the socket is still read, or Chromium's replies would
// stall the TCP window. evaluate is the one command that waits for its reply.
type iframeConn struct {
	mu      sync.Mutex
	conn    *websocket.Conn
	nextID  int
	dead    bool
	waiting map[int]chan string
}

func dialIframeConn(wsURL string) (*iframeConn, error) {
	d := websocket.Dialer{HandshakeTimeout: 500 * time.Millisecond}
	conn, _, err := d.Dial(wsURL, nil)
	if err != nil {
		return nil, err
	}
	s := &iframeConn{conn: conn}
	go func() {
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				s.mu.Lock()
				s.dead = true
				s.mu.Unlock()
				return
			}
			s.deliver(data)
		}
	}()
	return s, nil
}

// deliver hands a reply to the evaluate that waits for it, if any.
func (s *iframeConn) deliver(data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.waiting) == 0 {
		return
	}
	var reply struct {
		ID     int `json:"id"`
		Result struct {
			Result struct {
				Value string `json:"value"`
			} `json:"result"`
		} `json:"result"`
	}
	if json.Unmarshal(data, &reply) != nil {
		return
	}
	if ch := s.waiting[reply.ID]; ch != nil {
		delete(s.waiting, reply.ID)
		ch <- reply.Result.Result.Value
	}
}

// evaluate runs a string expression in the frame.
func (s *iframeConn) evaluate(expr string, timeout time.Duration) (string, error) {
	ch := make(chan string, 1)
	id, err := s.sendWaiting("Runtime.evaluate", map[string]interface{}{"expression": expr, "returnByValue": true}, ch)
	if err != nil {
		return "", err
	}
	select {
	case v := <-ch:
		return v, nil
	case <-time.After(timeout):
		s.mu.Lock()
		delete(s.waiting, id)
		s.mu.Unlock()
		return "", fmt.Errorf("iframe evaluate timed out")
	}
}

func (s *iframeConn) alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil && !s.dead
}

func (s *iframeConn) send(method string, params map[string]interface{}) error {
	_, err := s.sendWaiting(method, params, nil)
	return err
}

// sendWaiting sends a command and, with reply set, registers who gets the answer.
func (s *iframeConn) sendWaiting(method string, params map[string]interface{}, reply chan string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil || s.dead {
		return 0, fmt.Errorf("iframe cdp closed")
	}
	s.nextID++
	msg := map[string]interface{}{"id": s.nextID, "method": method}
	if params != nil {
		msg["params"] = params
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
	if err := s.conn.WriteJSON(msg); err != nil {
		s.dead = true
		s.conn.Close()
		return 0, err
	}
	if reply != nil {
		if s.waiting == nil {
			s.waiting = map[int]chan string{}
		}
		s.waiting[s.nextID] = reply
	}
	return s.nextID, nil
}

func (s *iframeConn) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dead = true
	if s.conn != nil {
		s.conn.Close()
		s.conn = nil
	}
}

type iframeState struct {
	mu           sync.Mutex
	cache        iframeHit
	cacheAt      time.Time
	lastProbe    time.Time
	probeBackoff time.Time
	captured     bool
	key          *iframeConn
	conns        map[string]*iframeConn
}

func newIframeState() iframeState {
	return iframeState{conns: map[string]*iframeConn{}}
}

func (s *iframeState) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cache = iframeHit{}
	s.captured = false
	s.key = nil
	for k, c := range s.conns {
		c.close()
		delete(s.conns, k)
	}
}

// forgetHit drops the cached frame rectangle after the page was scrolled, so the
// next press probes what is really under it.
func (s *iframeState) forgetHit() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cache = iframeHit{}
}

func (c *CDPClient) iframeHasKeyFocus() bool {
	c.frames.mu.Lock()
	conn := c.frames.key
	c.frames.mu.Unlock()
	return conn != nil && conn.alive()
}

// sendKeys delivers a key or text command to the cross-origin frame the
// pointer last pressed, falling back to the page target when that frame is
// gone. Mouse dispatch does not use this.
func (c *CDPClient) sendKeys(method string, params map[string]interface{}) error {
	c.frames.mu.Lock()
	conn := c.frames.key
	c.frames.mu.Unlock()
	if conn != nil {
		if err := conn.send(method, params); err == nil {
			return nil
		}
		c.frames.mu.Lock()
		if c.frames.key == conn {
			c.frames.key = nil
		}
		c.frames.mu.Unlock()
	}
	return c.send(method, params)
}

func (c *CDPClient) iframeSession(frame string) (*iframeConn, error) {
	c.frames.mu.Lock()
	existing := c.frames.conns[frame]
	c.frames.mu.Unlock()
	if existing != nil && existing.alive() {
		return existing, nil
	}
	targets, err := c.listTargets()
	if err != nil {
		return nil, err
	}
	target, ok := frameTarget(targets, frame)
	if !ok {
		return nil, fmt.Errorf("no cdp target for frame %s", frame)
	}
	conn, err := dialIframeConn(target.WebSocketDebuggerURL)
	if err != nil {
		return nil, err
	}
	log.Printf("input: iframe target %s", frameLogName(target.URL))
	c.frames.mu.Lock()
	if prev := c.frames.conns[frame]; prev != nil && prev != conn {
		prev.close()
	}
	c.frames.conns[frame] = conn
	c.frames.mu.Unlock()
	return conn, nil
}

// frameLogName leaves out the query and fragment, which can hold tokens.
func frameLogName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "?"
	}
	return u.Hostname() + u.EscapedPath()
}

func (c *CDPClient) probeIframe(x, y int) (iframeHit, bool) {
	deadline := time.Now().Add(iframeProbeTimeout)
	h, ok := c.frameAt(x, y, deadline)
	now := time.Now()
	c.frames.mu.Lock()
	defer c.frames.mu.Unlock()
	c.frames.lastProbe = now
	if !ok && !now.Before(deadline) {
		c.frames.probeBackoff = now.Add(500 * time.Millisecond)
		return iframeHit{}, false
	}
	c.frames.cache = h
	c.frames.cacheAt = now
	return h, ok
}

func (c *CDPClient) dispatchIframeMouse(conn *iframeConn, ev inputEvent, lx, ly int) bool {
	var err error
	switch ev.Type {
	case "mousemove":
		err = conn.send("Input.dispatchMouseEvent", mouseMovedParams(lx, ly, ev.Buttons))
	case "mousedown":
		err = conn.send("Input.dispatchMouseEvent", mouseButtonParams("mousePressed", ev.Button, lx, ly, ev.ClickCount))
	case "mouseup":
		err = conn.send("Input.dispatchMouseEvent", mouseButtonParams("mouseReleased", ev.Button, lx, ly, ev.ClickCount))
	case "mousewheel":
		err = conn.send("Input.dispatchMouseEvent", mouseWheelParams(ev.DeltaX, ev.DeltaY, lx, ly))
	default:
		return false
	}
	return err == nil
}

// dispatchViaIframe reports whether the event was delivered to a cross-origin
// iframe. False means the caller should dispatch it to the page target as usual.
func (c *CDPClient) dispatchViaIframe(ev inputEvent) bool {
	now := time.Now()
	c.frames.mu.Lock()
	plan := iframeRoutePlan(now, c.frames.cache, c.frames.cacheAt, c.frames.lastProbe, c.frames.captured, ev.Type, ev.X, ev.Y)
	cache := c.frames.cache
	c.frames.mu.Unlock()

	if plan == planProbe {
		c.frames.mu.Lock()
		backingOff := now.Before(c.frames.probeBackoff)
		c.frames.mu.Unlock()
		if backingOff {
			// A wedged renderer already failed a probe. Waiting out another
			// timeout on every click would just stall the parent frame too.
			plan = planParent
		}
	}

	hit := cache
	ok := plan == planCached && cache.Hit
	if plan == planProbe {
		hit, ok = c.probeIframe(ev.X, ev.Y)
		if !ok && cache.Hit && cache.contains(ev.X, ev.Y) {
			// The page didn't answer in time. A stale box we already trusted
			// is a better aim than dropping the event on the parent frame.
			hit, ok = cache, true
		}
	}
	if !ok {
		if ev.Type == "mousedown" {
			c.frames.mu.Lock()
			c.frames.captured = false
			c.frames.key = nil
			c.frames.mu.Unlock()
		}
		return false
	}

	conn, err := c.iframeSession(hit.Frame)
	if err != nil {
		if ev.Type == "mousedown" {
			c.frames.mu.Lock()
			c.frames.captured = false
			c.frames.key = nil
			c.frames.mu.Unlock()
		}
		return false
	}
	lx, ly := hit.local(ev.X, ev.Y)
	if !c.dispatchIframeMouse(conn, ev, lx, ly) {
		return false
	}
	c.frames.mu.Lock()
	switch ev.Type {
	case "mousedown":
		c.frames.captured = true
		c.frames.key = conn
	case "mouseup":
		c.frames.captured = false
	}
	c.frames.mu.Unlock()
	return true
}

func mouseMovedParams(x, y, buttons int) map[string]interface{} {
	held := "none"
	if buttons&1 != 0 {
		held = "left"
	} else if buttons&2 != 0 {
		held = "right"
	} else if buttons&4 != 0 {
		held = "middle"
	}
	params := map[string]interface{}{
		"type":       "mouseMoved",
		"x":          x,
		"y":          y,
		"modifiers":  0,
		"button":     "none",
		"buttons":    buttons,
		"clickCount": 0,
	}
	if held != "none" {
		params["button"] = held
	}
	return params
}

func mouseButtonParams(eventType, button string, x, y, clickCount int) map[string]interface{} {
	if clickCount < 1 {
		clickCount = 1
	}
	return map[string]interface{}{
		"type":       eventType,
		"x":          x,
		"y":          y,
		"modifiers":  0,
		"button":     cdpButtonName(button),
		"buttons":    cdpButtonsMask(button, eventType),
		"clickCount": clickCount,
	}
}

func mouseWheelParams(deltaX, deltaY, x, y int) map[string]interface{} {
	return map[string]interface{}{
		"type":      "mouseWheel",
		"x":         x,
		"y":         y,
		"modifiers": 0,
		"deltaX":    deltaX,
		"deltaY":    deltaY,
	}
}
