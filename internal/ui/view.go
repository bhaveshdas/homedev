package ui

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhaveshdas/homedev/internal/core"
)

var (
	accent = lipgloss.AdaptiveColor{Light: "25", Dark: "81"}
	dim    = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "244", Dark: "243"})
	bold   = lipgloss.NewStyle().Bold(true)
	title  = lipgloss.NewStyle().Bold(true).Foreground(accent)
	green  = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	yellow = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	red    = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	cursor = lipgloss.NewStyle().Reverse(true)
)

// Keys is the dashboard cheat sheet, shared by the ? screen and `dev help`.
const keysLeft = `MOVE
  j k     up, down
  h l     switch panel
  1-7     detail tabs
  /       filter projects
  x       all project commands

RUN
  s  start          S  stop
  r  restart        L  follow logs
  t  test           b  build
  i  install        n  lint
  F  format

OPEN
  e  editor         c  shell
  o  browser        g  lazygit`

const keysRight = `NOTES AND SESSIONS
  N  quick note     m  edit notes
  w  tmux session   W  workspaces

GIT
  f  fetch          p  pull
  P  push

DOCKER
  u  compose up     D  compose down
  C  cleanup and memory
  tab 4: enter start/stop, v logs, a shell

LOGS (tab 6, l)
  j k scroll  / search  , . switch
  y copy      G follow

PORTS AND LEFTOVERS
  K  kill (tab 5)   z  leftovers

  R  rescan         q  quit`

// Keys lays the two halves side by side.
func Keys() string {
	return lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(46).Render(keysLeft), keysRight)
}

// box draws a bordered panel of exactly w×h cells, scrolling to keep line at visible.
func box(lines []string, at, w, h int, active bool) string {
	inner, rows := w-4, h-2
	off := 0
	if at >= rows {
		off = at - rows + 1
	}
	out := make([]string, rows)
	for i := range out {
		if i+off < len(lines) {
			out[i] = ansi.Truncate(lines[i+off], inner, "…")
		}
	}
	border := lipgloss.TerminalColor(lipgloss.Color("8"))
	if active {
		border = accent
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).
		Padding(0, 1).Width(w - 2).Render(strings.Join(out, "\n"))
}

