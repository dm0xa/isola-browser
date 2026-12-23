package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"
)

// An action answers with what it did to the page, so an agent does not need a
// second look to learn that a tab opened, an error appeared or nothing happened.

const (
	// actionWait is how long an action waits for a first visible effect.
	actionWait = time.Second
	// actionSettle lets a change that has begun finish rendering.
	actionSettle = 200 * time.Millisecond
	actionPoll   = 100 * time.Millisecond
)

type actionReport struct {
	Changed bool `json:"changed"`
	// Appeared holds the text of dialogs, alerts and validation messages that
	// were not there before.
	Appeared []string `json:"appeared,omitempty"`
	// Opened lists tabs the action opened.
	Opened []tabInfo `json:"opened,omitempty"`
	// Blocked lists addresses the page tried to open and may not.
	Blocked []string `json:"blocked,omitempty"`
	// Events lists script dialogs and downloads.
	Events []pageEvent `json:"events,omitempty"`
}

// pageProbe is a cheap fingerprint of what the page shows.
type pageProbe struct {
	Doc     string   `json:"doc"`
	Sig     int64    `json:"sig"`
	Notices []string `json:"notices"`
}

// Field values count by length only: the fingerprint must notice typing without
// carrying a password out of the page.
const probeScript = `(function(){
	var h = 0;
	function add(s){ for (var i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) | 0; h = (h * 31 + 7) | 0; }
	function text(s){ return (s || '').replace(/\s+/g, ' ').trim().slice(0, 200); }
	var notices = [];
	function scan(doc, depth){
		add(doc.body ? doc.body.innerText : '');
		doc.querySelectorAll('input,select,textarea').forEach(function(e){ add(String(e.value).length + ':' + !!e.checked + ':' + (e.selectedIndex || 0)); });
		doc.querySelectorAll('[aria-expanded],[aria-checked],[aria-selected],[aria-pressed],details').forEach(function(e){
			add([e.ariaExpanded, e.ariaChecked, e.ariaSelected, e.ariaPressed, !!e.open].join());
		});
		doc.querySelectorAll('[role=alert],[role=alertdialog],[role=dialog],[aria-modal=true],dialog[open]').forEach(function(e){
			if (e.checkVisibility({visibilityProperty: true}) && text(e.innerText)) notices.push(text(e.innerText));
		});
		try {
			doc.querySelectorAll(':user-invalid').forEach(function(e){ if (text(e.validationMessage)) notices.push(text(e.validationMessage)); });
		} catch (e) {}
		if (depth < 3) doc.querySelectorAll('iframe,frame').forEach(function(f){
			if (f.contentDocument) scan(f.contentDocument, depth + 1);
		});
	}
	scan(document, 0);
	return JSON.stringify({doc: performance.timeOrigin + ' ' + location.href, sig: h, notices: notices.slice(0, 10)});
})()`

func probePage() (pageProbe, bool) {
	var p pageProbe
	if cdpClient == nil {
		return p, false
	}
	raw, err := cdpClient.evaluateStringTimeout(probeScript, 2*time.Second)
	if err != nil || json.Unmarshal([]byte(raw), &p) != nil {
		return p, false
	}
	return p, true
}

func currentTabs() []tabInfo {
	tabMu.Lock()
	defer tabMu.Unlock()
	return slices.Clone(runnerTabs)
}

// pageEvent is something a page did that its picture and text do not show.
type pageEvent struct {
	// Kind is alert, confirm, prompt, download or blocked.
	Kind string `json:"kind"`
	Text string `json:"text"`
	// Accepted tells that a confirm was answered yes. The usual answer is no.
	Accepted bool `json:"accepted,omitempty"`
	seq      int
}

var (
	pageEventSeq int // guarded by tabMu, like the runner's other state
	pageEvents   []pageEvent
)

func notePageEvent(ev pageEvent) {
	tabMu.Lock()
	defer tabMu.Unlock()
	pageEventSeq++
	ev.seq = pageEventSeq
	pageEvents = append(pageEvents, ev)
	if len(pageEvents) > 20 {
		pageEvents = pageEvents[1:]
	}
}

// noteBlocked records an address the runner refused to open.
func noteBlocked(url string) { notePageEvent(pageEvent{Kind: "blocked", Text: url}) }

// pageEventsSince splits what happened after seq into refused addresses, each
// once, and everything else.
func pageEventsSince(seq int) (blocked []string, other []pageEvent, latest int) {
	tabMu.Lock()
	defer tabMu.Unlock()
	for _, ev := range pageEvents {
		switch {
		case ev.seq <= seq:
		case ev.Kind != "blocked":
			other = append(other, ev)
		case !slices.Contains(blocked, ev.Text):
			blocked = append(blocked, ev.Text)
		}
	}
	return blocked, other, pageEventSeq
}

// reportAction runs act and describes its effect. An error from act means it
// did not happen, and is returned as is.
func reportAction(act func() error) (*actionReport, error) {
	_, _, seq := pageEventsSince(0)
	tabs := currentTabs()
	before, _ := probePage()
	if err := act(); err != nil {
		return nil, err
	}
	rep := &actionReport{}
	for deadline := time.Now().Add(actionWait); ; {
		time.Sleep(actionPoll)
		rep.update(before, tabs, seq)
		if rep.Changed || len(rep.Opened)+len(rep.Blocked)+len(rep.Events) > 0 {
			time.Sleep(actionSettle)
			rep.update(before, tabs, seq)
			return rep, nil
		}
		if time.Now().After(deadline) {
			return rep, nil
		}
	}
}

func (rep *actionReport) update(before pageProbe, tabs []tabInfo, seq int) {
	rep.Blocked, rep.Events, _ = pageEventsSince(seq)
	rep.Opened = newTabs(tabs, currentTabs())
	if len(rep.Opened) > 0 {
		return // the probe would read the new tab, not the page acted on
	}
	now, ok := probePage()
	if !ok {
		return // between documents; the next look will see the new one
	}
	rep.Changed = now.Doc != before.Doc || now.Sig != before.Sig
	rep.Appeared = nil
	for _, n := range now.Notices {
		if now.Doc != before.Doc || !slices.Contains(before.Notices, n) {
			if !slices.Contains(rep.Appeared, n) {
				rep.Appeared = append(rep.Appeared, n)
			}
		}
	}
}

func newTabs(before, now []tabInfo) []tabInfo {
	var out []tabInfo
	for _, t := range now {
		if !slices.ContainsFunc(before, func(b tabInfo) bool { return b.ID == t.ID }) {
			out = append(out, t)
		}
	}
	return out
}

func writeReport(w http.ResponseWriter, rep *actionReport) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rep)
}
