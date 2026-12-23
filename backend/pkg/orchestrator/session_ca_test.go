package orchestrator

import (
	"slices"
	"testing"
)

func TestSessionCAArgs(t *testing.T) {
	if got := sessionCAArgs(""); got != nil {
		t.Fatalf("no CA must leave the container unchanged, got %v", got)
	}
	want := []string{"-e", "ISOLA_SESSION_CA_PEM=PEM"}
	if got := sessionCAArgs("PEM"); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
