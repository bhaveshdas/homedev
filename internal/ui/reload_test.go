package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunsWhatTheFilesSayNow(t *testing.T) {
	m, p := project(t, `{"test":"x"}`)
	os.WriteFile(filepath.Join(p.Path, ".homedev.yml"), []byte("commands:\n  test: echo NEW\n"), 0o644)
	press(m, "t") // the project was scanned before the file changed
	if got := strings.Join(m.review, "\n"); !strings.Contains(got, "echo NEW") {
		t.Errorf("prompt is out of date: %s", got)
	}
}
