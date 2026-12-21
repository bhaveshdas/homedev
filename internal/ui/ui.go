// Package ui is the lazygit-style dashboard.
package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bhaveshdas/homedev/internal/core"
)

const (
	tabOverview = iota
	tabCommands
	tabGit
	tabDocker
	tabPorts
	tabLogs
	tabNotes
)

var tabNames = []string{"Overview", "Commands", "Git", "Docker", "Ports", "Logs", "Notes"}

type projectsMsg []core.Project
type tickMsg struct{}
type doneMsg struct{} // a foreground program returned
type gitMsg map[string]core.Git
type noteMsg struct {
	text string
	bad  bool
}

// bg is a background process with its state sampled once per refresh.
type bg struct {
	core.Proc
	Alive, Failed bool
	Text          string
}

func (b bg) State() string { return b.Text }

func sample() (all []bg) {
	for _, p := range core.AllProcs() {
		b := bg{Proc: p, Alive: p.Alive()}
		if !b.Alive {
			b.Failed, b.Text = p.Failed(), p.State()
		}
		all = append(all, b)
	}
	return
}

type systemMsg struct {
	all        []bg
	listeners  []core.Listener
	containers []core.Container
	dockerOK   bool
	procs      []core.Proc
	leftovers  []core.Leftover
}

type model struct {
	cfg      core.Config
	projects []core.Project
	git      map[string]core.Git
	sys      systemMsg

	w, h     int
	sel      string // path of the selected project
	tab, row int
	right    bool // focus is on the detail panel

	filter    string
	filtering bool
	palette   bool
	query     string
	pick      int
	help      bool
	scroll    int // help screen offset

	label, value string // one-line input, active when label is set
	submit       func(string) tea.Cmd
	showSpaces   bool
	spaces       core.Workspaces
	showLeft     bool
	ticking      bool // a refresh timer is pending
	cleanup      bool
	usage        []string // docker disk and memory report
	confirm      string
	onYes        tea.Cmd
	review       []string // what will run, shown while asking for trust
	log          logView
	reviewTop    int
	approve      func() tea.Cmd
	note         noteMsg
	scanning     bool
	loaded       bool // first system snapshot has arrived
}

// Run starts the dashboard. If cwd is inside a project it is preselected.
func Run(cfg core.Config, cwd string) error {
	m := &model{cfg: cfg, git: map[string]core.Git{}, sel: cwd, scanning: true}
	m.resetLog()
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}

func (m *model) scan() tea.Cmd {
	m.scanning = true
	cfg := m.cfg
	return func() tea.Msg { return projectsMsg(core.Discover(cfg)) }
}

func (m *model) refresh() tea.Cmd {
	projects, limit := m.projects, time.Duration(m.cfg.StaleHours)*time.Hour
	return func() tea.Msg {
		s := systemMsg{listeners: core.Listeners(), all: sample()}
		for _, x := range s.all {
			if x.Alive {
				s.procs = append(s.procs, x.Proc)
			}
		}
		s.containers, s.dockerOK = core.Containers()
		if projects != nil {
			s.leftovers = core.Leftovers(projects, s.listeners, s.containers, limit)
		}
		return s
	}
}

func gitFor(paths ...string) tea.Cmd {
	return func() tea.Msg {
		res := gitMsg{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		limit := make(chan struct{}, 8)
		for _, p := range paths {
			wg.Add(1)
			limit <- struct{}{}
			go func() {
				defer func() { <-limit; wg.Done() }()
				g := core.GitStatus(p)
				mu.Lock()
				res[p] = g
				mu.Unlock()
			}()
		}
		wg.Wait()
		return res
	}
}

func tick() tea.Cmd { return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return tickMsg{} }) }

func (m *model) Init() tea.Cmd { return tea.Batch(m.scan(), m.refresh()) }

// ---- selection helpers ----

