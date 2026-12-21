package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func output(dir string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Dir = dir
	b, err := c.Output()
	return string(b), err
}

// Within reports whether path is dir or below it.
func Within(path, dir string) bool { return path == dir || strings.HasPrefix(path, dir+"/") }

// Owner returns the index of the deepest project containing path, or -1.
func Owner(ps []Project, path string) int {
	best := -1
	for i, p := range ps {
		if Within(path, p.Path) && (best < 0 || len(p.Path) > len(ps[best].Path)) {
			best = i
		}
	}
	return best
}

// ---- ports and processes ----

type Listener struct {
	Port, PID int
	Proc, Dir string
}

// Listeners returns every listening TCP socket with its process's directory.
func Listeners() []Listener {
	// -F output: p<pid>, c<command>, n<addr>
	out, _ := output("", "lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-Fpcn")
	var ls []Listener
	var pid int
	var proc string
	seen := map[[2]int]bool{}
	pids := []string{}
	for _, l := range strings.Split(out, "\n") {
		if l == "" {
			continue
		}
		switch l[0] {
		case 'p':
			pid, _ = strconv.Atoi(l[1:])
			pids = append(pids, l[1:])
		case 'c':
			proc = clean(l[1:])
		case 'n':
			port, err := strconv.Atoi(l[strings.LastIndex(l, ":")+1:])
			if err == nil && !seen[[2]int{pid, port}] {
				seen[[2]int{pid, port}] = true
				ls = append(ls, Listener{Port: port, PID: pid, Proc: proc})
			}
		}
	}
	if len(pids) > 0 {
		cwd := map[int]string{}
		out, _ = output("", "lsof", "-a", "-d", "cwd", "-p", strings.Join(pids, ","), "-Fpn")
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, "p") {
				pid, _ = strconv.Atoi(l[1:])
			} else if strings.HasPrefix(l, "n") {
				cwd[pid] = l[1:]
			}
		}
		for i := range ls {
			ls[i].Dir = cwd[ls[i].PID]
		}
	}
	sort.Slice(ls, func(i, j int) bool { return ls[i].Port < ls[j].Port })
	return ls
}

func Kill(pid int) error {
	if pid <= 1 || pid == os.Getpid() {
		return fmt.Errorf("refusing to kill pid %d", pid)
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}

// ---- docker ----

type Container struct {
	ID, Name, Image, State, Status, Ports, Dir, Supabase string
}

// Containers lists all containers; ok is false when docker is unavailable.
func Containers() (cs []Container, ok bool) {
	out, err := output("", "docker", "ps", "-a", "--format",
		`{{.ID}}{{"\t"}}{{.Names}}{{"\t"}}{{.Image}}{{"\t"}}{{.State}}{{"\t"}}{{.Status}}{{"\t"}}{{.Ports}}{{"\t"}}{{.Label "com.docker.compose.project.working_dir"}}{{"\t"}}{{.Label "com.supabase.cli.project"}}`)
	if err != nil {
		return nil, false
	}
	for _, l := range strings.Split(strings.Trim(out, "\n"), "\n") {
		if f := strings.Split(l, "\t"); len(f) == 8 {
			cs = append(cs, Container{f[0], f[1], f[2], f[3], f[4], f[5], f[6], f[7]})
		}
	}
	return cs, true
}

// ---- git ----

type Git struct {
	Repo             bool
	Branch           string
	Ahead, Behind    int
	Upstream         bool
	Changes, Commits []string
	Hidden           bool // git was not run: the repository is not approved
}

// git runs with fsmonitor off so merely scanning a repo can't execute its hooks.
func git(dir string, args ...string) string {
	out, _ := output(dir, "git", append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "log.showSignature=false"}, args...)...)
	return strings.TrimRight(out, "\n")
}

func GitStatus(dir string) Git {
	g := Git{}
	if !exists(dir, ".git") {
		return g
	}
	g.Repo = true
	if !GitTrusted(dir) {
		// Read the branch straight from HEAD; running git would obey the
		// repository's config, which can run programs.
		head := strings.TrimSpace(read(gitDir(dir), "HEAD"))
		g.Hidden, g.Branch = true, clean(strings.TrimPrefix(head, "ref: refs/heads/"))
		if !strings.HasPrefix(head, "ref: ") && len(g.Branch) > 8 {
			g.Branch = g.Branch[:8]
		}
		return g
	}
	for _, l := range strings.Split(git(dir, "status", "--porcelain=v1", "--branch", "--ignore-submodules=all"), "\n") {
		if strings.HasPrefix(l, "## ") {
			head, track, _ := strings.Cut(l[3:], " [")
			g.Branch, _, g.Upstream = strings.Cut(head, "...")
			g.Branch = strings.TrimPrefix(g.Branch, "No commits yet on ")
			for _, t := range strings.Split(strings.TrimSuffix(track, "]"), ", ") {
				fmt.Sscanf(t, "ahead %d", &g.Ahead)
				fmt.Sscanf(t, "behind %d", &g.Behind)
			}
		} else if l != "" {
			g.Changes = append(g.Changes, clean(l))
		}
	}
	if log := git(dir, "log", "-8", "--format=%h %s (%cr)"); log != "" {
		for _, l := range strings.Split(log, "\n") {
			g.Commits = append(g.Commits, clean(l))
		}
	}
	return g
}

