package core

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Notes live outside the repositories so they are never committed by accident.
func NotePath(dir string) string {
	return expand("~/.local/share/homedev/notes/" + fileName(dir, dir) + ".md")
}

func ReadNote(dir string) string {
	b, _ := os.ReadFile(NotePath(dir))
	return strings.TrimRight(string(b), "\n")
}

// AddNote appends a dated line.
func AddNote(dir, text string) error {
	path := NotePath(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "- %s  %s\n", time.Now().Format("2006-01-02 15:04"), text)
	return err
}

// Workspaces maps a name to project folders, in start order.
type Workspaces map[string][]string

func workspaceFile() string { return expand("~/.config/homedev/workspaces.yml") }

func LoadWorkspaces() (Workspaces, error) {
	w := Workspaces{}
	b, err := os.ReadFile(workspaceFile())
	if errors.Is(err, os.ErrNotExist) {
		return w, nil
	}
	if err != nil {
		return w, err
	}
	err = yaml.Unmarshal(b, &w)
	for _, dirs := range w {
		for i := range dirs {
			dirs[i] = expand(dirs[i])
		}
	}
	return w, err
}

// Toggle adds dir to a workspace, or removes it if already there.
func Toggle(name, dir string) (added bool, err error) {
	w, err := LoadWorkspaces()
	if err != nil {
		return false, err // never overwrite a file we could not parse
	}
	if i := slices.Index(w[name], dir); i >= 0 {
		w[name] = slices.Delete(w[name], i, i+1)
		if len(w[name]) == 0 {
			delete(w, name)
		}
	} else {
		w[name], added = append(w[name], dir), true
	}
	b, err := yaml.Marshal(w)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(workspaceFile()), 0o700); err != nil {
		return false, err
	}
	return added, os.WriteFile(workspaceFile(), b, 0o600)
}

// startGrace is how long a new process is watched for an immediate crash.
const startGrace = 1500 * time.Millisecond

// StartAll starts each project in the background. It reports one line per
// service, failures first, and returns an error if anything is not running.
// Something already running is not a failure.
func StartAll(dirs []string) (report []string, err error) {
	var failed, fine []string
	type launch struct {
		name string
		proc Proc
	}
	var launched []launch
	broken := map[string]bool{} // projects with at least one failure
	fail := func(dir, line string) {
		failed, broken[dir] = append(failed, line), true
	}
	for _, d := range dirs {
		p := Load(d)
		c, ok := p.Command("start")
		if !ok {
			fail(d, p.Name+": no start command")
			continue
		}
		for _, w := range StartWarnings(p) {
			fine = append(fine, p.Name+": warning, "+w)
		}
		for _, part := range partsOf(p, c) {
			name := p.Name
			if part.Name != c.Name {
				name += " " + part.Name
			}
			switch x, e := Start(d, part); {
			case errors.Is(e, ErrRunning):
				fine = append(fine, name+": already running")
			case errors.Is(e, ErrUntrusted):
				fail(d, name+": not approved, run `dev up` there once")
			case e != nil:
				fail(d, name+": "+e.Error())
			default:
				launched = append(launched, launch{name, x})
			}
		}
	}
	if len(launched) > 0 {
		time.Sleep(startGrace)
	}
	for _, l := range launched {
		if !l.proc.Alive() && l.proc.Failed() {
			fail(l.proc.Dir, l.name+": "+l.proc.State())
		} else {
			fine = append(fine, l.name+": started")
		}
	}
	if len(broken) > 0 {
		err = fmt.Errorf("%d of %d projects did not start", len(broken), len(dirs))
	}
	return append(failed, fine...), err
}

func StopAll(dirs []string) (n int, err error) {
	for _, d := range dirs {
		k, e := Stop(d)
		n, err = n+k, errors.Join(err, e)
	}
	return
}

// SessionName turns a project or workspace name into a valid tmux target.
func SessionName(name string) string {
	return "dev-" + strings.NewReplacer(".", "_", ":", "_", "/", "_", " ", "_").Replace(name)
}

// Session makes sure a tmux session exists, with one window per folder, and
// returns the command that enters it.
func Session(name string, dirs []string) (*exec.Cmd, error) {
	if len(dirs) == 0 {
		return nil, errors.New("nothing to open")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		return nil, errors.New("sessions need tmux (brew install tmux)")
	}
	s := SessionName(name)
	if exec.Command("tmux", "has-session", "-t", "="+s).Run() != nil {
		for i, d := range dirs {
			args := []string{"new-window", "-d", "-t", s + ":"}
			if i == 0 {
				args = []string{"new-session", "-d", "-s", s}
			}
			args = append(args, "-n", filepath.Base(d), "-c", d)
			if out, err := exec.Command("tmux", args...).CombinedOutput(); err != nil {
				return nil, fmt.Errorf("tmux: %s", strings.TrimSpace(string(out)))
			}
		}
	}
	verb := "attach-session"
	if os.Getenv("TMUX") != "" {
		verb = "switch-client"
	}
	return exec.Command("tmux", verb, "-t", "="+s), nil
}
