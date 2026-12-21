package core

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

func exitPath(log string) string { return log + ".exit" }

// ExitCode is how a finished background command ended. ok is false when that
// was never recorded, for example after a reboot or a forced kill.
func (p Proc) ExitCode() (code int, ok bool) {
	b, err := os.ReadFile(exitPath(p.Log))
	if err != nil {
		return 0, false
	}
	code, err = strconv.Atoi(strings.TrimSpace(string(b)))
	return code, err == nil
}

// State describes a process that is no longer running.
func (p Proc) State() string {
	code, ok := p.ExitCode()
	switch {
	case !ok:
		return "ended unexpectedly"
	case code == 0:
		return "finished"
	}
	return "failed, exit " + strconv.Itoa(code)
}

func (p Proc) Failed() bool {
	code, ok := p.ExitCode()
	return !ok || code != 0
}

// AllProcs includes processes that have ended but were not cleared yet.
func AllProcs() []Proc { return loadProcs() }

type LogFile struct {
	Command, Path string
	Changed       time.Time
}

// Logs lists a project's background logs, most recently written first.
func Logs(p Project) (out []LogFile) {
	for _, c := range p.Commands {
		path := LogPath(p.Path, c.Name)
		if st, err := os.Stat(path); err == nil {
			out = append(out, LogFile{c.Name, path, st.ModTime()})
		}
	}
	// Runs started from a subfolder.
	for _, x := range AllProcs() {
		if x.Dir != p.Path && Belongs(x.Dir, p.Path) {
			if st, err := os.Stat(x.Log); err == nil {
				rel, _ := filepath.Rel(p.Path, x.Dir)
				out = append(out, LogFile{rel + "/" + x.Command, x.Log, st.ModTime()})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b LogFile) int { return b.Changed.Compare(a.Changed) })
	return
}
