// Package core discovers projects and talks to the system (processes, ports,
// docker, git). It has no UI code so the CLI and TUI behave identically.
package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config is read from ~/.config/homedev/config.yml.
type Config struct {
	Roots  []string `yaml:"roots"`
	Depth  int      `yaml:"depth"`
	Ignore []string `yaml:"ignore"` // directory names or paths to skip
	Editor string   `yaml:"editor"`
	GitUI  string   `yaml:"git_ui"`
	// Hours up and unchanged before something counts as a leftover.
	StaleHours int `yaml:"stale_hours"`
}

func expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, strings.TrimPrefix(p[1:], "/"))
	}
	return p
}

func ConfigPath() string { return expand("~/.config/homedev/config.yml") }
func StateDir() string   { return expand("~/.local/state/homedev") }

func LoadConfig() (Config, error) {
	c := Config{Roots: []string{"~"}, Depth: 5, StaleHours: 12}
	b, err := os.ReadFile(ConfigPath())
	if err != nil && !os.IsNotExist(err) {
		return c, err
	}
	if err := yaml.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", ConfigPath(), err)
	}
	for i := range c.Roots {
		c.Roots[i] = expand(c.Roots[i])
	}
	for i := range c.Ignore {
		c.Ignore[i] = expand(c.Ignore[i])
	}
	c.GitUI = expand(c.GitUI)
	return c, nil
}
