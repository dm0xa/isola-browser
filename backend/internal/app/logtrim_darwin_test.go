//go:build darwin

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrimLogFileKeepsOneBackupAndAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "isola.log")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	got, ok := appendModeFilePath(f)
	if !ok {
		t.Fatal("append-mode regular file not recognised")
	}
	if real, _ := filepath.EvalSymlinks(path); got != real && got != path {
		t.Fatalf("path = %q, want %q", got, path)
	}

	old := strings.Repeat("old line\n", 200)
	if _, err := f.WriteString(old); err != nil {
		t.Fatal(err)
	}
	if err := trimLogFile(f, path, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("new line\n"); err != nil {
		t.Fatal(err)
	}

	backup, _ := os.ReadFile(path + ".1")
	if string(backup) != old {
		t.Fatalf("backup has %d bytes, want %d", len(backup), len(old))
	}
	current, _ := os.ReadFile(path)
	if string(current) != "new line\n" {
		t.Fatalf("log after trim = %q; writes must continue at the start", current)
	}

	if err := trimLogFile(f, path, 1<<20); err != nil {
		t.Fatal(err)
	}
	if current, _ := os.ReadFile(path); string(current) != "new line\n" {
		t.Fatal("a file under the cap was trimmed")
	}
}

func TestAppendModeFilePathRejectsNonAppend(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "plain.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, ok := appendModeFilePath(f); ok {
		t.Fatal("a non-append file must not be trimmed: truncation would leave a sparse file")
	}
}
