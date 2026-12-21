package ui

import (
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bhaveshdas/homedev/internal/core"
)

type usageMsg []string

// Every prune asks first. None of them removes named volumes (database data).
var prunes = []struct {
	key, label, ask string
	args            []string
}{
	{"1", "safe prune      stopped containers, unused networks, dangling images and build cache",
		"Remove ALL stopped containers (every project), unused networks and dangling images/cache?",
		[]string{"system", "prune", "-f"}},
	{"2", "build cache     all of it (next builds are slower)",
		"Delete the whole build cache?", []string{"builder", "prune", "-af"}},
	{"3", "unused images   every image no container uses (re-pulled or rebuilt later)",
		"Delete every image not used by a container? Locally built ones must be rebuilt.",
		[]string{"image", "prune", "-af"}},
	{"4", "anonymous volumes not used by any container (named volumes are kept)",
		"Delete unused anonymous volumes? Their data cannot be recovered.",
		[]string{"volume", "prune", "-f"}},
}

func dockerUsage() tea.Msg {
	var out []string
	for _, q := range []struct {
		title string
		args  []string
	}{
		{"Disk", []string{"system", "df"}},
		{"Memory (running containers)", []string{"stats", "--no-stream", "--format", "table {{.Name}}\t{{.MemUsage}}\t{{.CPUPerc}}"}},
	} {
		b, err := exec.Command("docker", q.args...).Output()
		if err != nil {
			return usageMsg{"docker is unavailable"}
		}
		out = append(out, title.Render(q.title))
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			out = append(out, core.Sanitize(l))
		}
		out = append(out, "")
	}
	return usageMsg(out)
}

func (m *model) cleanupKey(k string) tea.Cmd {
	switch k {
	case "esc", "q", "C":
		m.cleanup = false
	default:
		for _, p := range prunes {
			if p.key == k {
				run := quiet("docker "+strings.Join(p.args[:2], " "), "", append([]string{"docker"}, p.args...)...)
				m.ask(p.ask, func() tea.Msg { return run() })
			}
		}
	}
	return nil
}

func (m *model) cleanupView() []string {
	out := []string{title.Render("Docker cleanup") + dim.Render("  press a number (asks first) · esc close"), ""}
	for _, p := range prunes {
		out = append(out, bold.Render(p.key)+"  "+p.label)
	}
	out = append(out, "")
	if m.usage == nil {
		return append(out, dim.Render("measuring…"))
	}
	return append(out, m.usage...)
}