func (m *model) View() string {
	if m.w < 60 || m.h < 12 {
		return "homedev needs at least a 60×12 terminal (q to quit)"
	}
	if m.help {
		keys := Keys()
		if m.w < 90 {
			keys = keysLeft + "\n\n" + keysRight
		}
		lines := strings.Split(keys, "\n")
		top := max(0, min(m.scroll, len(lines)-(m.h-4)))
		return title.Render(" homedev keys") + "\n" + box(lines[top:], 0, m.w, m.h-2, true) + "\n" +
			dim.Render(" j/k scroll · any other key closes · terminal commands: dev help")
	}
	lw := min(42, max(26, m.w/3))
	rw, h := m.w-lw, m.h-2
	p, i, ok := m.current()

	running := 0
	for _, x := range m.projects {
		if m.running(x) {
			running++
		}
	}
	head := title.Render(" homedev ") + dim.Render(fmt.Sprintf(" %d projects · %d running · %d ports", len(m.projects), running, len(m.sys.listeners)))
	failed := 0
	for _, x := range m.sys.all {
		if x.Failed {
			failed++
		}
	}
	if failed > 0 {
		head += red.Render(fmt.Sprintf("  %d failed", failed))
	}
	if n := len(m.sys.leftovers); n > 0 {
		head += yellow.Render(fmt.Sprintf("  %d leftover (z)", n))
	}
	if m.scanning {
		head += yellow.Render("  scanning…")
	}
	if _, err := exec.LookPath("lsof"); err != nil {
		head += red.Render("  lsof missing: ports hidden (dev doctor)")
	}
	if m.loaded && !m.sys.dockerOK {
		head += yellow.Render("  docker unavailable")
	}

	var left []string
	at := 0
	if m.filtering || m.filter != "" {
		left = append(left, title.Render("/"+m.filter))
		at = 1
	}
	at += i
	for _, x := range m.visible() {
		dot := dim.Render("○")
		if m.running(x) {
			dot = green.Render("●")
		} else if slices.ContainsFunc(m.sys.all, func(b bg) bool { return core.Belongs(b.Dir, x.Path) && b.Failed }) {
			dot = red.Render("✗")
		}
		var mark string
		g := m.git[x.Path]
		if n := len(g.Changes); n > 0 {
			mark += yellow.Render(fmt.Sprintf(" ±%d", n))
		}
		if g.Ahead > 0 {
			mark += green.Render(fmt.Sprintf(" ↑%d", g.Ahead))
		}
		if g.Behind > 0 {
			mark += red.Render(fmt.Sprintf(" ↓%d", g.Behind))
		}
		if core.ReadNote(x.Path) != "" {
			mark += dim.Render(" ✎")
		}
		name := ansi.Truncate(x.Name, max(4, lw-6-ansi.StringWidth(mark)), "…")
		if x.Path == p.Path {
			name = cursor.Render(name)
		}
		left = append(left, dot+" "+name+mark)
	}
	if len(left) == 0 && !m.scanning {
		left = []string{dim.Render("no projects found")}
	}

	var right []string
	rat := 0
	switch {
	case m.review != nil:
		var all []string
		for _, l := range m.review {
			all = append(all, strings.Split(ansi.Hardwrap(l, rw-4, true), "\n")...)
		}
		if rows := h - 3; len(all) > h-2 {
			m.reviewTop = min(m.reviewTop, len(all)-rows)
			right = append([]string{yellow.Render(fmt.Sprintf("j k to read it all (%d more lines)", len(all)-rows-m.reviewTop))}, all[m.reviewTop:]...)
		} else {
			m.reviewTop, right = 0, all
		}
	case m.showLeft:
		right, rat = m.leftoverView()
	case m.showSpaces:
		right, rat = m.workspaceView()
	case m.cleanup:
		right = m.cleanupView()
	case m.palette:
		right = []string{title.Render("Run in "+p.Name) + "  " + dim.Render("enter run · esc close"), "> " + m.query + "█", ""}
		for j, c := range m.paletteItems(p) {
			right = append(right, row(j == m.pick, fmt.Sprintf("%-18s", c.Name))+" "+dim.Render(c.Run))
		}
		rat = m.pick + 3
	case ok:
		var tabs []string
		for t, n := range tabNames {
			s := fmt.Sprintf("%d %s", t+1, n)
			if t == m.tab {
				s = title.Underline(true).Render(s)
			} else {
				s = dim.Render(s)
			}
			tabs = append(tabs, s)
		}
		body, sel := m.detail(p, h-4)
		right = append([]string{strings.Join(tabs, "  "), ""}, body...)
		if sel >= 0 {
			rat = sel + 2
		}
	}

	foot := dim.Render(" s start  S stop  t test  b build  x commands  g git  e edit  / filter  ? help  q quit")
	if m.note.text != "" {
		st := green
		if m.note.bad {
			st = red
		}
		foot = " " + st.Render(m.note.text) + dim.Render("  · ? help")
	}
	if m.label != "" {
		foot = " " + title.Render(m.label) + core.Sanitize(m.value) + "█"
	}
	if m.confirm != "" {
		foot = " " + yellow.Bold(true).Render(m.confirm+" [y/N]")
	}
	return ansi.Truncate(head, m.w, "…") + "\n" +
		lipgloss.JoinHorizontal(lipgloss.Top, box(left, at, lw, h, !m.right), box(right, rat, rw, h, m.right)) + "\n" +
		ansi.Truncate(foot, m.w, "…")
}

func row(on bool, s string) string {
	if on {
		return cursor.Render(s)
	}
	return s
}

func field(k, v string) string { return dim.Render(fmt.Sprintf("%-10s", k)) + v }