func fuzzy(s, q string) bool {
	s, i := strings.ToLower(s), 0
	for _, r := range strings.ToLower(q) {
		j := strings.IndexRune(s[i:], r)
		if j < 0 {
			return false
		}
		i += j + len(string(r))
	}
	return true
}

func (m *model) running(p core.Project) bool {
	return slices.ContainsFunc(m.sys.procs, func(x core.Proc) bool { return core.Belongs(x.Dir, p.Path) }) ||
		len(m.listeners(p)) > 0 ||
		slices.ContainsFunc(m.containers(p), func(c core.Container) bool { return c.State == "running" })
}

func (m *model) listeners(p core.Project) (out []core.Listener) {
	for _, l := range m.sys.listeners {
		if i := core.Owner(m.projects, l.Dir); i >= 0 && m.projects[i].Path == p.Path {
			out = append(out, l)
		}
	}
	return
}

func (m *model) containers(p core.Project) (out []core.Container) {
	for _, c := range m.sys.containers {
		if i := slices.IndexFunc(m.projects, func(x core.Project) bool { return x.Path == p.Path }); i >= 0 && core.Has(m.projects, i, c) {
			out = append(out, c)
		}
	}
	return
}

// visible is the filtered project list, running projects first.
func (m *model) visible() (out []core.Project) {
	var idle []core.Project
	for _, p := range m.projects {
		if !fuzzy(p.Name+" "+strings.Join(p.Stack, " "), m.filter) {
			continue
		}
		if m.running(p) {
			out = append(out, p)
		} else {
			idle = append(idle, p)
		}
	}
	return append(out, idle...)
}

func (m *model) current() (core.Project, int, bool) {
	v := m.visible()
	if len(v) == 0 {
		return core.Project{}, 0, false
	}
	i := max(0, slices.IndexFunc(v, func(p core.Project) bool { return p.Path == m.sel }))
	return v[i], i, true
}

// portRows lists this project's listeners first, then everything else.
func (m *model) portRows(p core.Project) ([]core.Listener, int) {
	own := m.listeners(p)
	rows := slices.Clone(own)
	for _, l := range m.sys.listeners {
		if !slices.Contains(own, l) {
			rows = append(rows, l)
		}
	}
	return rows, len(own)
}

// paletteItems ranks name matches above matches in the command text.
func (m *model) paletteItems(p core.Project) (out []core.Command) {
	var byText []core.Command
	for _, c := range p.Commands {
		if fuzzy(c.Name, m.query) {
			out = append(out, c)
		} else if strings.Contains(strings.ToLower(c.Run), strings.ToLower(m.query)) {
			byText = append(byText, c)
		}
	}
	return append(out, byText...)
}

func (m *model) rowCount(p core.Project) int {
	switch m.tab {
	case tabCommands:
		return len(p.Commands)
	case tabDocker:
		return len(m.containers(p))
	case tabPorts:
		return len(m.sys.listeners)
	}
	return 0
}

// ---- actions ----

func note(format string, a ...any) tea.Cmd {
	return func() tea.Msg { return noteMsg{text: fmt.Sprintf(format, a...)} }
}
func fail(err error) tea.Msg { return noteMsg{text: err.Error(), bad: true} }

// foreground hands the terminal to a command and waits for enter afterwards.
func foreground(dir, line string) tea.Cmd {
	script := "trap : INT\nclear\nprintf '\\033[1;36m▶ %s\\033[0m\\n\\n' \"$1\"\n/bin/sh -c \"$1\"\n" +
		"s=$?\nprintf '\\n\\033[2m[exit %s] press enter to return\\033[0m ' \"$s\"\nread _"
	c := exec.Command("/bin/sh", "-c", script, "sh", line)
	c.Dir = dir
	return tea.ExecProcess(c, func(err error) tea.Msg { return doneMsg{} })
}

