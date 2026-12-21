package core

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Belongs reports whether something running in dir is part of the project: it
// is in the project folder and not inside a repository nested within it.
func Belongs(dir, project string) bool {
	if !Within(dir, project) {
		return false
	}
	for d := dir; d != project; d = filepath.Dir(d) {
		if exists(d, ".git") {
			return false
		}
	}
	return true
}

// partsOf is the commands that are run separately to run c.
func partsOf(p Project, c Command) (parts []Command) {
	for _, name := range c.Parts {
		if sub, ok := p.Command(name); ok {
			parts = append(parts, sub)
		}
	}
	if len(parts) == 0 {
		return []Command{c}
	}
	return parts
}

// StartCommand runs c in the background. A multi-service command becomes one
// process per service, so each has its own log, state and exit code.
func StartCommand(p Project, c Command) (started []Proc, err error) {
	for _, part := range partsOf(p, c) {
		x, e := Start(p.Path, part)
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		started = append(started, x)
	}
	return
}

// together runs commands side by side in the foreground and exits non-zero if
// any of them failed. A bare `wait` would always report success.
func together(parts []string) string {
	var run, wait strings.Builder
	for i, p := range parts {
		fmt.Fprintf(&run, "%s & p%d=$!; ", p, i)
		fmt.Fprintf(&wait, "wait $p%d || s=$?; ", i)
	}
	return run.String() + "s=0; " + wait.String() + "exit $s"
}