// detail renders the active tab; sel is the line holding the cursor, or -1.
func (m *model) detail(p core.Project, height int) (out []string, sel int) {
	sel = -1
	add := func(s ...string) { out = append(out, s...) }
	on := func(j int) bool {
		if m.right && m.row == j {
			sel = len(out)
			return true
		}
		return false
	}
	g := m.git[p.Path]
	switch m.tab {
	case tabOverview:
		add(bold.Render(p.Name))
		if p.Desc != "" {
			add(p.Desc)
		}
		home, _ := os.UserHomeDir()
		add("", field("path", strings.Replace(p.Path, home, "~", 1)), field("stack", strings.Join(p.Stack, ", ")))
		if g.Repo {
			state := green.Render("clean")
			if g.Hidden {
				state = dim.Render("changes hidden until approved (press f)")
			} else if len(g.Changes) > 0 {
				state = yellow.Render(fmt.Sprintf("%d changed", len(g.Changes)))
			}
			sync := fmt.Sprintf("↑%d ↓%d", g.Ahead, g.Behind)
			if g.Hidden {
				sync = ""
			} else if !g.Upstream {
				sync = dim.Render("no upstream")
			}
			add(field("git", g.Branch+"  "+state+"  "+sync))
			if len(g.Commits) > 0 {
				add(field("last", g.Commits[0]))
			}
		}
		for _, x := range m.sys.procs {
			if core.Belongs(x.Dir, p.Path) {
				add(field("running", green.Render(x.Command)+fmt.Sprintf("  pid %d", x.PID)))
			}
		}
		for _, x := range m.sys.all {
			if core.Belongs(x.Dir, p.Path) && !x.Alive {
				st := dim.Render(x.State())
				if x.Failed {
					st = red.Render(x.State())
				}
				add(field("last run", x.Command+" "+st+dim.Render("  6 for log, S to clear")))
			}
		}
		for _, l := range m.listeners(p) {
			add(field("port", green.Render(fmt.Sprintf("http://localhost:%d", l.Port))+dim.Render("  "+l.Proc)))
		}
		if cs := m.containers(p); len(cs) > 0 {
			up := 0
			for _, c := range cs {
				if c.State == "running" {
					up++
				}
			}
			add(field("docker", fmt.Sprintf("%d/%d containers up", up, len(cs))))
		}
		for _, c := range core.Conflicts(m.projects, p, m.sys.listeners, m.sys.containers) {
			add(field("conflict", red.Render(c.String())))
		}
		for _, w := range p.Warnings {
			add(field("warning", yellow.Render(w)))
		}
		if n := core.ReadNote(p.Path); n != "" {
			lines := strings.Split(n, "\n")
			add("", title.Render("Notes")+dim.Render("  7 for all"))
			for _, l := range lines[max(0, len(lines)-3):] {
				add(core.Sanitize(l))
			}
		}
		add("", title.Render("Quick commands"))
		for _, v := range core.Verbs {
			if c, ok := p.Command(v); ok {
				add(field(v, c.Run))
			}
		}
		if len(p.Commands) == 0 {
			add(dim.Render("none detected: add commands: to .homedev.yml"))
		}
	case tabCommands:
		for j, c := range p.Commands {
			add(row(on(j), fmt.Sprintf("%-18s", c.Name)) + " " + c.Run + dim.Render("  ("+c.Source+")"))
		}
		if len(p.Commands) == 0 {
			add(dim.Render("no commands detected"))
		}
	case tabGit:
		if !g.Repo {
			add(dim.Render("not a git repository"))
			break
		}
		if g.Hidden {
			add(field("branch", g.Branch), "", dim.Render("git has not been run here: a repository's config can run programs."), dim.Render("Press f to review and approve, or run any command."))
			break
		}
		add(field("branch", g.Branch), "", title.Render(fmt.Sprintf("Changes (%d)", len(g.Changes))))
		for j, c := range g.Changes {
			if j == 15 {
				add(dim.Render(fmt.Sprintf("… %d more", len(g.Changes)-j)))
				break
			}
			add(c)
		}
		add("", title.Render("Recent commits"))
		add(g.Commits...)
		add("", dim.Render("g lazygit  f fetch  p pull  P push"))
	case tabDocker:
		cs := m.containers(p)
		for j, c := range cs {
			st := dim.Render(c.Status)
			if c.State == "running" {
				st = green.Render(c.Status)
			}
			add(row(on(j), c.Name)+"  "+st, dim.Render("    "+c.Image+"  "+c.Ports))
		}
		if len(cs) == 0 {
			add(dim.Render("no compose containers for this project"))
		}
		add("", dim.Render("u up -d  D down  enter start/stop  v logs  a shell"))
	case tabPorts:
		rows, own := m.portRows(p)
		add(title.Render("This project"))
		if own == 0 {
			add(dim.Render("nothing listening"))
		}
		for j, l := range rows {
			if j == own {
				add("", title.Render("Everything else"))
			}
			where := ""
			if i := core.Owner(m.projects, l.Dir); i >= 0 {
				where = m.projects[i].Name
			}
			add(row(on(j), fmt.Sprintf(":%-6d", l.Port)) + fmt.Sprintf(" %-16s pid %-7d ", l.Proc, l.PID) + dim.Render(where))
		}
		add("", dim.Render("K kill selected"))
	case tabNotes:
		add(dim.Render("N add a line   m open in editor"), "")
		if n := core.ReadNote(p.Path); n != "" {
			lines := strings.Split(n, "\n")
			for _, l := range lines[max(0, len(lines)-max(1, height-2)):] {
				add(core.Sanitize(l))
			}
		} else {
			add(dim.Render("no notes yet"))
		}
	case tabLogs:
		add(m.logTab(p, height)...)
	}
	return
}
