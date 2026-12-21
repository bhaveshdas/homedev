package core

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const maxRead = 4 << 20

// read returns a regular file's contents. Devices and pipes are refused, so a
// hostile project can't hang or exhaust a scan.
func read(dir, name string) string {
	path := name
	if !filepath.IsAbs(name) {
		path = filepath.Join(dir, name)
	}
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, maxRead))
	return string(b)
}

func digest(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		io.WriteString(h, p)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// pickFile returns the first candidate that is present under exactly that name,
// mirroring the order the tool itself uses.
func pickFile(dir string, candidates ...string) string {
	entries, _ := os.ReadDir(dir)
	for _, c := range candidates {
		if slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == c }) {
			return c
		}
	}
	return ""
}

// make prefers GNUmakefile over makefile over Makefile.
func makefile(dir string) string { return pickFile(dir, "GNUmakefile", "makefile", "Makefile") }

func justfile(dir string) string { return pickFile(dir, "justfile", ".justfile", "Justfile") }

var composeOverrides = []string{"compose.override.yaml", "compose.override.yml",
	"docker-compose.override.yaml", "docker-compose.override.yml"}

var includeLine = map[string]*regexp.Regexp{
	"make": regexp.MustCompile(`(?m)^ *(?:-include|sinclude|include)[ \t]+(.+)$`),
	"just": regexp.MustCompile(`(?m)^(?:import|mod)\??[ \t]+(?:[A-Za-z0-9_-]+[ \t]+)?['"](.+?)['"]`),
}

// closure follows include directives from file. unresolved lists those that
// depend on variables and so can't be followed by reading alone.
func closure(dir, file, kind string, seen map[string]bool) (files, unresolved []string) {
	if file == "" || seen[file] || len(seen) > 100 {
		return
	}
	seen[file] = true
	files = []string{file}
	body := read(dir, file)
	var next []string
	if re := includeLine[kind]; re != nil {
		for _, m := range re.FindAllStringSubmatch(body, -1) {
			words := []string{m[1]}
			if kind == "make" {
				line, _, _ := strings.Cut(m[1], "#")
				words = strings.Fields(line)
			}
			for _, w := range words {
				if strings.Contains(w, "$") {
					unresolved = append(unresolved, w)
					continue
				}
				next = append(next, w)
			}
		}
	}
	if kind == "compose" {
		var doc any
		yaml.Unmarshal([]byte(body), &doc)
		for _, ref := range composeRefs(doc, "") {
			if strings.Contains(ref, "$") {
				unresolved = append(unresolved, ref)
				continue
			}
			// Compose resolves these relative to the file naming them.
			if !filepath.IsAbs(ref) {
				ref = filepath.Join(filepath.Dir(file), ref)
			}
			next = append(next, ref)
		}
	}
	for _, n := range next {
		pattern := n
		if !filepath.IsAbs(n) {
			pattern = filepath.Join(dir, n)
		}
		matches, _ := filepath.Glob(pattern)
		if matches == nil {
			matches = []string{pattern} // hashed as empty, so creating it is noticed
		}
		for _, m := range matches {
			if rel, err := filepath.Rel(dir, m); err == nil {
				m = rel
			}
			f, u := closure(dir, m, kind, seen)
			files, unresolved = append(files, f...), append(unresolved, u...)
		}
	}
	return
}

// composeRefs collects files named by include: and extends: file:.
func composeRefs(node any, key string) (out []string) {
	switch v := node.(type) {
	case map[string]any:
		if key == "extends" {
			if f, ok := v["file"].(string); ok {
				out = append(out, f)
			}
		}
		for k, x := range v {
			if key == "include" && k == "path" {
				out = append(out, composeRefs(x, "include")...)
			} else {
				out = append(out, composeRefs(x, k)...)
			}
		}
	case []any:
		for _, x := range v {
			out = append(out, composeRefs(x, key)...)
		}
	case string:
		if key == "include" {
			out = append(out, v)
		}
	}
	return
}

var composeFileVar = regexp.MustCompile(`(?m)^\s*(?:export\s+)?COMPOSE_FILE\s*=\s*["']?([^"'\n#]+)`)

// composeFiles is everything docker compose would load from dir.
func composeFiles(dir string) (files, unresolved []string) {
	roots := []string{}
	if m := composeFileVar.FindStringSubmatch(read(dir, ".env")); m != nil {
		roots = strings.Split(strings.TrimSpace(m[1]), ":")
	}
	for _, f := range append(slices.Clone(composeNames), composeOverrides...) {
		if exists(dir, f) {
			roots = append(roots, f)
		}
	}
	seen := map[string]bool{}
	for _, r := range roots {
		f, u := closure(dir, r, "compose", seen)
		files, unresolved = append(files, f...), append(unresolved, u...)
	}
	return
}
