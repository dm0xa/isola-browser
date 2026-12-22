package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const fillMaxFields = 50

// fillScript sets the ref's control when a script can do it as well as a person:
// a native select, or a picker whose typed format depends on the locale. For the
// rest it says what kind of control it is, and real input does the work.
const fillScript = `function(want){
	var el = this.nodeType === 1 ? this : this.parentElement;
	function say(o){ return JSON.stringify(o); }
	if (!el || !el.isConnected) return say({err: 'gone'});
	// The day, month and year parts of a date field are elements of their own.
	var part = el.getRootNode().host;
	if (part && part.tagName === 'INPUT') el = part;
	if (el.tagName === 'LABEL' && el.control) el = el.control;
	if (el.tagName === 'OPTION') return say({err: 'is an option; use the ref of its select'});
	if (el.matches(':disabled') || el.ariaDisabled === 'true') return say({err: 'is disabled'});
	function commit(){
		el.dispatchEvent(new Event('input', {bubbles: true, composed: true}));
		el.dispatchEvent(new Event('change', {bubbles: true}));
	}
	var norm = function(s){ return s.replace(/\s+/g, ' ').trim().toLowerCase(); };
	if (el.tagName === 'SELECT') {
		var opts = Array.from(el.options), w = norm(want);
		var o = opts.find(function(o){ return o.label.trim() === want.trim(); }) || opts.find(function(o){ return norm(o.label) === w; }) || opts.find(function(o){ return o.value === want; });
		if (!o) return say({err: 'has no option ' + JSON.stringify(want) + '; it has: ' + opts.slice(0, 30).map(function(o){ return JSON.stringify(o.label.trim()); }).join(', ') + (opts.length > 30 ? ', ...' : '')});
		if (o.disabled || o.parentElement.disabled) return say({err: 'has that option, but it is disabled'});
		if (!o.selected || el.multiple) {
			el.focus();
			if (el.multiple) opts.forEach(function(x){ x.selected = x === o; }); else el.selectedIndex = o.index;
			commit();
		}
		return say({kind: 'done', value: o.label.trim()});
	}
	var type = el.tagName === 'INPUT' ? el.type : '';
	var role = el.getAttribute('role') || '';
	if (type === 'checkbox' || type === 'radio' || /^(checkbox|radio|switch|menuitemcheckbox|menuitemradio)$/.test(role))
		return say({kind: type === 'radio' || /radio$/.test(role) ? 'radio' : 'check', checked: type === 'checkbox' || type === 'radio' ? el.checked : el.ariaChecked === 'true'});
	if (type === 'file') return say({err: 'takes a file, which fill_form cannot choose'});
	if (/^(submit|button|reset|image|hidden)$/.test(type)) return say({err: 'is not a field; use click'});
	if (el.readOnly) return say({err: 'is read-only'});
	if (/^(date|time|datetime-local|month|week|color|range)$/.test(type)) {
		el.focus();
		Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(el, want);
		if (el.value !== want && !(type === 'range' && +el.value === +want)) return say({err: 'did not accept ' + JSON.stringify(want) + ' (a ' + type + ' field; it now holds ' + JSON.stringify(el.value) + '). Dates are YYYY-MM-DD, times HH:MM'});
		commit();
		return say({kind: 'done', value: el.value});
	}
	if (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.isContentEditable) return say({kind: 'text'});
	return say({err: 'is not a field; use click'});
}`

type fillState struct {
	Kind    string `json:"kind"`
	Checked bool   `json:"checked"`
	Value   string `json:"value"`
	Err     string `json:"err"`
}

type fillResult struct {
	Ref   string      `json:"ref"`
	Error string      `json:"error,omitempty"`
	Field *typedField `json:"field,omitempty"`
}

func fillStep(ref, value string) (fillState, error) {
	var st fillState
	out, err := callOnRef(ref, fillScript, value)
	if err != nil {
		return st, err
	}
	if json.Unmarshal([]byte(out), &st) != nil {
		return st, errBadResultShape
	}
	switch st.Err {
	case "":
		return st, nil
	case "gone":
		return st, errUnknownRef
	}
	return st, errors.New("element " + ref + " " + st.Err)
}

func parseSwitch(value string) (on, ok bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "on", "yes", "checked":
		return true, true
	case "false", "off", "no", "unchecked":
		return false, true
	}
	return false, false
}

// fillField sets one control and returns what it holds afterwards.
func fillField(ref, value string) (*typedField, error) {
	st, err := fillStep(ref, value)
	if err != nil {
		return nil, err
	}
	switch st.Kind {
	case "done":
		return &typedField{Value: st.Value, Length: len([]rune(st.Value))}, nil
	case "text":
		return typeIntoRef(ref, value, false)
	}
	on, ok := parseSwitch(value)
	if !ok {
		return nil, fmt.Errorf("element %s is a %s box; its value must be true or false", ref, st.Kind)
	}
	if st.Checked != on {
		if st.Kind == "radio" && !on {
			return nil, fmt.Errorf("element %s is a radio button; choose another one instead of clearing it", ref)
		}
		x, y, err := aimAtRef(ref)
		if err != nil {
			return nil, err
		}
		clickAt(x, y)
		if st, err = fillStep(ref, value); err != nil {
			return nil, err
		}
		if st.Checked != on {
			return nil, fmt.Errorf("element %s was clicked but did not become %t", ref, on)
		}
	}
	return &typedField{Value: fmt.Sprint(on), Length: len(fmt.Sprint(on))}, nil
}

// mcpFillHandler answers POST /fill. Fields are set in order, and a field that
// fails does not stop the rest: the answer says which ones did.
func mcpFillHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Fields []struct {
			Ref   string `json:"ref"`
			Value string `json:"value"`
		} `json:"fields"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Fields) == 0 || len(body.Fields) > fillMaxFields {
		http.Error(w, fmt.Sprintf("fields required (1 to %d)", fillMaxFields), http.StatusBadRequest)
		return
	}
	if cdpClient == nil || !cdpClient.Available() {
		writeAimError(w, errCDPUnavailable)
		return
	}
	results := make([]fillResult, 0, len(body.Fields))
	rep, _ := reportAction(func() error {
		for _, f := range body.Fields {
			res := fillResult{Ref: strings.TrimSpace(f.Ref)}
			field, err := fillField(res.Ref, f.Value)
			if err != nil {
				res.Error = err.Error()
			}
			res.Field = field
			results = append(results, res)
		}
		return nil
	})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"results": results, "report": rep})
}
