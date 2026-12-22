package mcp

import (
	"reflect"
	"strings"
	"testing"
)

// Agents choose a mode from these two texts alone: ordinary browsing must stay
// in the default mode.
func TestAgentsAreToldToKeepTheDefaultMode(t *testing.T) {
	f, ok := reflect.TypeOf(createSessionParams{}).FieldByName("Mode")
	if !ok {
		t.Fatal("createSessionParams has no Mode field")
	}
	mode := f.Tag.Get("jsonschema")
	if !strings.HasPrefix(mode, "Omit it to get hostile, the default") {
		t.Errorf("mode description does not lead with the default: %q", mode)
	}
	if strings.Contains(mode, "ordinary browsing") {
		t.Errorf("mode description steers ordinary browsing to restricted: %q", mode)
	}
	if !strings.Contains(serverInstructions, "Leave mode out of create_session") {
		t.Error("server instructions do not say to leave mode out")
	}
}
