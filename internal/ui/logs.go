package ui

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhaveshdas/homedev/internal/core"
)

var match = lipgloss.NewStyle().Foreground(lipgloss.Color("0")).Background(lipgloss.Color("3"))

// logView is the position in the log tab. top < 0 means follow the newest line.
type logView struct {
	which  int
	top    int
	query  string
	hit    int // line of the current search match
	height int // lines visible at the last draw
}

func (m *model) resetLog() { m.log = logView{top: -1, hit: -1, height: m.log.height} }

func (m *model) currentLog(p core.Project) (core.LogFile, []core.LogFile, bool) {
	all := core.Logs(p)
	if len(all) == 0 {
		return core.LogFile{}, nil, false
	}
	return all[m.log.which%len(all)], all, true
}

func logLines(path string) []string {
	lines := core.Tail(path, 5000)
	for i, l := range lines {
		// Progress bars redraw with \r: keep what would be left on screen.
		l = strings.TrimRight(l, "\r")
		l = l[strings.LastIndex(l, "\r")+1:]
		lines[i] = core.Sanitize(ansi.Strip(l))
	}
	return lines
}

func (m *model) scrollLog(lines, delta int) {
	last := max(0, lines-m.log.height)
	top := m.log.top
	if top < 0 {
		top = last
	}
	top = max(0, top+delta)
	if top >= last {
		top = -1 // back at the end: follow again
	}
	m.log.top = top
}

// search moves to the next line containing the query, going up (-1) or down.
func (m *model) search(lines []string, dir int) bool {
	q := strings.ToLower(m.log.query)
	if q == "" || len(lines) == 0 {
		return false
	}
	from := m.log.hit
	if from < 0 {
		from = len(lines) // newest first
		dir = -1
	}
	for n := 1; n <= len(lines); n++ {
		i := ((from+dir*n)%len(lines) + len(lines)) % len(lines)
		if strings.Contains(strings.ToLower(lines[i]), q) {
			m.log.hit = i
			m.log.top = max(0, min(i-m.log.height/2, len(lines)-m.log.height))
			return true
		}
	}
	return false
}

// copyText uses the system clipboard tool, or the terminal's OSC 52 sequence.
func copyText(text, what string) tea.Cmd {
	return func() tea.Msg {
		for _, argv := range [][]string{{"pbcopy"}, {"wl-copy"}, {"xclip", "-selection", "clipboard"}} {
			if _, err := exec.LookPath(argv[0]); err != nil {
				continue
			}
			c := exec.Command(argv[0], argv[1:]...)
			c.Stdin = strings.NewReader(text)
			if c.Run() == nil {
				return noteMsg{text: "copied " + what}
			}
		}
		fmt.Fprintf(os.Stderr, "\x1b]52;c;%s\x07", base64.StdEncoding.EncodeToString([]byte(text)))
		return noteMsg{text: "sent " + what + " to the terminal clipboard"}
	}
}

// logKey handles keys while the log panel has focus; handled is false otherwise.
func (m *model) logKey(p core.Project, k string) (cmd tea.Cmd, handled bool) {
	f, all, ok := m.currentLog(p)
	if !ok {
		return nil, false
	}
	lines := logLines(f.Path)
	switch k {
	case "j", "down":
		m.scrollLog(len(lines), 1)
	case "k", "up":
		m.scrollLog(len(lines), -1)
	case "ctrl+d", "pgdown":
		m.scrollLog(len(lines), m.log.height/2)
	case "ctrl+u", "pgup":
		m.scrollLog(len(lines), -m.log.height/2)
	case "G":
		m.log.top, m.log.hit, m.log.query = -1, -1, ""
	case ".", ",":
		d := 1
		if k == "," {
			d = len(all) - 1
		}
		which := (m.log.which + d) % len(all)
		m.resetLog()
		m.log.which = which
	case "/":
		m.prompt("Search log: ", func(q string) tea.Cmd {
			m.log.query, m.log.hit = q, -1
			if !m.search(lines, -1) {
				return note("%q not found", q)
			}
			return nil
		})
	case "n", "N":
		if m.log.query == "" {
			return nil, false // n keeps meaning lint without a search
		}
		m.search(lines, map[string]int{"n": -1, "N": 1}[k])
	case "y":
		top := m.log.top
		if top < 0 {
			top = max(0, len(lines)-m.log.height)
		}
		return copyText(strings.Join(lines[top:min(len(lines), top+m.log.height)], "\n"), "the visible lines"), true
	case "Y":
		return copyText(strings.Join(lines, "\n"), fmt.Sprintf("%d lines", len(lines))), true
	case "esc":
		if m.log.query == "" {
			return nil, false
		}
		m.log.query, m.log.hit, m.log.top = "", -1, -1
	default:
		return nil, false
	}
	return nil, true
}

func (m *model) logTab(p core.Project, height int) (out []string) {
	f, all, ok := m.currentLog(p)
	if !ok {
		return []string{dim.Render("no logs yet: press s to start the project")}
	}
	state := dim.Render("not running")
	for _, x := range m.sys.all {
		if x.Dir == p.Path && x.Command == f.Command {
			state = red.Render(x.State())
			if x.Alive {
				state = green.Render("running")
			} else if !x.Failed {
				state = dim.Render(x.State())
			}
		}
	}
	lines := logLines(f.Path)
	m.log.height = max(1, height-2)
	top := m.log.top
	follow := top < 0
	if follow {
		top = max(0, len(lines)-m.log.height)
	}
	head := title.Render(f.Command) + " " + state
	if len(all) > 1 {
		head += dim.Render(fmt.Sprintf("  %d/%d  , . switch", m.log.which%len(all)+1, len(all)))
	}
	if !follow {
		head += yellow.Render(fmt.Sprintf("  line %d/%d  G follow", top+1, len(lines)))
	}
	out = []string{head, dim.Render("l focus · j k scroll · / search · n N next · y copy · Y all · L full screen")}
	for i := top; i < min(len(lines), top+m.log.height); i++ {
		l := lines[i]
		if m.log.query != "" && strings.Contains(strings.ToLower(l), strings.ToLower(m.log.query)) {
			if i == m.log.hit {
				l = match.Render(l)
			} else {
				l = yellow.Render(l)
			}
		}
		out = append(out, l)
	}
	return out
}
