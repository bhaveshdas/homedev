package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Command is a runnable project action. Verbs (start, test, ...) are the same
// across every project; other names are the project's own scripts.
type Command struct {
	Name   string
	Run    string   // shell line, executed in the project root
	Source string   // where it came from
	Parts  []string // for a multi-service start, the commands to run separately
}

var Verbs = []string{"install", "start", "test", "build", "lint", "format"}

var aliases = map[string][]string{
	"install": {"install", "setup", "bootstrap"},
	"start":   {"dev", "start", "serve", "run", "up", "develop"},
	"test":    {"test", "tests", "check"},
	"build":   {"build", "compile"},
	"lint":    {"lint"},
	"format":  {"format", "fmt"},
}

// Names we are willing to splice into a shell line.
var safeName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_:./-]*$`)

var target = regexp.MustCompile(`(?m)^([A-Za-z0-9_][A-Za-z0-9_.-]*)[^:=\n]*:(?:[^=]|$)`)

type source struct {
	label   string
	scripts map[string]string // script name -> shell line
	verbs   map[string]string // language defaults
}

func read(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return string(b)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func nodeManager(dir string) string {
	switch {
	case exists(dir, "bun.lockb"), exists(dir, "bun.lock"):
		return "bun"
	case exists(dir, "pnpm-lock.yaml"):
		return "pnpm"
	case exists(dir, "yarn.lock"):
		return "yarn"
	}
	return "npm"
}

// detect returns the command sources in one directory, highest priority first.
func detect(dir string) (srcs []source, stack []string) {
	add := func(name string) {
		if !slices.Contains(stack, name) {
			stack = append(stack, name)
		}
	}
	for _, f := range []string{"justfile", "Justfile"} {
		if body := read(dir, f); body != "" {
			srcs = append(srcs, targets("just", body))
			break
		}
	}
	if body := read(dir, "Makefile"); body != "" {
		add("make")
		srcs = append(srcs, targets("make", body))
	}
	if body := read(dir, "package.json"); body != "" {
		add("node")
		pm := nodeManager(dir)
		var pkg struct {
			Scripts map[string]string
			Deps    map[string]string `json:"dependencies"`
			Dev     map[string]string `json:"devDependencies"`
		}
		json.Unmarshal([]byte(body), &pkg)
		for _, fw := range [][2]string{{"next", "next"}, {"react", "react"}, {"vue", "vue"}, {"svelte", "svelte"},
			{"@angular/core", "angular"}, {"express", "express"}, {"fastify", "fastify"}, {"typescript", "ts"}} {
			if pkg.Deps[fw[0]] != "" || pkg.Dev[fw[0]] != "" {
				add(fw[1])
			}
		}
		s := source{label: pm, scripts: map[string]string{}, verbs: map[string]string{"install": pm + " install"}}
		for n := range pkg.Scripts {
			if safeName.MatchString(n) {
				s.scripts[n] = pm + " run " + n
			}
		}
		srcs = append(srcs, s)
	}
	if exists(dir, "go.mod") {
		add("go")
		v := map[string]string{"install": "go mod download", "test": "go test ./...", "build": "go build ./...",
			"lint": "go vet ./...", "format": "gofmt -l -w ."}
		if exists(dir, "main.go") {
			v["start"] = "go run ."
		}
		srcs = append(srcs, source{label: "go", verbs: v})
	}
	if exists(dir, "Cargo.toml") {
		add("rust")
		srcs = append(srcs, source{label: "cargo", verbs: map[string]string{"install": "cargo fetch", "start": "cargo run",
			"test": "cargo test", "build": "cargo build", "lint": "cargo clippy", "format": "cargo fmt"}})
	}
	if py, req := read(dir, "pyproject.toml"), exists(dir, "requirements.txt"); py != "" || req {
		add("python")
		v, run := map[string]string{}, ""
		switch {
		case exists(dir, "uv.lock"):
			v["install"], run = "uv sync", "uv run "
		case exists(dir, "poetry.lock"):
			v["install"], run = "poetry install", "poetry run "
		default:
			if exists(dir, ".venv") {
				run = ".venv/bin/"
			}
			arg := "-e ."
			if req {
				arg = "-r requirements.txt"
			}
			v["install"] = "python3 -m venv .venv && .venv/bin/pip install " + arg
		}
		if strings.Contains(py, "pytest") || exists(dir, "tests") || exists(dir, "pytest.ini") {
			v["test"] = run + "pytest"
		}
		if strings.Contains(py, "ruff") {
			v["lint"], v["format"] = run+"ruff check .", run+"ruff format ."
		}
		if exists(dir, "manage.py") {
			add("django")
			v["start"] = run + "python manage.py runserver"
		}
		srcs = append(srcs, source{label: "python", verbs: v})
	}
	if exists(dir, "Gemfile") {
		add("ruby")
		v := map[string]string{"install": "bundle install", "test": "bundle exec rake test"}
		if exists(dir, "bin/rails") {
			add("rails")
			v["start"], v["test"] = "bin/rails server", "bin/rails test"
		}
		srcs = append(srcs, source{label: "bundler", verbs: v})
	}
	if exists(dir, "pom.xml") {
		add("java")
		srcs = append(srcs, source{label: "maven", verbs: map[string]string{"test": "mvn test", "build": "mvn package"}})
	}
	if exists(dir, "build.gradle") || exists(dir, "build.gradle.kts") {
		add("java")
		g := "gradle"
		if exists(dir, "gradlew") {
			g = "./gradlew"
		}
		srcs = append(srcs, source{label: "gradle", verbs: map[string]string{"test": g + " test", "build": g + " build"}})
	}
	for _, f := range composeNames {
		if exists(dir, f) {
			add("docker")
			srcs = append(srcs, source{label: "compose", verbs: map[string]string{
				"start": "docker compose up", "build": "docker compose build", "install": "docker compose pull"}})
			break
		}
	}
	if exists(dir, "Dockerfile") {
		add("docker")
	}
	return
}

func targets(tool, body string) source {
	s := source{label: tool, scripts: map[string]string{}}
	for _, m := range target.FindAllStringSubmatch(body, -1) {
		if !strings.HasPrefix(m[1], ".") {
			s.scripts[m[1]] = tool + " " + m[1]
		}
	}
	return s
}

// pick builds the command list for one directory. For each verb a script the
// author wrote beats a language default.
func pick(dir string) ([]Command, []string) {
	srcs, stack := detect(dir)
	var out []Command
	have := map[string]bool{}
	add := func(name, run, src string) {
		if !have[name] {
			have[name] = true
			out = append(out, Command{Name: name, Run: run, Source: src})
		}
	}
	for _, v := range Verbs {
	scripts:
		for _, a := range aliases[v] {
			for _, s := range srcs {
				if run, ok := s.scripts[a]; ok {
					add(v, run, s.label)
					break scripts
				}
			}
		}
		for _, s := range srcs {
			if run, ok := s.verbs[v]; ok {
				add(v, run, s.label)
			}
		}
	}
	for _, s := range srcs {
		names := make([]string, 0, len(s.scripts))
		for n := range s.scripts {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			add(n, s.scripts[n], s.label)
		}
	}
	return out, stack
}

// resolve adds multi-service folders and .homedev.yml overrides to pick.
func resolve(dir string) ([]Command, []string) {
	cmds, stack := pick(dir)
	if svcs := nestedServices(dir); !hasMarker(dir) && len(svcs) > 0 {
		for _, v := range Verbs {
			var parts, names []string
			for _, s := range svcs {
				sub, st := pick(filepath.Join(dir, s))
				for _, t := range st {
					if !slices.Contains(stack, t) {
						stack = append(stack, t)
					}
				}
				for _, c := range sub {
					if c.Name == v {
						parts = append(parts, "(cd "+shellQuote(s)+" && "+c.Run+")")
						names = append(names, filepath.Base(s)+":"+v)
						cmds = append(cmds, Command{Name: names[len(names)-1], Run: parts[len(parts)-1], Source: c.Source})
					}
				}
			}
			if len(parts) == 0 {
				continue
			}
			all := Command{Name: v, Run: strings.Join(parts, " && "), Source: "services"}
			if v == "start" { // services run side by side
				all.Run, all.Parts = together(parts), names
			}
			cmds = append(cmds, all)
		}
	}
	var override struct {
		Commands map[string]string `yaml:"commands"`
	}
	yaml.Unmarshal([]byte(read(dir, ".homedev.yml")), &override)
	names := make([]string, 0, len(override.Commands))
	for n := range override.Commands {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c := Command{Name: n, Run: override.Commands[n], Source: ".homedev.yml"}
		if i := slices.IndexFunc(cmds, func(x Command) bool { return x.Name == n }); i >= 0 {
			cmds[i] = c
		} else {
			cmds = append(cmds, c)
		}
	}
	return cmds, stack
}
