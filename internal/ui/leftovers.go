package ui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bhaveshdas/homedev/internal/core"
)

func leftoverLabel(x core.Leftover) string {
	name := x.Project
	if name == "" {
		name = "(deleted folder)"
	}
	if x.Kind == "containers" {
		return fmt.Sprintf("%s · %d containers", name, len(x.IDs))
	}
	return fmt.Sprintf("%s · %s pid %d %v", name, x.Proc, x.PID, x.Ports)
}

func (m *model) leftoverKey(k string) tea.Cmd {
	n := len(m.sys.leftovers)
	switch k {
	case "esc", "q", "z":
		m.showLeft = false
	case "j", "down":
		m.pick = max(0, min(n-1, m.pick+1))
	case "k", "up":
		m.pick = max(0, m.pick-1)
	case "K", "enter":
		if m.pick < n {
			x := m.sys.leftovers[m.pick]
			m.ask("Stop "+leftoverLabel(x)+"?", func() tea.Msg {
				if err := core.StopLeftover(x); err != nil {
					return fail(err)
				}
				return noteMsg{text: "stopped " + leftoverLabel(x)}
			})
		}
	}
	return nil
}

func (m *model) leftoverView() ([]string, int) {
	out := []string{title.Render("Leftovers") + dim.Render("  still running, not being worked on · enter stop · esc close"), ""}
	at := 0
	for i, x := range m.sys.leftovers {
		if i == m.pick {
			at = len(out) + 1
		}
		out = append(out, row(i == m.pick, leftoverLabel(x)), dim.Render("    "+core.Sanitize(x.Reason)))
	}
	if len(m.sys.leftovers) == 0 {
		out = append(out, dim.Render("nothing left over"))
	}
	return out, at
}
