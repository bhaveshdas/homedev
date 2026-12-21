package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Running a project's commands runs whatever its files say, so each command is
// approved against what was on screen, and approvals lapse when a file that
// defines commands changes. It guards against surprises. It is not a sandbox:
// approved code, and the source it calls, can do anything the user can.

var (
	ErrUntrusted = errors.New("command is not approved")
	ErrChanged   = errors.New("files changed while you were reading; review again")
)

// GitCommand stands for running git in a repository, which obeys its config.
var GitCommand = Command{Name: "git", Run: "git"}

type approval struct {
	Files    string   `json:"files,omitempty"` // fingerprint the commands were approved at
	Commands []string `json:"commands,omitempty"`
	Git      string   `json:"git,omitempty"` // fingerprint of the repository config
}

func key(c Command) string { return digest(c.Name, c.Run) }

var definitionNames = []string{".homedev.yml", "package.json", "pyproject.toml", "Gemfile", "Rakefile",
	"gradlew", "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts",
	"gradle/wrapper/gradle-wrapper.properties", "pom.xml", ".mvn/extensions.xml", "Cargo.toml", "build.rs",
	".cargo/config", ".cargo/config.toml", "manage.py", "bin/rails", "supabase/config.toml",
	".npmrc", ".yarnrc", ".yarnrc.yml", ".pnpmfile.cjs", "bunfig.toml"}

func definitionDirs(dir string) []string {
	out := []string{dir}
	for _, s := range nestedServices(dir) {
		out = append(out, filepath.Join(dir, s))
	}
	return out
}

// definitions lists the files in dir that decide what commands do.
func definitions(dir string) (files, unresolved []string) {
	files = slices.Clone(definitionNames)
	for _, root := range []struct{ file, kind string }{{makefile(dir), "make"}, {justfile(dir), "just"}} {
		f, u := closure(dir, root.file, root.kind, map[string]bool{})
		files, unresolved = append(files, f...), append(unresolved, u...)
	}
	for _, pattern := range []string{"*.mk", "*.just"} {
		m, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, p := range m {
			files = append(files, filepath.Base(p))
		}
	}
	f, u := composeFiles(dir)
	files, unresolved = append(files, f...), append(unresolved, u...)
	if len(f) > 0 {
		files = append(files, ".env")
	}
	if y := regexp.MustCompile(`(?m)^yarnPath:\s*["']?([^"'\n]+)`).FindStringSubmatch(read(dir, ".yarnrc.yml")); y != nil {
		files = append(files, strings.TrimSpace(y[1]))
	}
	sort.Strings(files)
	return slices.Compact(files), unresolved
}

type manifest struct {
	Scripts        map[string]string `json:"scripts"`
	PackageManager string            `json:"packageManager,omitempty"`
	Config         any               `json:"config,omitempty"`
	Workspaces     any               `json:"workspaces,omitempty"`
}

// fingerprint hashes the command definitions. In package.json only the parts
// that affect commands count, so adding a dependency does not ask again.
func fingerprint(dir string) string {
	var parts []string
	for _, d := range definitionDirs(dir) {
		files, _ := definitions(d)
		for _, f := range files {
			body := read(d, f)
			if f == "package.json" && body != "" {
				var pkg manifest
				if json.Unmarshal([]byte(body), &pkg) == nil {
					b, _ := json.Marshal(pkg)
					body = string(b)
				}
			}
			if body != "" {
				rel, _ := filepath.Rel(dir, d)
				parts = append(parts, rel, f, body)
			}
		}
	}
	return digest(parts...)
}

// gitDir finds a repository's metadata without running git.
func gitDir(dir string) string {
	p := filepath.Join(dir, ".git")
	if link, ok := strings.CutPrefix(read(dir, ".git"), "gitdir:"); ok {
		p = strings.TrimSpace(link)
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
	}
	return p
}

