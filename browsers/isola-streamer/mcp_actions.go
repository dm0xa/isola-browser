package main

import (
	"encoding/json"
	"net/http"
	"strings"
)

// Automation endpoints behind the MCP tools press_key, scroll, history and
// tabs. Each one reuses the viewer's input path (chord, mousewheel, runner
// tab commands), so an agent drives the page exactly as a person would.

// keyKnown reports whether every token of a chord ("Enter", "ctrl+a") maps
// to a key. dispatchChord drops an unknown key silently; an agent needs the error.
func keyKnown(combo string) bool {
	parts := splitChord(translateChord(combo))
	_, keyToken := parseChordModifiers(parts)
	if keyToken == "" {
		return len(parts) == 1 && parts[0] != ""
	}
	_, ok := cdpKeyDefForToken(keyToken)
	return ok
}

func mcpKeyHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Key string `json:"key"`
		Ref string `json:"ref"`
		dialogChoice
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Key) == "" {
		http.Error(w, "key required", http.StatusBadRequest)
		return
	}
	key := strings.TrimSpace(body.Key)
	if !keyKnown(key) {
		http.Error(w, "unknown key: "+key, http.StatusBadRequest)
		return
	}
	rep, err := reportAnswered(body.dialogChoice, func() error {
		if ref := strings.TrimSpace(body.Ref); ref != "" {
			x, y, err := aimAtRef(ref)
			if err != nil {
				return err
			}
			clickAt(x, y)
		}
		handleInputEvent(mustJSON(inputEvent{Type: "chord", Combo: key}))
		return nil
	})
	if err != nil {
		writeAimError(w, err)
		return
	}
	writeReport(w, rep)
}

// viewportCenter is where a scroll without a target lands: the top-left corner
// is often a fixed header or sidebar that would swallow the wheel.
func viewportCenter() (int, int) {
	if globalBroadcaster != nil {
		if stride, height, ok := globalBroadcaster.SurfaceDims(); ok {
			return int(stride/4) / 2, int(height) / 2
		}
	}
	return -1, -1
}

func mcpScrollHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		DX  int    `json:"dx"`
		DY  int    `json:"dy"`
		Ref string `json:"ref"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || (body.DX == 0 && body.DY == 0) {
		http.Error(w, "dx or dy required", http.StatusBadRequest)
		return
	}
	x, y := viewportCenter()
	if ref := strings.TrimSpace(body.Ref); ref != "" {
		var err error
		if x, y, err = aimAtRef(ref); err != nil {
			writeAimError(w, err)
			return
		}
	}
	handleInputEvent(mustJSON(inputEvent{Type: "mousewheel", X: x, Y: y, DeltaX: body.DX, DeltaY: body.DY}))
	w.Write([]byte("ok"))
}

// mcpTabsHandler: GET lists the runner's tabs; POST runs one command
// (new, switch, close, back, forward, reload).
func mcpTabsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		tabMu.Lock()
		tabs := append([]tabInfo{}, runnerTabs...) // [] rather than null before the runner reports
		tabMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"tabs": tabs})
	case http.MethodPost:
		var body struct {
			Action string `json:"action"`
			ID     int    `json:"id"`
			URL    string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		switch body.Action {
		case "new", "back", "forward", "reload":
		case "switch", "close":
			if body.ID <= 0 {
				http.Error(w, "id required", http.StatusBadRequest)
				return
			}
		default:
			http.Error(w, "action must be new, switch, close, back, forward or reload", http.StatusBadRequest)
			return
		}
		cmd := map[string]any{"cmd": "tab_" + body.Action}
		if body.ID > 0 {
			cmd["id"] = body.ID
		}
		if body.URL != "" {
			cmd["url"] = body.URL
		}
		if !writeCtrlCommand(cmd) {
			http.Error(w, "browser control not connected", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok"))
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
