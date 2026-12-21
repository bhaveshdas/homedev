package core

import (
	"os/exec"
	"runtime"
)

// Opener is the command that opens a URL in the user's browser.
func Opener() string {
	if runtime.GOOS == "darwin" {
		return "open"
	}
	return "xdg-open"
}

type Tool struct {
	Name, Use       string
	Required, Found bool
}

// Doctor reports which external programs are available.
func Doctor() []Tool {
	tools := []Tool{
		{Name: "git", Use: "repository status", Required: true},
		{Name: "lsof", Use: "ports and which project owns them", Required: true},
		{Name: "ps", Use: "background processes", Required: true},
		{Name: "docker", Use: "containers and compose"},
		{Name: "tmux", Use: "sessions"},
		{Name: "lazygit", Use: "g key (or set git_ui)"},
		{Name: Opener(), Use: "o key, open in browser"},
	}
	for i := range tools {
		_, err := exec.LookPath(tools[i].Name)
		tools[i].Found = err == nil
	}
	return tools
}
