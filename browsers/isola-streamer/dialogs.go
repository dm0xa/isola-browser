package main

import (
	"encoding/json"
	"fmt"
	"time"
)

// The runner answers confirm() with no and prompt() with nothing. An agent may
// say otherwise for one action, and the answers are put back afterwards.

// dialogChoice is how an action answers the confirm or prompt it raises.
type dialogChoice struct {
	Accept bool    `json:"accept_dialog"`
	Text   *string `json:"prompt_text"`
}

// acceptDialogsScript wraps the page's confirm and prompt, still calling them so
// the question is reported, and returns the function that undoes it. The page
// gets no global or other mark.
const acceptDialogsScript = `(function(text){
	var c = window.confirm, p = window.prompt;
	function yes(m){ c.call(window, m); return true; }
	function answer(m, d){ p.call(window, m); return text !== null ? text : d === undefined ? '' : String(d); }
	window.confirm = yes;
	window.prompt = answer;
	return function(){
		if (window.confirm === yes) window.confirm = c;
		if (window.prompt === answer) window.prompt = p;
	};
})`

// apply makes the page say yes until the returned function is called.
func (d dialogChoice) apply() (func(), error) {
	if !d.Accept {
		return func() {}, nil
	}
	if cdpClient == nil || !cdpClient.Available() {
		return nil, errCDPUnavailable
	}
	text, err := json.Marshal(d.Text)
	if err != nil {
		return nil, err
	}
	raw, err := cdpClient.callWithResult("Runtime.evaluate", map[string]interface{}{
		"expression": fmt.Sprintf("%s(%s)", acceptDialogsScript, text),
	}, 3*time.Second)
	if err != nil {
		return nil, err
	}
	var out struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &out) != nil || out.Result.ObjectID == "" {
		return nil, errBadResultShape
	}
	return func() {
		// After a navigation the object is gone, and so is the wrapper.
		_ = cdpClient.send("Runtime.callFunctionOn", map[string]interface{}{
			"objectId":            out.Result.ObjectID,
			"functionDeclaration": "function(){ this(); }",
		})
		_ = cdpClient.send("Runtime.releaseObject", map[string]interface{}{"objectId": out.Result.ObjectID})
	}, nil
}

// reportAnswered is reportAction with the page's questions answered as chosen.
func reportAnswered(d dialogChoice, act func() error) (*actionReport, error) {
	restore := func() {}
	rep, err := reportAction(func() error {
		undo, err := d.apply()
		if err != nil {
			return err
		}
		restore = undo
		return act()
	})
	restore()
	if rep != nil && d.Accept {
		for i := range rep.Events {
			if k := rep.Events[i].Kind; k == "confirm" || k == "prompt" {
				rep.Events[i].Accepted = true
			}
		}
	}
	return rep, err
}
