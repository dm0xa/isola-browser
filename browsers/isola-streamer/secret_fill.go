package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// A named secret is filled by one script that also checks where it is running,
// so the page cannot change between the check and the fill. The script runs in a
// world of its own: the page can redefine what String or location helpers do in
// its own world, but not in this one.
const secretWorld = "isola"

// secretFillScript takes password fields only, because every other field's value
// comes back in a snapshot. It never returns the value.
const secretFillScript = `function(value, sites){
	var el = this.nodeType === 1 ? this : this.parentElement;
	if (el && el.tagName === 'LABEL' && el.control) el = el.control;
	if (!el || !el.isConnected) return 'gone';
	var host = location.hostname.toLowerCase().replace(/\.$/, '');
	if (window !== window.top || el.ownerDocument !== document) return 'is in a frame; a secret is only filled in the page itself';
	if (location.protocol !== 'https:') return 'is on a page without https; a secret is not filled there';
	if (!sites.some(function(s){ return host === s || host.endsWith('.' + s); })) return 'is on ' + host + ', where this secret may not be used';
	if (el.tagName !== 'INPUT' || el.type !== 'password') return 'is not a password field; a secret is only filled into one';
	if (el.matches(':disabled') || el.readOnly) return 'is disabled or read-only';
	el.focus();
	el.value = value;
	el.dispatchEvent(new InputEvent('input', {bubbles: true, composed: true, inputType: 'insertText'}));
	el.dispatchEvent(new Event('change', {bubbles: true}));
	return el.value === value ? 'ok' : 'did not keep the secret';
}`

// isolatedWorld returns the execution context of the page's isola world.
func isolatedWorld() (int, error) {
	raw, err := cdpClient.callWithResult("Page.getFrameTree", nil, 3*time.Second)
	if err != nil {
		return 0, err
	}
	var tree struct {
		FrameTree struct {
			Frame struct {
				ID string `json:"id"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if json.Unmarshal(raw, &tree) != nil || tree.FrameTree.Frame.ID == "" {
		return 0, errBadResultShape
	}
	raw, err = cdpClient.callWithResult("Page.createIsolatedWorld", map[string]interface{}{
		"frameId": tree.FrameTree.Frame.ID, "worldName": secretWorld,
	}, 3*time.Second)
	if err != nil {
		return 0, err
	}
	var world struct {
		ID int `json:"executionContextId"`
	}
	if json.Unmarshal(raw, &world) != nil || world.ID == 0 {
		return 0, errBadResultShape
	}
	return world.ID, nil
}

func fillSecret(ref, value string, sites []string) error {
	if cdpClient == nil || !cdpClient.Available() {
		return errCDPUnavailable
	}
	world, err := isolatedWorld()
	if err != nil {
		return err
	}
	out, err := callOnRefIn(world, ref, secretFillScript, value, sites)
	switch {
	case err != nil:
		return err
	case out == "ok":
		return nil
	case out == "gone":
		return errUnknownRef
	}
	return errors.New("element " + ref + " " + out)
}

// mcpSecretHandler answers POST /secret. It is a route of its own so that an
// older image, which cannot check the site, answers 404 instead of typing the
// value.
func mcpSecretHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Ref   string   `json:"ref"`
		Value string   `json:"value"`
		Sites []string `json:"sites"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Ref == "" || body.Value == "" || len(body.Sites) == 0 {
		http.Error(w, "ref, value and sites required", http.StatusBadRequest)
		return
	}
	if !strictCerts() {
		http.Error(w, "this session does not check certificates", http.StatusForbidden)
		return
	}
	if err := fillSecret(strings.TrimSpace(body.Ref), body.Value, body.Sites); err != nil {
		writeAimError(w, err)
		return
	}
	fmt.Fprint(w, "ok")
}