// gitFingerprint covers the repository config except remotes and branches,
// which change in normal use.
func gitFingerprint(dir string) string {
	g := gitDir(dir)
	common := g
	if c := strings.TrimSpace(read(g, "commondir")); c != "" {
		if !filepath.IsAbs(c) {
			c = filepath.Join(g, c)
		}
		common = c
	}
	var kept []string
	for _, body := range []string{read(common, "config"), read(g, "config.worktree")} {
		skip := false
		for _, l := range strings.Split(body, "\n") {
			if t := strings.TrimSpace(l); strings.HasPrefix(t, "[") {
				s := strings.ToLower(t)
				skip = (strings.HasPrefix(s, `[remote "`) || strings.HasPrefix(s, `[branch "`)) && strings.HasSuffix(s, `"]`)
			}
			if !skip && strings.TrimSpace(l) != "" {
				kept = append(kept, l)
			}
		}
	}
	return digest(append(kept, g)...)
}

func trustFile() string { return expand("~/.local/share/homedev/trust.json") }

func loadTrust() map[string]approval {
	m := map[string]approval{}
	b, _ := os.ReadFile(trustFile())
	if json.Unmarshal(b, &m) != nil {
		return map[string]approval{}
	}
	return m
}

func updateTrust(dir string, change func(*approval)) error {
	defer lock()()
	m := loadTrust()
	a := m[dir]
	change(&a)
	m[dir] = a
	if a.Git == "" && len(a.Commands) == 0 {
		delete(m, dir)
	}
	if err := os.MkdirAll(filepath.Dir(trustFile()), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(trustFile()+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(trustFile()+".tmp", trustFile())
}

// Trusted reports whether this exact command is approved as the files stand.
func Trusted(dir string, c Command) bool {
	if c.Name == GitCommand.Name && c.Run == GitCommand.Run {
		return GitTrusted(dir)
	}
	a := loadTrust()[dir]
	return slices.Contains(a.Commands, key(c)) && a.Files == fingerprint(dir)
}

// GitTrusted reports whether git may run in this repository.
func GitTrusted(dir string) bool {
	a := loadTrust()[dir]
	return a.Git != "" && a.Git == gitFingerprint(dir)
}

// TrustGit allows git in a repository without approving any command.
func TrustGit(dir string) error {
	return updateTrust(dir, func(a *approval) { a.Git = gitFingerprint(dir) })
}

func Untrust(dir string) error { return updateTrust(dir, func(a *approval) { *a = approval{} }) }

// Review is what the user is shown, bound to the files as they were then.
type Review struct {
	Dir      string
	Commands []Command
	Lines    []string
	files    string
	git      string
}

// NewReview describes what approving these commands would allow.
func NewReview(p Project, cs ...Command) Review {
	// Fingerprint first: anything that changes afterwards fails Approve.
	r := Review{Dir: p.Path, Commands: cs, files: fingerprint(p.Path), git: gitFingerprint(p.Path)}
	for i, c := range cs {
		if len(cs) > 1 {
			if i > 0 {
				r.Lines = append(r.Lines, "")
			}
			r.Lines = append(r.Lines, c.Name+":")
		}
		for _, l := range strings.Split(c.Run, "\n") {
			r.Lines = append(r.Lines, "$ "+clean(l))
		}
	}
	r.Lines = append(r.Lines, explain(p.Path, cs)...)
	if exists(p.Path, ".git") {
		r.Lines = append(r.Lines, "", "Approving also lets dev run git in this folder.")
	}
	return r
}

// Approve records the review, unless anything it described has changed.
func (r Review) Approve() error {
	if fingerprint(r.Dir) != r.files {
		return ErrChanged
	}
	fresh := Load(r.Dir)
	var keys []string
	git := false
	for _, c := range r.Commands {
		if c.Name == GitCommand.Name && c.Run == GitCommand.Run {
			git = true
			continue
		}
		now, known := fresh.Command(c.Name)
		if known && c.Source != "" && now.Run != c.Run {
			return ErrChanged
		}
		keys = append(keys, key(c))
		// A multi-service command covers the services it is made of.
		for _, name := range c.Parts {
			if part, ok := fresh.Command(name); ok {
				keys = append(keys, key(part))
			}
		}
	}
	if (git || exists(r.Dir, ".git")) && gitFingerprint(r.Dir) != r.git {
		return ErrChanged
	}
	return updateTrust(r.Dir, func(a *approval) {
		if a.Files != r.files {
			a.Files, a.Commands = r.files, nil
		}
		for _, k := range keys {
			if !slices.Contains(a.Commands, k) {
				a.Commands = append(a.Commands, k)
			}
		}
		if exists(r.Dir, ".git") {
			a.Git = r.git
		}
	})
}

var (
	nodeTool    = regexp.MustCompile(`\b(npm|pnpm|yarn|bun)\b`)
	makeTool    = regexp.MustCompile(`\bmake\b`)
	justTool    = regexp.MustCompile(`\bjust\b`)
	composeTool = regexp.MustCompile(`\bdocker[ -]compose\b`)
	scriptName  = regexp.MustCompile(`\b(?:npm|pnpm|yarn|bun)(?: run)? ([A-Za-z0-9_:./-]+)`)
	secretLine  = regexp.MustCompile(`(?i)(_auth|token|password|secret)`)
)

// show prints a whole file: a partial view could hide the part that matters.
func show(dir, rel, file string) []string {
	body := read(dir, file)
	if body == "" {
		return nil
	}
	out := []string{"", filepath.Join(rel, file) + ":"}
	for _, l := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
		if secretLine.MatchString(l) && strings.HasPrefix(file, ".") {
			l = "(line with a credential hidden)"
		}
		out = append(out, "    "+clean(strings.ReplaceAll(l, "\t", "    ")))
	}
	return out
}

// explain lists everything the commands can reach through the files that
// define them. It does not guess which script calls which: it shows them all.
func explain(dir string, cs []Command) (out []string) {
	var all []string
	for _, c := range cs {
		all = append(all, c.Run)
	}
	run := strings.Join(all, "\n")
	var called []string
	for _, m := range scriptName.FindAllStringSubmatch(run, -1) {
		called = append(called, "pre"+m[1], m[1], "post"+m[1])
	}
	if strings.Contains(run, " install") {
		called = append(called, "preinstall", "install", "postinstall", "prepare")
	}
	for _, d := range definitionDirs(dir) {
		rel, _ := filepath.Rel(dir, d)
		var pkg manifest
		json.Unmarshal([]byte(read(d, "package.json")), &pkg)
		if nodeTool.MatchString(run) && len(pkg.Scripts) > 0 {
			var direct, other []string
			for name, s := range pkg.Scripts {
				line := clean(fmt.Sprintf("    %s: %s", name, s))
				if slices.Contains(called, name) {
					direct = append(direct, line)
				} else {
					other = append(other, line)
				}
			}
			sort.Strings(direct)
			sort.Strings(other)
			out = append(out, "", filepath.Join(rel, "package.json")+" scripts run:")
			out = append(out, direct...)
			if len(other) > 0 {
				out = append(out, "  other scripts these can call:")
				out = append(out, other...)
			}
			if pkg.PackageManager != "" {
				out = append(out, "  package manager: "+clean(pkg.PackageManager))
			}
		}
		if nodeTool.MatchString(run) {
			for _, f := range []string{".npmrc", ".yarnrc", ".yarnrc.yml", ".pnpmfile.cjs", "bunfig.toml"} {
				out = append(out, show(d, rel, f)...)
			}
		}
		var unresolved []string
		if makeTool.MatchString(run) {
			files, u := closure(d, makefile(d), "make", map[string]bool{})
			for _, f := range files {
				out = append(out, show(d, rel, f)...)
			}
			unresolved = append(unresolved, u...)
		}
		if justTool.MatchString(run) {
			files, u := closure(d, justfile(d), "just", map[string]bool{})
			for _, f := range files {
				out = append(out, show(d, rel, f)...)
			}
			unresolved = append(unresolved, u...)
		}
		if composeTool.MatchString(run) {
			files, u := composeFiles(d)
			for _, f := range files {
				out = append(out, show(d, rel, f)...)
			}
			unresolved = append(unresolved, u...)
		}
		for _, u := range unresolved {
			out = append(out, "", "WARNING: also includes "+clean(u)+", which can't be read ahead; changes there go unnoticed")
		}
	}
	return append(out, "", "Source files and scripts that these call are not shown.")
}