// ---- managed background processes ----

// Proc is a command homedev started in the background. It outlives the UI.
type Proc struct {
	Dir, Command, Run, Log string
	PID                    int
	Started                string // ps start time, guards against PID reuse
}

func procFile() string { return filepath.Join(StateDir(), "procs.json") }

func startTime(pid int) string {
	out, _ := output("", "ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	return strings.TrimSpace(out)
}

// groupAlive ignores zombies: they have exited but not been reaped, which lasts
// in containers whose init does not collect orphans.
func groupAlive(pgid int) bool {
	if syscall.Kill(-pgid, 0) != nil {
		return false
	}
	out, err := output("", "ps", "-A", "-o", "pgid=,stat=")
	if err != nil {
		return true // cannot tell, so trust the signal check
	}
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[0] == strconv.Itoa(pgid) && !strings.HasPrefix(f[1], "Z") {
			return true
		}
	}
	return false
}

// Alive reports whether any member of the process group is still running.
func (p Proc) Alive() bool {
	if p.PID <= 1 || !groupAlive(p.PID) {
		return false
	}
	// If the leader is still there it must be the process we started.
	s := startTime(p.PID)
	return s == "" || s == p.Started
}

func loadProcs() (ps []Proc) {
	b, _ := os.ReadFile(procFile())
	json.Unmarshal(b, &ps)
	return
}

func saveProcs(ps []Proc) error {
	if err := os.MkdirAll(StateDir(), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(ps, "", "  ")
	tmp := procFile() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, procFile())
}

// lock serialises state changes between the dashboard and CLI invocations.
func lock() func() {
	os.MkdirAll(StateDir(), 0o700)
	f, err := os.OpenFile(filepath.Join(StateDir(), "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}
	}
	syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	return func() { f.Close() }
}

// Procs returns the background processes that are still alive.
func Procs() []Proc {
	return slices.DeleteFunc(loadProcs(), func(p Proc) bool { return !p.Alive() })
}

func LogPath(dir, command string) string {
	return filepath.Join(StateDir(), "logs", fileName(dir+"__"+command, dir, command)+".log")
}

// fileName is readable, and the hash keeps lookalikes such as a/b_c and a/b/c apart.
func fileName(readable string, identity ...string) string {
	n := strings.NewReplacer("/", "_", " ", "_", ":", "-").Replace(strings.TrimPrefix(readable, "/"))
	if len(n) > 150 {
		n = n[len(n)-150:]
	}
	return n + "-" + digest(identity...)[:8]
}

// ErrRunning means the command is already running for this project.
var ErrRunning = errors.New("already running")

// Start runs a command detached in its own process group, logging to a file.
func Start(dir string, c Command) (Proc, error) {
	if !Trusted(dir, c) {
		return Proc{}, ErrUntrusted
	}
	defer lock()()
	var ps []Proc
	for _, p := range loadProcs() {
		if p.Dir == dir && p.Command == c.Name {
			if p.Alive() {
				return p, fmt.Errorf("%s is %w (pid %d)", c.Name, ErrRunning, p.PID)
			}
			continue // replaces the finished run
		}
		ps = append(ps, p)
	}
	path := LogPath(dir, c.Name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Proc{}, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return Proc{}, err
	}
	defer f.Close()
	fmt.Fprintf(f, "$ %s\n", c.Run)
	os.Remove(exitPath(path))
	cmd := exec.Command("/bin/sh", "-c", `/bin/sh -c "$1"; s=$?; echo "$s" > "$2"; exit "$s"`, "homedev", c.Run, exitPath(path))
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, f, f
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return Proc{}, err
	}
	p := Proc{Dir: dir, Command: c.Name, Run: c.Run, Log: path, PID: cmd.Process.Pid, Started: startTime(cmd.Process.Pid)}
	go cmd.Wait() // reap if we are still around when it exits
	return p, saveProcs(append(ps, p))
}

// Stop terminates every background process of a project and returns the count.
func Stop(dir string) (int, error) {
	defer lock()()
	var keep []Proc
	n := 0
	for _, p := range loadProcs() {
		if !Belongs(p.Dir, dir) {
			keep = append(keep, p)
			continue
		}
		os.Remove(exitPath(p.Log))
		if !p.Alive() {
			continue
		}
		n++
		syscall.Kill(-p.PID, syscall.SIGTERM)
		for i := 0; i < 30 && groupAlive(p.PID); i++ {
			time.Sleep(100 * time.Millisecond)
		}
		if groupAlive(p.PID) {
			syscall.Kill(-p.PID, syscall.SIGKILL)
		}
	}
	return n, saveProcs(keep)
}

// Tail returns the last n lines of a file, with escape sequences removed.
func Tail(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	const max = 1 << 20
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	off := st.Size() - max
	if off < 0 {
		off = 0
	}
	b := make([]byte, st.Size()-off)
	m, _ := f.ReadAt(b, off)
	lines := strings.Split(strings.TrimRight(string(b[:m]), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// Sanitize makes a log line safe to draw inside the dashboard.
func Sanitize(s string) string { return clean(strings.ReplaceAll(s, "\t", "    ")) }
