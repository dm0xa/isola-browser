package main

import (
	"log"
	"strings"
	"unicode"
	"unicode/utf8"
)

// typeByKeyMax is the longest text typed one key at a time.
const typeByKeyMax = 200

// typeAgentText types into the focused field for an agent. It is not an input
// event, so a viewer cannot send it past the password guard. Without a browser
// the text is queued like any typed text.
func typeAgentText(text string) {
	if cdpClient == nil || !cdpClient.Available() {
		handleInputEvent(mustJSON(inputEvent{Type: "type", Text: text}))
		return
	}
	noteInputActivity(true)
	if !cdpClient.iframeHasKeyFocus() {
		_ = cdpClient.ensureFocus()
	}
	cdpClient.typeText(text)
}

// typeText types an agent's text the way a person would, with key events:
// date pickers, input masks and search suggestions act on them, and some drop
// text that appeared without any. Line breaks and tabs would act as Enter and
// Tab, and long text would be slow, so those are inserted and followed by one
// key that changes nothing.
func (c *CDPClient) typeText(text string) bool {
	if utf8.RuneCountInString(text) > typeByKeyMax || strings.ContainsFunc(text, unicode.IsControl) {
		if err := c.insertText(text); err != nil {
			log.Printf("input: insert text: %v", err)
			return false
		}
		return c.dispatchChord("End") == nil
	}
	for _, r := range text {
		var err error
		if r > unicode.MaxASCII {
			err = c.insertText(string(r))
		} else {
			err = c.typeKey(string(r))
		}
		if err != nil {
			log.Printf("input: type: %v", err)
			return false
		}
	}
	return true
}

// typeKey presses and releases one printable ASCII character, "+" included,
// which a chord could not name.
func (c *CDPClient) typeKey(ch string) error {
	def, ok := cdpKeyDefForToken(ch)
	if !ok {
		return c.insertText(ch)
	}
	mods := 0
	if strings.Contains(shiftedChars, ch) {
		mods = cdpModShift
	}
	if err := c.dispatchKeyEvent("keyDown", def, mods, chordKeyText(ch)); err != nil {
		return err
	}
	return c.dispatchKeyEvent("keyUp", def, mods, "")
}

// shiftedChars is what a US layout types with Shift held.
const shiftedChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$%^&*()_+{}|:\"<>?~"