// quiet runs a command in the background and reports the outcome.
func quiet(label, dir string, argv ...string) tea.Cmd {
	return func() tea.Msg {
		c := exec.Command(argv[0], argv[1:]...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		out, err := c.CombinedOutput()
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		last := core.Sanitize(lines[len(lines)-1])
		if err != nil {
			return noteMsg{label + " failed: " + last, true}
		}
		return noteMsg{text: label + " done. " + last}
	}
}

func start(p core.Project, c core.Command) tea.Cmd {
	return func() tea.Msg {
		xs, err := core.StartCommand(p, c)
		if err != nil {
			return fail(err)
		}
		if len(xs) > 1 {
			return noteMsg{text: fmt.Sprintf("started %d services in %s, logs in tab 6 (, . switch)", len(xs), p.Name)}
		}
		return noteMsg{text: fmt.Sprintf("started %s · %s (pid %d), logs in tab 6", p.Name, c.Run, xs[0].PID)}
	}
}

func stop(p core.Project) tea.Cmd {
	return func() tea.Msg {
		n, err := core.Stop(p.Path)
		if err != nil {
			return fail(err)
		}
		if n == 0 {
			return noteMsg{text: "nothing was running (finished runs cleared). Other servers: tab 5; compose: D"}
		}
		return noteMsg{text: fmt.Sprintf("stopped %d process(es) in %s", n, p.Name)}
	}
}

// gated runs then, first asking the user to approve the command if needed.
func (m *model) gated(p core.Project, c core.Command, then func() tea.Cmd) tea.Cmd {
	if core.Trusted(p.Path, c) {
		return then()
	}
	r := core.NewReview(p, c)
	m.review = append([]string{"Approve " + c.Name + " in " + p.Name + "?", p.Path, "", "This will run:"}, r.Lines...)
	m.confirm = "Approve? Only if you trust where this code came from."
	m.reviewTop = 0
	m.approve = func() tea.Cmd {
		if err := r.Approve(); err != nil {
			return func() tea.Msg { return fail(err) }
		}
		return then()
	}
	return nil
}

// reload rereads a project, so an edited script or new file takes effect without
// a rescan.
func (m *model) reload(p core.Project) core.Project {
	i := slices.IndexFunc(m.projects, func(x core.Project) bool { return x.Path == p.Path })
	if i < 0 {
		return p
	}
	fresh := core.Load(p.Path)
	fresh.Name = p.Name
	m.projects[i] = fresh
	return fresh
}

func (m *model) run(p core.Project, name string) tea.Cmd {
	p = m.reload(p)
	c, ok := p.Command(name)
	if !ok {
		return note("no %q command in %s: add it under commands: in .homedev.yml", name, p.Name)
	}
	return m.gated(p, c, func() tea.Cmd { return m.launch(p, c) })
}

func (m *model) launch(p core.Project, c core.Command) tea.Cmd {
	if name := c.Name; name == "start" || strings.HasSuffix(name, ":start") || name == "dev" {
		if cf := core.Conflicts(m.projects, p, m.sys.listeners, m.sys.containers); len(cf) > 0 {
			m.ask(cf[0].String()+". Start "+p.Name+" anyway?", start(p, c))
			return nil
		}
		m.tab, m.row = tabLogs, 0
		m.resetLog()
		return start(p, c)
	}
	return foreground(p.Path, c.Run)
}

func (m *model) ask(prompt string, yes tea.Cmd) { m.confirm, m.onYes = prompt, yes }

func (m *model) edit(p core.Project) tea.Cmd {
	ed := m.cfg.Editor
	for _, e := range []string{os.Getenv("VISUAL"), os.Getenv("EDITOR"), "cursor", "code", "zed", "nvim", "vim"} {
		if ed == "" && e != "" {
			if _, err := exec.LookPath(strings.Fields(e)[0]); err == nil {
				ed = e
			}
		}
	}
	f := strings.Fields(ed)
	if len(f) == 0 {
		return note("no editor found: set editor: in %s", core.ConfigPath())
	}
	c := exec.Command(f[0], append(f[1:], p.Path)...)
	if slices.Contains([]string{"code", "cursor", "zed", "subl", "idea"}, filepath.Base(f[0])) {
		return quiet("open editor", p.Path, c.Args...)
	}
	c.Dir = p.Path
	return tea.ExecProcess(c, func(error) tea.Msg { return doneMsg{} })
}

// ---- update ----

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case projectsMsg:
		m.projects, m.scanning = msg, false
		if i := core.Owner(m.projects, m.sel); i >= 0 {
			m.sel = m.projects[i].Path
		} else if v := m.visible(); len(v) > 0 {
			m.sel = v[0].Path
		}
		var paths []string
		for _, p := range m.projects {
			paths = append(paths, p.Path)
		}
		return m, gitFor(paths...)
	case systemMsg:
		m.sys, m.loaded = msg, true
		if !m.ticking {
			m.ticking = true
			return m, tick()
		}
	case tickMsg, doneMsg:
		if _, ok := msg.(tickMsg); ok {
			m.ticking = false
		}
		if p, _, ok := m.current(); ok {
			p = m.reload(p)
			return m, tea.Batch(m.refresh(), gitFor(p.Path))
		}
		return m, m.refresh()
	case gitMsg:
		for k, v := range msg {
			m.git[k] = v
		}
	case noteMsg:
		m.note = msg
		if m.cleanup {
			return m, dockerUsage
		}
	case usageMsg:
		m.usage = msg
	case tea.KeyMsg:
		// Fast typing or key repeat can arrive as one message; replay each key.
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Paste && !m.palette && !m.filtering && m.label == "" {
			var cmds []tea.Cmd
			for _, r := range msg.Runes {
				cmds = append(cmds, m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}))
			}
			return m, tea.Sequence(cmds...)
		}
		// A paste must never trigger actions or answer a confirmation.
		if msg.Paste && !m.palette && !m.filtering && m.label == "" {
			return m, nil
		}
		return m, m.key(msg)
	}
	return m, nil
}

