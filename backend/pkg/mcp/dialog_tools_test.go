package mcp

import (
	"strings"
	"testing"
)

func TestDialogFields(t *testing.T) {
	text := "yes please"
	body := map[string]any{"ref": "e1"}
	dialogParams{}.addTo(body)
	if len(body) != 1 {
		t.Fatalf("by default nothing is said about dialogs: %v", body)
	}
	dialogParams{AcceptDialog: true, PromptText: &text}.addTo(body)
	if body["accept_dialog"] != true || body["prompt_text"] != text {
		t.Fatalf("body = %v", body)
	}
}

func TestAcceptedDialogsAreReported(t *testing.T) {
	got := parseEffect([]byte(`{"changed":true,"events":[{"kind":"confirm","text":"Delete?","accepted":true},{"kind":"prompt","text":"Name?","accepted":true}]}`)).String()
	for _, want := range []string{`confirm "Delete?"; the answer was yes`, `for text with "Name?" and was answered`} {
		if !strings.Contains(got, want) {
			t.Errorf("%q does not contain %q", got, want)
		}
	}
}
