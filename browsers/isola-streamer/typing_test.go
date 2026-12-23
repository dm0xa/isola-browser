package main

import "testing"

// Widgets such as date pickers read a field on key events. Text that arrives
// without any is in the box and gone again on submit.
func TestTypeTextPressesKeys(t *testing.T) {
	t.Parallel()
	c, capture := newCaptureCDP(t)

	text := "01/15/2027 a@B é"
	c.typeText(text)

	cmds := waitInputCommands(t, capture, expectedInputCommands(text))
	if got := wireText(cmds); got != text {
		t.Fatalf("typed text = %q, want %q", got, text)
	}
	if len(cmds) != expectedInputCommands(text) {
		t.Fatalf("%d commands, want %d", len(cmds), expectedInputCommands(text))
	}
}

// A newline typed as a key is Enter, which submits a form, and a long text one
// key at a time is slow. Both are inserted, followed by one harmless key.
func TestTypeTextInsertsLinesAndLongText(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"one\ntwo", "tab\there", string(make([]byte, typeByKeyMax+1))} {
		c, capture := newCaptureCDP(t)
		c.typeText(text)
		cmds := waitInputCommands(t, capture, 3)
		if cmds[0].Method != "Input.insertText" || cmds[0].Params["text"] != text {
			t.Fatalf("first command = %+v, want the text inserted", cmds[0])
		}
		if len(cmds) != 3 || cmds[1].Params["key"] != "End" || cmds[2].Params["type"] != "keyUp" {
			t.Fatalf("want an End key after the text, got %+v", cmds[1:])
		}
	}
}