// typed edits a text input; it returns false for keys it does not handle.
func typed(s *string, k tea.KeyMsg) bool {
	switch k.Type {
	case tea.KeyRunes, tea.KeySpace:
		*s += string(k.Runes)
	case tea.KeyBackspace:
		if r := []rune(*s); len(r) > 0 {
			*s = string(r[:len(r)-1])
		}
	default:
		return false
	}
	return true
}

func (m *model) key(msg tea.KeyMsg) tea.Cmd {
	k := msg.String()
	if k == "ctrl+c" {
		return tea.Quit
	}
	if m.approve != nil {
		switch k {
		case "j", "down":
			m.reviewTop++
			return nil
		case "k", "up":
			m.reviewTop = max(0, m.reviewTop-1)
			return nil
		case "ctrl+d", "pgdown":
			m.reviewTop += 10
			return nil
		case "ctrl+u", "pgup":
			m.reviewTop = max(0, m.reviewTop-10)
			return nil
		}
		then := m.approve
		m.approve, m.review, m.confirm = nil, nil, ""
		if k == "y" {
			return then()
		}
		return note("not trusted, nothing was run")
	}
	if m.confirm != "" {
		m.confirm = ""
		if k == "y" {
			return m.onYes
		}
		return note("cancelled")
	}
	if m.label != "" {
		return m.promptKey(msg)
	}
	if m.help {
		switch k {
		case "j", "down":
			m.scroll = min(m.scroll+1, 40)
		case "k", "up":
			m.scroll = max(0, m.scroll-1)
		default:
			m.help = false
		}
		return nil
	}
	if m.cleanup {
		return m.cleanupKey(k)
	}
	p, i, ok := m.current()
	if m.showLeft {
		return m.leftoverKey(k)
	}
	if m.showSpaces {
		return m.workspaceKey(k, p)
	}
	if m.palette {
		items := m.paletteItems(p)
		switch {
		case k == "esc":
			m.palette = false
		case k == "enter":
			m.palette = false
			if m.pick < len(items) {
				return m.run(p, items[m.pick].Name)
			}
		case k == "up" || k == "ctrl+p":
			m.pick = max(0, m.pick-1)
		case k == "down" || k == "ctrl+n":
			m.pick = max(0, min(len(items)-1, m.pick+1))
		case typed(&m.query, msg):
			m.pick = 0
		}
		return nil
	}
	if m.filtering {
		switch {
		case k == "esc":
			m.filter, m.filtering = "", false
		case k == "enter":
			m.filtering = false
		case typed(&m.filter, msg):
			if v := m.visible(); len(v) > 0 {
				m.sel = v[0].Path
			}
		}
		return nil
	}

	if m.right && m.tab == tabLogs {
		if cmd, handled := m.logKey(p, k); handled {
			return cmd
		}
	}

	move := func(d int) tea.Cmd {
		if m.right {
			m.row = max(0, min(m.rowCount(p)-1, m.row+d))
			return nil
		}
		v := m.visible()
		if len(v) == 0 {
			return nil
		}
		m.sel, m.row = v[max(0, min(len(v)-1, i+d))].Path, 0
		m.resetLog()
		return gitFor(m.sel)
	}
	setTab := func(t int) {
		m.tab, m.row = (t+len(tabNames))%len(tabNames), 0
		m.resetLog()
	}

	switch k {
	case "q":
		return tea.Quit
	case "?":
		m.help, m.scroll = true, 0
	case "C":
		m.cleanup, m.usage = true, nil
		return dockerUsage
	case "j", "down":
		return move(1)
	case "k", "up":
		return move(-1)
	case "ctrl+d", "pgdown":
		return move(10)
	case "ctrl+u", "pgup":
		return move(-10)
	case "tab":
		m.right = !m.right
	case "l", "right":
		m.right = true
	case "h", "left":
		m.right = false
	case "esc":
		if m.right {
			m.right = false
		} else {
			m.filter = ""
		}
	case "1", "2", "3", "4", "5", "6", "7":
		setTab(int(k[0] - '1'))
	case "]":
		setTab(m.tab + 1)
	case "[":
		setTab(m.tab - 1)
	case "/":
		m.filtering, m.filter, m.right = true, "", false
	case "z":
		m.showLeft, m.pick = true, 0
	case "R":
		m.note = noteMsg{text: "rescanning…"}
		return m.scan()
	}
	if !ok {
		return nil
	}

	switch k {
	case "x", " ", ":":
		m.palette, m.query, m.pick = true, "", 0
	case "s":
		return m.run(p, "start")
	case "S":
		m.ask("Stop everything homedev started in "+p.Name+"?", stop(p))
	case "r":
		p = m.reload(p)
		if c, found := p.Command("start"); found {
			return m.gated(p, c, func() tea.Cmd {
				m.ask("Restart "+p.Name+"?", tea.Sequence(stop(p), start(p, c)))
				return nil
			})
		}
	case "t":
		return m.run(p, "test")
	case "b":
		return m.run(p, "build")
	case "i":
		return m.run(p, "install")
	case "n":
		return m.run(p, "lint")
	case "F":
		return m.run(p, "format")
	case "e":
		return m.edit(p)
	case "m":
		m.tab, m.row = tabNotes, 0
		return editNote(p)
	case "N":
		m.prompt("Note for "+p.Name+": ", func(v string) tea.Cmd {
			if err := core.AddNote(p.Path, v); err != nil {
				return func() tea.Msg { return fail(err) }
			}
			return note("note saved")
		})
	case "w":
		return session(p.Name, []string{p.Path})
	case "W":
		m.openWorkspaces()
	case "c":
		sh := os.Getenv("SHELL")
		if sh == "" {
			sh = "/bin/sh"
		}
		c := exec.Command(sh)
		c.Dir = p.Path
		return tea.ExecProcess(c, func(error) tea.Msg { return doneMsg{} })
	case "o":
		if ls := m.listeners(p); len(ls) > 0 {
			return quiet("open browser", p.Path, core.Opener(), fmt.Sprintf("http://localhost:%d", ls[0].Port))
		}
		return note("%s has no listening port", p.Name)
	case "g":
		ui := m.cfg.GitUI
		if ui == "" {
			ui, _ = exec.LookPath("lazygit")
		}
		if ui == "" || !m.git[p.Path].Repo {
			return note("needs a git repo and lazygit (or git_ui: in config)")
		}
		return m.gated(p, core.GitCommand, func() tea.Cmd {
			c := exec.Command(ui)
			c.Dir = p.Path
			return tea.ExecProcess(c, func(error) tea.Msg { return doneMsg{} })
		})
	case "f", "p", "P":
		g := m.git[p.Path]
		if !g.Repo {
			return note("%s is not a git repository", p.Name)
		}
		if !core.GitTrusted(p.Path) {
			return m.gated(p, core.GitCommand, func() tea.Cmd {
				return tea.Batch(note("approved, press %s again", k), gitFor(p.Path))
			})
		}
		switch k {
		case "f":
			m.note = noteMsg{text: "fetching…"}
			return quiet("fetch", p.Path, "git", "fetch", "--prune")
		case "p":
			m.note = noteMsg{text: "pulling…"}
			return quiet("pull", p.Path, "git", "pull", "--ff-only")
		}
		m.ask(fmt.Sprintf("Push %s (%s, %d ahead) to its remote?", p.Name, g.Branch, g.Ahead),
			quiet("push", p.Path, "git", "push"))
	case "u":
		if !slices.Contains(p.Stack, "docker") {
			return note("no compose file in %s", p.Name)
		}
		c := core.Command{Name: "compose up", Run: "docker compose up -d"}
		return m.gated(p, c, func() tea.Cmd { return foreground(p.Path, c.Run) })
	case "D":
		return m.gated(p, core.Command{Name: "compose down", Run: "docker compose down"}, func() tea.Cmd {
			m.ask("docker compose down in "+p.Name+"?", quiet("compose down", p.Path, "docker", "compose", "down"))
			return nil
		})
	case "L":
		if lf, _, found := m.currentLog(p); found {
			f := lf.Path
			return foreground(p.Path, "echo 'ctrl-c to stop following'; tail -n 500 -f '"+strings.ReplaceAll(f, "'", `'\''`)+"'")
		}
		return note("no logs yet")
	case "K":
		rows, _ := m.portRows(p)
		if m.tab != tabPorts || !m.right || m.row >= len(rows) {
			return note("select a port first (tab 5, then l)")
		}
		l := rows[m.row]
		m.ask(fmt.Sprintf("Kill %s (pid %d) on port %d?", l.Proc, l.PID, l.Port), func() tea.Msg {
			if err := core.StopLeftover(core.Leftover{Kind: "process", PID: l.PID, Ports: []int{l.Port}}); err != nil {
				return fail(err)
			}
			return noteMsg{text: fmt.Sprintf("sent SIGTERM to pid %d", l.PID)}
		})
	case "enter":
		if !m.right {
			m.right = true
			return nil
		}
		switch m.tab {
		case tabCommands:
			if m.row < len(p.Commands) {
				return m.run(p, p.Commands[m.row].Name)
			}
		case tabDocker:
			if cs := m.containers(p); m.row < len(cs) {
				c := cs[m.row]
				verb := "start"
				if c.State == "running" {
					verb = "stop"
				}
				m.ask(fmt.Sprintf("docker %s %s?", verb, c.Name), quiet("docker "+verb, p.Path, "docker", verb, c.ID))
			}
		}
	case "v", "a":
		if cs := m.containers(p); m.tab == tabDocker && m.row < len(cs) {
			if k == "v" {
				return foreground(p.Path, "docker logs -f --tail 200 "+cs[m.row].ID)
			}
			return foreground(p.Path, "docker exec -it "+cs[m.row].ID+" sh")
		}
	}
	return nil
}
