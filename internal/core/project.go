package core

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// Project is one local development environment.
type Project struct {
	Name       string
	Path       string
	Stack      []string
	Desc       string
	Commands   []Command
	Warnings   []string // setup problems worth surfacing, e.g. missing .env
	SupabaseID string   // links containers started by the supabase CLI
}

func (p Project) Command(name string) (Command, bool) {
	for _, c := range p.Commands {
		if c.Name == name {
			return c, true
		}
	}
	return Command{}, false
}

var composeNames = []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}

var markers = append([]string{"package.json", "go.mod", "Cargo.toml", "pyproject.toml",
	"requirements.txt", "Gemfile", "pom.xml", "build.gradle", "build.gradle.kts",
	"Makefile", "makefile", "GNUmakefile", "justfile", "Justfile", ".justfile", ".homedev.yml"}, composeNames...)

// Subfolders that, when two or more exist, make their parent a single project.
var serviceDirs = []string{"frontend", "backend", "web", "api", "server", "client", "app"}

var skipDirs = map[string]bool{
	"node_modules": true, "vendor": true, "target": true, "dist": true, "build": true,
	"venv": true, "__pycache__": true, "Library": true, "Applications": true,
	"Movies": true, "Music": true, "Pictures": true, "OrbStack": true,
}

func exists(parts ...string) bool {
	_, err := os.Stat(filepath.Join(parts...))
	return err == nil
}

func hasMarker(dir string) bool {
	return slices.ContainsFunc(markers, func(m string) bool { return exists(dir, m) })
}

func services(dir string) (out []string) {
	for _, s := range serviceDirs {
		if hasMarker(filepath.Join(dir, s)) {
			out = append(out, s)
		}
	}
	return
}

// Discover walks the roots. A git repo or a folder with a build manifest is a
// project. Inside a project only nested git repos are reported, so monorepo
// packages don't flood the list. The home directory itself is never a project.
func Discover(c Config) []Project {
	home, _ := os.UserHomeDir()
	seen := map[string]bool{}
	var out []Project
	for _, root := range c.Roots {
		var owners []string // project dirs that are ancestors of the current path
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			name := d.Name()
			if path != root && (strings.HasPrefix(name, ".") || skipDirs[name] ||
				slices.Contains(c.Ignore, name) || slices.Contains(c.Ignore, path) ||
				path == filepath.Join(home, "go")) {
				return filepath.SkipDir
			}
			rel, _ := filepath.Rel(root, path)
			depth := 0
			if rel != "." {
				depth = strings.Count(rel, string(filepath.Separator)) + 1
			}
			if depth > c.Depth {
				return filepath.SkipDir
			}
			for len(owners) > 0 && !strings.HasPrefix(path, owners[len(owners)-1]+"/") {
				owners = owners[:len(owners)-1]
			}
			if path == home {
				return nil
			}
			isRepo := exists(path, ".git")
			isProject := isRepo || (len(owners) == 0 && (hasMarker(path) || len(services(path)) >= 2))
			if isProject {
				owners = append(owners, path)
				if !seen[path] {
					seen[path] = true
					out = append(out, Load(path))
				}
			}
			return nil
		})
	}
	uniqueNames(out)
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

var supabaseID = regexp.MustCompile(`(?m)^project_id\s*=\s*"([^"]+)"`)

// Has reports whether a container belongs to project i of ps.
func Has(ps []Project, i int, c Container) bool {
	if c.Supabase != "" {
		return ps[i].SupabaseID == c.Supabase
	}
	j := Owner(ps, c.Dir)
	return j == i
}

// uniqueNames prefixes parent folders until duplicate names are told apart.
func uniqueNames(ps []Project) {
	home, _ := os.UserHomeDir()
	for level := 0; level < 6; level++ {
		count := map[string]int{}
		for _, p := range ps {
			count[strings.ToLower(p.Name)]++
		}
		for i := range ps {
			parts := strings.Split(strings.TrimPrefix(strings.TrimPrefix(ps[i].Path, home), "/"), "/")
			n := strings.Count(ps[i].Name, "/") + 1
			if count[strings.ToLower(ps[i].Name)] > 1 && n < len(parts) {
				ps[i].Name = strings.Join(parts[len(parts)-n-1:], "/")
			}
		}
	}
}

// nestedServices finds service folders directly under dir, or one level lower.
func nestedServices(dir string) []string {
	if s := services(dir); len(s) > 0 {
		return s
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() || strings.HasPrefix(n, ".") || skipDirs[n] || exists(dir, n, ".git") {
			continue
		}
		if s := services(filepath.Join(dir, n)); len(s) > 0 {
			for i := range s {
				s[i] = n + "/" + s[i]
			}
			return s
		}
	}
	return nil
}

// Load inspects a single directory. It only reads files; nothing is executed.
func Load(dir string) Project {
	p := Project{Name: filepath.Base(dir), Path: dir}
	p.Commands, p.Stack = resolve(dir)
	p.Desc = describe(dir)
	if m := supabaseID.FindStringSubmatch(read(dir, "supabase/config.toml")); m != nil {
		p.SupabaseID = m[1]
		p.Stack = append(p.Stack, "supabase")
		for _, c := range []Command{{Name: "db:start", Run: "supabase start", Source: "supabase"}, {Name: "db:stop", Run: "supabase stop", Source: "supabase"}} {
			if _, ok := p.Command(c.Name); !ok {
				p.Commands = append(p.Commands, c)
			}
		}
	}
	if (exists(dir, ".env.example") || exists(dir, ".env.sample")) && !exists(dir, ".env") && !exists(dir, ".env.local") {
		p.Warnings = append(p.Warnings, ".env missing (an example file exists)")
	}
	if exists(dir, "package.json") && !exists(dir, "node_modules") {
		p.Warnings = append(p.Warnings, "node_modules missing: run install")
	}
	return p
}

// describe returns the first line of prose in the README.
func describe(dir string) string {
	for _, n := range []string{"README.md", "readme.md", "Readme.md", "README"} {
		body := read(dir, n)
		if body == "" {
			continue
		}
		s := bufio.NewScanner(strings.NewReader(body))
		fence := false
		for i := 0; i < 60 && s.Scan(); i++ {
			l := strings.TrimSpace(s.Text())
			if strings.HasPrefix(l, "```") {
				fence = !fence
				continue
			}
			if fence || len(l) < 20 || strings.ContainsAny(l[:1], "#<![|-=*>") {
				continue
			}
			return clean(l)
		}
	}
	return ""
}

// clean drops control characters so file contents can't inject terminal escapes.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		// Cf covers bidirectional overrides, which can reorder what is shown.
		if r < 32 || (r >= 127 && r < 160) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}
