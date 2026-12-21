package core

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	// --port 3000, --port=3000, -p 3000, PORT=3000, 127.0.0.1:3000, runserver 3000
	portInCommand = regexp.MustCompile(`(?:--port[= ]|(?:^|\s)-p[= ]|\bPORT=|(?:localhost|127\.0\.0\.1|0\.0\.0\.0):|\brunserver |\bhttp\.server )(\d{2,5})\b`)
	envPort       = regexp.MustCompile(`(?m)^\s*(?:export\s+)?PORT\s*=\s*["']?(\d{2,5})\b`)
	composePort   = regexp.MustCompile(`(?m)^\s*-\s*["']?(?:[\d.]+:)?(\d{2,5}):\d{2,5}(?:/tcp)?["']?\s*(?:#.*)?$`)
	published     = regexp.MustCompile(`:(\d+)->`)
)

// hasWords matches a command as whole words: "ng serve" is not in "Warning server".
func hasWords(script, words string) bool {
	return regexp.MustCompile(`(^|[\s;&|/])` + regexp.QuoteMeta(words) + `($|[\s;&|])`).MatchString(script)
}

// ExpectedPorts guesses which ports starting a project will take. It only reads
// files. Ports set in .lazydev.yml (ports: [3000]) replace the guess.
func ExpectedPorts(p Project) []int {
	var override struct {
		Ports []int `yaml:"ports"`
	}
	yaml.Unmarshal([]byte(read(p.Path, ".lazydev.yml")), &override)
	if override.Ports != nil {
		return override.Ports
	}
	var out []int
	add := func(re *regexp.Regexp, s string) {
		for _, m := range re.FindAllStringSubmatch(s, -1) {
			if n, _ := strconv.Atoi(m[1]); n > 0 && n < 65536 && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	start, ok := p.Command("start")
	if !ok {
		return nil
	}
	dirs := []string{p.Path}
	for _, s := range nestedServices(p.Path) {
		dirs = append(dirs, p.Path+"/"+s)
	}
	for _, d := range dirs {
		var pkg struct{ Scripts map[string]string }
		json.Unmarshal([]byte(read(d, "package.json")), &pkg)
		script := pkg.Scripts["dev"]
		if script == "" {
			script = pkg.Scripts["start"]
		}
		before := len(out)
		add(portInCommand, script)
		add(envPort, read(d, ".env"))
		add(envPort, read(d, ".env.local"))
		if len(out) == before { // framework defaults
			for _, f := range []struct {
				word string
				port int
			}{{"next dev", 3000}, {"next start", 3000}, {"vite", 5173}, {"ng serve", 4200}, {"astro dev", 4321}} {
				if hasWords(script, f.word) && !slices.Contains(out, f.port) {
					out = append(out, f.port)
				}
			}
		}
	}
	add(portInCommand, start.Run)
	if strings.HasSuffix(start.Run, "manage.py runserver") && len(out) == 0 {
		out = []int{8000}
	}
	if strings.HasPrefix(start.Run, "docker compose") {
		for _, f := range composeNames {
			add(composePort, read(p.Path, f))
		}
	}
	sort.Ints(out)
	return out
}

// Conflict is a port a project wants that something else already holds.
type Conflict struct {
	Port int    `json:"port"`
	By   string `json:"held_by"`
}

func (c Conflict) String() string { return fmt.Sprintf("port %d is held by %s", c.Port, c.By) }

// Conflicts compares a project's expected ports with what is listening.
func Conflicts(all []Project, p Project, ls []Listener, cs []Container) (out []Conflict) {
	want := ExpectedPorts(p)
	self := slices.IndexFunc(all, func(x Project) bool { return x.Path == p.Path })
	for _, port := range want {
		by, mine := "", false
		for _, c := range cs {
			for _, m := range published.FindAllStringSubmatch(c.Ports, -1) {
				if m[1] == strconv.Itoa(port) {
					by = "container " + c.Name
					mine = mine || (self >= 0 && Has(all, self, c)) || Within(c.Dir, p.Path)
				}
			}
		}
		for _, l := range ls {
			if l.Port != port {
				continue
			}
			if l.Dir != "" && Within(l.Dir, p.Path) {
				mine = true
			} else if by == "" {
				by = fmt.Sprintf("%s (pid %d)", l.Proc, l.PID)
				if i := Owner(all, l.Dir); i >= 0 {
					by = all[i].Name + ": " + by
				}
			}
		}
		if by != "" && !mine {
			out = append(out, Conflict{port, by})
		}
	}
	return
}

// Warnings for starting a project right now.
func StartWarnings(p Project) (out []string) {
	if len(ExpectedPorts(p)) == 0 {
		return nil
	}
	cs, _ := Containers()
	for _, c := range Conflicts([]Project{p}, p, Listeners(), cs) {
		out = append(out, c.String())
	}
	return
}
