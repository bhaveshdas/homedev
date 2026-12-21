package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Running a project's commands runs whatever its files say, so each project has
// to be approved once, and again whenever a file that defines commands changes.
// This does not vouch for the source code those commands execute.

var ErrUntrusted = errors.New("project is not trusted")

var definitionFiles = append([]string{".homedev.yml", "package.json", "Makefile", "justfile", "Justfile",
	"pyproject.toml", "Gemfile", "Rakefile", "gradlew", "build.gradle", "build.gradle.kts", "pom.xml",
	"Cargo.toml", "build.rs", "manage.py", "supabase/config.toml", ".npmrc", ".yarnrc.yml", ".pnpmfile.cjs"}, composeNames...)

func definitionDirs(dir string) []string {
	out := []string{dir}
	for _, s := range nestedServices(dir) {
		out = append(out, filepath.Join(dir, s))
	}
	return out
}

// fingerprint hashes the command definitions. For package.json only the scripts
// count, so adding a dependency does not ask again.
func fingerprint(dir string) string {
	h := sha256.New()
	for _, d := range definitionDirs(dir) {
		for _, f := range definitionFiles {
			body := read(d, f)
			if f == "package.json" && body != "" {
				var pkg struct{ Scripts map[string]string }
				if json.Unmarshal([]byte(body), &pkg) == nil {
					b, _ := json.Marshal(pkg.Scripts)
					body = string(b)
				}
			}
			rel, _ := filepath.Rel(dir, filepath.Join(d, f))
			fmt.Fprintf(h, "%s\x00%d\x00%s", rel, len(body), body)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func trustFile() string { return expand("~/.local/share/homedev/trust.json") }

func loadTrust() map[string]string {
	m := map[string]string{}
	b, _ := os.ReadFile(trustFile())
	json.Unmarshal(b, &m)
	return m
}

func saveTrust(m map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(trustFile()), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return os.WriteFile(trustFile(), b, 0o600)
}

func Trusted(dir string) bool { return loadTrust()[dir] == fingerprint(dir) }

func Trust(dir string) error {
	defer lock()()
	m := loadTrust()
	m[dir] = fingerprint(dir)
	return saveTrust(m)
}

func Untrust(dir string) error {
	defer lock()()
	m := loadTrust()
	delete(m, dir)
	return saveTrust(m)
}

var scriptRun = regexp.MustCompile(`\b(?:npm|pnpm|yarn|bun) run ([A-Za-z0-9_:./-]+)`)

// Explain lists what a command really runs, expanding package.json scripts and
// their pre/post hooks. It is what the user reads before trusting a project.
func Explain(p Project, c Command) []string {
	out := []string{"$ " + clean(c.Run)}
	for _, d := range definitionDirs(p.Path) {
		var pkg struct{ Scripts map[string]string }
		json.Unmarshal([]byte(read(d, "package.json")), &pkg)
		var names []string
		for _, m := range scriptRun.FindAllStringSubmatch(c.Run, -1) {
			names = append(names, "pre"+m[1], m[1], "post"+m[1])
		}
		if strings.Contains(c.Run, " install") {
			names = append(names, "preinstall", "install", "postinstall", "prepare")
		}
		for _, n := range names {
			if s, ok := pkg.Scripts[n]; ok {
				rel, _ := filepath.Rel(p.Path, d)
				out = append(out, clean(fmt.Sprintf("  %s/package.json %s: %s", rel, n, s)))
			}
		}
	}
	if c.Source == "make" || c.Source == "just" {
		files := []string{"Makefile"}
		if c.Source == "just" {
			files = []string{"justfile", "Justfile"}
		}
		for _, f := range files {
			if body := read(p.Path, f); body != "" {
				out = append(out, recipe(body, strings.TrimPrefix(c.Run, c.Source+" "), map[string]bool{})...)
				// Variables and includes can change what a recipe does.
				out = append(out, "  (variables and includes come from the "+f+")")
				break
			}
		}
	}
	return out
}

// recipe returns a make or just target with the targets it depends on.
func recipe(body, name string, seen map[string]bool) (out []string) {
	if seen[name] {
		return nil
	}
	seen[name] = true
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		head := regexp.MustCompile(`^@?` + regexp.QuoteMeta(name) + `(?:\s[^:=]*)?:([^=].*)?$`).FindStringSubmatch(l)
		if head == nil {
			continue
		}
		for _, dep := range strings.Fields(head[1]) {
			out = append(out, recipe(body, dep, seen)...)
		}
		out = append(out, "  "+clean(l))
		for _, r := range lines[i+1:] {
			if r != "" && r[0] != ' ' && r[0] != '\t' {
				break
			}
			if strings.TrimSpace(r) != "" {
				out = append(out, "      "+clean(strings.TrimSpace(r)))
			}
		}
	}
	return
}

// riskyGitConfig reports repository settings that make `git status` run programs.
// Clones never carry these, but downloaded archives can.
var riskyGitConfig = regexp.MustCompile(`(?im)^\s*\[\s*(filter|include|includeif)\b`)
