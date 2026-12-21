package core

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Leftover is something still running that nobody seems to be working on.
type Leftover struct {
	Kind    string        `json:"kind"` // "process" or "containers"
	Project string        `json:"project"`
	Path    string        `json:"path"`
	PID     int           `json:"pid,omitempty"`
	Proc    string        `json:"process,omitempty"`
	Ports   []int         `json:"ports,omitempty"`
	IDs     []string      `json:"container_ids,omitempty"`
	Up      time.Duration `json:"-"`
	Idle    time.Duration `json:"-"`
	UpHours int           `json:"up_hours"`
	Reason  string        `json:"reason"`
}

var (
	activityMu    sync.Mutex
	activityCache = map[string][2]time.Time{} // dir -> checked at, last change
)

// LastChange is the newest edit or git operation in a project, cached a minute.
func LastChange(dir string) time.Time {
	activityMu.Lock()
	defer activityMu.Unlock()
	if c, ok := activityCache[dir]; ok && time.Since(c[0]) < time.Minute {
		return c[1]
	}
	var newest time.Time
	see := func(path string) {
		if st, err := os.Stat(path); err == nil && st.ModTime().After(newest) {
			newest = st.ModTime()
		}
	}
	see(filepath.Join(dir, ".git", "HEAD"))
	see(filepath.Join(dir, ".git", "logs", "HEAD"))
	n := 0
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != dir && (strings.HasPrefix(name, ".") || skipDirs[name]) {
				return filepath.SkipDir
			}
			return nil
		}
		if n++; n > 20000 {
			return filepath.SkipAll
		}
		// Files a running server writes by itself don't count as work.
		if !strings.HasPrefix(name, ".") && !slices.Contains([]string{".log", ".db", ".sqlite", ".pid"}, filepath.Ext(name)) {
			see(path)
		}
		return nil
	})
	activityCache[dir] = [2]time.Time{time.Now(), newest}
	return newest
}

// elapsed parses ps etime: [[dd-]hh:]mm:ss
func elapsed(s string) (d time.Duration) {
	days, rest, ok := strings.Cut(strings.TrimSpace(s), "-")
	if !ok {
		days, rest = "0", days
	}
	for _, p := range strings.Split(rest, ":") {
		n, _ := strconv.Atoi(p)
		d = d*60 + time.Duration(n)*time.Second
	}
	n, _ := strconv.Atoi(days)
	return d + time.Duration(n)*24*time.Hour
}

func Age(d time.Duration) string {
	if d >= 48*time.Hour {
		return strconv.Itoa(int(d.Hours()/24)) + "d"
	}
	return strconv.Itoa(int(d.Hours())) + "h"
}

// Leftovers finds servers and containers that have been up, and whose project
// has been unchanged, for at least limit; and servers whose folder is gone.
func Leftovers(all []Project, ls []Listener, cs []Container, limit time.Duration) (out []Leftover) {
	home, _ := os.UserHomeDir()
	seen := map[int]int{} // pid -> index in out
	for _, l := range ls {
		if i, ok := seen[l.PID]; ok {
			out[i].Ports = append(out[i].Ports, l.Port)
			continue
		}
		if !Within(l.Dir, home) || l.Dir == home {
			continue
		}
		x := Leftover{Kind: "process", PID: l.PID, Proc: l.Proc, Ports: []int{l.Port}, Path: l.Dir}
		gone := !exists(l.Dir)
		i := Owner(all, l.Dir)
		if i < 0 && !gone {
			continue
		}
		if i >= 0 {
			x.Project, x.Path = all[i].Name, all[i].Path
		}
		s, _ := output("", "ps", "-o", "etime=", "-p", strconv.Itoa(l.PID))
		x.Up = elapsed(s)
		if gone {
			x.Reason = "its folder no longer exists: " + l.Dir
		} else {
			x.Idle = time.Since(LastChange(x.Path))
			if x.Up < limit || x.Idle < limit {
				continue
			}
			x.Reason = "up " + Age(x.Up) + ", no changes for " + Age(x.Idle)
		}
		x.UpHours = int(x.Up.Hours())
		seen[l.PID] = len(out)
		out = append(out, x)
	}
	for i, p := range all {
		x := Leftover{Kind: "containers", Project: p.Name, Path: p.Path}
		for _, c := range cs {
			if c.State == "running" && Has(all, i, c) {
				x.IDs = append(x.IDs, c.ID)
			}
		}
		if len(x.IDs) == 0 {
			continue
		}
		times, _ := output("", "docker", append([]string{"inspect", "-f", "{{.State.StartedAt}}"}, x.IDs...)...)
		for _, t := range strings.Fields(times) {
			if at, err := time.Parse(time.RFC3339Nano, t); err == nil && time.Since(at) > x.Up {
				x.Up = time.Since(at)
			}
		}
		x.Idle = time.Since(LastChange(p.Path))
		if x.Up >= limit && x.Idle >= limit {
			x.UpHours = int(x.Up.Hours())
			x.Reason = "up " + Age(x.Up) + ", no changes for " + Age(x.Idle)
			out = append(out, x)
		}
	}
	return
}

// StopLeftover ends one finding. A process is only signalled if it still holds
// the port it was found on, so a reused pid is never killed.
func StopLeftover(x Leftover) error {
	if x.Kind == "containers" {
		_, err := output("", "docker", append([]string{"stop"}, x.IDs...)...)
		return err
	}
	for _, l := range Listeners() {
		if l.PID == x.PID && slices.Contains(x.Ports, l.Port) {
			return Kill(x.PID)
		}
	}
	return nil // already gone
}
