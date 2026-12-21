package ui

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bhaveshdas/homedev/internal/core"
)

// prompt asks for one line of text.
func (m *model) prompt(label string, submit func(string) tea.Cmd) {
	m.label, m.value, m.submit = label, "", submit
}

func (m *model) promptKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.label = ""
	case "enter":
		m.label = ""
		if v := strings.TrimSpace(core.Sanitize(m.value)); v != "" {
			return m.submit(v)
		}
	default:
		typed(&m.value, msg)
	}
	return nil
}

func session(name string, dirs []string) tea.Cmd {
	c, err := core.Session(name, dirs)
	if err != nil {
		return func() tea.Msg { return fail(err) }
	}
	return tea.ExecProcess(c, func(err error) tea.Msg {
		if err != nil {
			return fail(err)
		}
		return doneMsg{}
	})
}

// editNote opens the note in a terminal editor, or a GUI one told to wait.
func editNote(p core.Project) tea.Cmd {
	path := core.NotePath(p.Path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return func() tea.Msg { return fail(err) }
	}
	for _, e := range []string{os.Getenv("VISUAL"), os.Getenv("EDITOR"), "nano", "vim"} {
		f := strings.Fields(e)
		if len(f) == 0 {
			continue
		}
		if _, err := exec.LookPath(f[0]); err != nil {
			continue
		}
		if slices.Contains([]string{"code", "cursor", "zed", "subl"}, filepath.Base(f[0])) && !slices.Contains(f, "--wait") {
			f = append(f, "--wait")
		}
		return tea.ExecProcess(exec.Command(f[0], append(f[1:], path)...), func(error) tea.Msg { return doneMsg{} })
	}
	return func() tea.Msg { return fail(errors.New("no editor found: set $EDITOR")) }
}

func (m *model) workspaceNames() []string { return slices.Sorted(maps.Keys(m.spaces)) }

func (m *model) openWorkspaces() {
	w, err := core.LoadWorkspaces()
	if err != nil {
		m.note = noteMsg{err.Error(), true}
		return
	}
	m.spaces, m.showSpaces, m.pick = w, true, 0
}

func (m *model) workspaceKey(k string, p core.Project) tea.Cmd {
	names := m.workspaceNames()
	name := ""
	if m.pick < len(names) {
		name = names[m.pick]
	}
	dirs := m.spaces[name]
	switch k {
	case "esc", "q", "W":
		m.showSpaces = false
	case "j", "down":
		m.pick = max(0, min(len(names)-1, m.pick+1))
	case "k", "up":
		m.pick = max(0, m.pick-1)
	case "a":
		m.prompt("Add or remove "+p.Name+" in workspace: ", func(v string) tea.Cmd {
			added, err := core.Toggle(v, p.Path)
			if err != nil {
				return func() tea.Msg { return fail(err) }
			}
			m.openWorkspaces()
			verb := "removed from"
			if added {
				verb = "added to"
			}
			return note("%s %s %s", p.Name, verb, v)
		})
	}
	if name == "" {
		return nil
	}
	switch k {
	case "s", "enter":
		for _, d := range dirs {
			if c, ok := core.Load(d).Command("start"); ok && !core.Trusted(d, c) {
				return note("%s is not approved yet: select it and press s once", filepath.Base(d))
			}
		}
		m.showSpaces = false
		return func() tea.Msg {
			report, err := core.StartAll(dirs)
			return noteMsg{text: strings.Join(report, " · "), bad: err != nil}
		}
	case "S":
		m.ask("Stop everything in workspace "+name+"?", func() tea.Msg {
			n, err := core.StopAll(dirs)
			if err != nil {
				return fail(err)
			}
			return noteMsg{text: fmt.Sprintf("stopped %d process(es) in %s", n, name)}
		})
	case "w":
		return session(name, dirs)
	}
	return nil
}

func (m *model) workspaceView() ([]string, int) {
	out := []string{title.Render("Workspaces") + dim.Render("  s start  S stop  w session  a add/remove selected project  esc"), ""}
	at := 0
	for i, n := range m.workspaceNames() {
		if i == m.pick {
			at = len(out)
		}
		out = append(out, row(i == m.pick, n))
		for _, d := range m.spaces[n] {
			dot := dim.Render("○")
			if slices.ContainsFunc(m.sys.procs, func(x core.Proc) bool { return core.Belongs(x.Dir, d) }) {
				dot = green.Render("●")
			}
			out = append(out, "  "+dot+" "+filepath.Base(d))
		}
	}
	if len(m.spaces) == 0 {
		out = append(out, dim.Render("none yet: press a to put the selected project in one"))
	}
	return out, at
}
