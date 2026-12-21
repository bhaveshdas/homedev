package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bhaveshdas/homedev/internal/core"
)

func press(m *model, keys ...string) {
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		}
		m.Update(msg)
	}
}

func project(t *testing.T, scripts string) (*model, core.Project) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "package.json"), []byte(`{"scripts":`+scripts+`}`), 0o644)
	p := core.Load(d)
	m := &model{git: map[string]core.Git{}, projects: []core.Project{p}, sel: d, w: 120, h: 24}
	m.resetLog()
	return m, p
}

func TestUntrustedProjectShowsEverythingAndRefuses(t *testing.T) {
	scripts := []string{`"test":"echo ok"`}
	for i := range 40 {
		scripts = append(scripts, fmt.Sprintf(`"s%02d":"echo step%d"`, i, i))
	}
	scripts = append(scripts, `"zz":"touch LAST"`)
	m, p := project(t, "{"+strings.Join(scripts, ",")+"}")
	press(m, "t")
	if m.approve == nil {
		t.Fatal("no trust prompt")
	}
	seen := m.View()
	for range 40 {
		press(m, "j")
		seen += m.View()
	}
	if m.approve == nil || !strings.Contains(seen, "LAST") {
		t.Error("the end of a long review must be reachable before answering")
	}
	press(m, "x")
	if m.approve != nil || len(p.Commands) == 0 || core.Trusted(p.Path, p.Commands[0]) {
		t.Error("any other key must decline")
	}
}

func TestLogScrollAndSearch(t *testing.T) {
	m, p := project(t, `{"dev":"x"}`)
	path := core.LogPath(p.Path, "start")
	os.MkdirAll(filepath.Dir(path), 0o700)
	var b strings.Builder
	for i := range 200 {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	os.WriteFile(path, []byte(b.String()), 0o600)

	press(m, "6", "l")
	if !strings.Contains(m.View(), "line 199") {
		t.Fatal("should follow the newest line")
	}
	press(m, "k", "k")
	if m.log.top < 0 || strings.Contains(m.View(), "line 199") {
		t.Error("scrolling up should stop following")
	}
	press(m, "/", "line 42", "enter")
	if !strings.Contains(m.View(), "line 42") || m.filter != "" {
		t.Error("search should jump in the log, not filter projects")
	}
	press(m, "G")
	if m.log.top != -1 {
		t.Error("G should follow again")
	}
}
