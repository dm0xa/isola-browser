package main

import "time"

// A person who was asked to solve a captcha has no reason to type a password,
// and in the default mode the page may be served with a forged certificate. The
// relay opens their input with ?guard=password, and text then does not reach
// fields that hold passwords or card details.
//
// It protects a person from a mistake. A page that draws its own password box out
// of a plain text field is not recognised.

const guardPassword = "password"

const guardTimeout = 500 * time.Millisecond

// entersText reports whether an input message can put text into a field.
func entersText(msgType string) bool {
	switch msgType {
	case "type", "chord", "clipboard_set", "clipboard_sync":
		return true
	}
	return false
}

// secretFieldScript follows the focus into shadow roots and same-origin frames.
const secretFieldScript = `(function(){
	var el = document.activeElement;
	for (var i = 0; el && i < 20; i++) {
		if (el.shadowRoot && el.shadowRoot.activeElement) { el = el.shadowRoot.activeElement; continue; }
		if (el.tagName === 'IFRAME') {
			var d = null;
			try { d = el.contentDocument; } catch (e) {}
			if (!d) return 'frame';
			el = d.activeElement;
			continue;
		}
		break;
	}
	if (!el || !el.getAttribute) return 'no';
	if ((el.type || '').toLowerCase() === 'password') return 'yes';
	var auto = (el.getAttribute('autocomplete') || '').toLowerCase();
	return /password|cc-(number|csc|exp)|one-time-code/.test(auto) ? 'yes' : 'no';
})()`

// secretFieldFocused reports whether text would go into a password or card
// field now. It says yes for a frame it cannot look into, and when the
// page does not answer: a refused key can be pressed again, a password that was
// sent cannot be taken back.
func (c *CDPClient) secretFieldFocused() bool {
	c.frames.mu.Lock()
	frame := c.frames.key
	c.frames.mu.Unlock()
	// Keys go to the cross-origin frame that was clicked last, see sendKeys.
	if frame != nil && frame.alive() {
		v, err := frame.evaluate(secretFieldScript, guardTimeout)
		return err != nil || v != "no"
	}
	v, err := c.evaluateStringTimeout(secretFieldScript, guardTimeout)
	return err != nil || v != "no"
}
