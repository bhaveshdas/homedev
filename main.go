// homedev: one dashboard and one command for every local project.
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bhaveshdas/homedev/internal/core"
	"github.com/bhaveshdas/homedev/internal/ui"
)

const usage = `dev: one command for every project

DASHBOARD    dev

IN A PROJECT  (or add a project name: dev test tracker)
  dev up | down               start in the background | stop
  dev logs [-f]               output of dev up
  dev start                   start in the foreground
  dev install | test | build | lint | format
  dev <script>                any script, make target or recipe
  dev test -- <args>          pass arguments through
  dev cmds | info             what can run here | summary
  dev trust | untrust         approve every command here | revoke
  dev trust --git <folder>    let dev run git in the repos under a folder
  dev session                 open or resume a tmux session
  dev note -- "text"          add a note (dev note: read them)

ALL PROJECTS
  dev ls                      every project
  dev ports                   which project holds each port
  dev ps                      background runs, including failed ones
  dev stale                   running but unused
  dev ws                      list workspaces
  dev ws toggle <name> [proj] add or remove a project
  dev up|down|session @<name> act on a whole workspace

DOCKER AND AGENTS
  dev df | prune              disk usage | clean up (asks first)
  dev ls|info|cmds|ports|stale --json
  dev agents                  instructions for AGENTS.md / CLAUDE.md
  dev doctor | version        check required tools | show version

Override commands in .homedev.yml:  commands: {start: "..."}  ports: [3000]
`

// here is the nearest enclosing project of dir.
func here(dir string) (core.Project, error) {
	home, _ := os.UserHomeDir()
	for d := dir; d != home && d != filepath.Dir(d); d = filepath.Dir(d) {
		p := core.Load(d)
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil || len(p.Commands) > 0 {
			return p, nil
		}
	}
	return core.Project{}, errors.New("not inside a project: name one (see `dev ls`)")
}

func find(cfg core.Config, name string) (core.Project, error) {
	if name == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return core.Project{}, err
		}
		return here(cwd)
	}
	var hits []core.Project
	for _, p := range core.Discover(cfg) {
		if strings.EqualFold(p.Name, name) {
			return p, nil
		}
		if strings.Contains(strings.ToLower(p.Name), strings.ToLower(name)) {
			hits = append(hits, p)
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	if len(hits) == 0 {
		return core.Project{}, fmt.Errorf("no project matches %q", name)
	}
	var names []string
	for _, p := range hits {
		names = append(names, p.Name)
	}
	return core.Project{}, fmt.Errorf("%q matches several: %s", name, strings.Join(names, ", "))
}

func command(p core.Project, name string) (core.Command, error) {
	if c, ok := p.Command(name); ok {
		return c, nil
	}
	return core.Command{}, fmt.Errorf("%s has no %q command (see `dev cmds`, or add it to .homedev.yml)", p.Name, name)
}

func passthrough(dir, line string) error {
	c := exec.Command("/bin/sh", "-c", line)
	c.Dir, c.Stdin, c.Stdout, c.Stderr = dir, os.Stdin, os.Stdout, os.Stderr
	signal.Ignore(os.Interrupt) // let the child decide how to handle ctrl-c
	defer signal.Reset(os.Interrupt)
	return c.Run()
}

//go:embed agent-instructions.md
var agentsText string

func printJSON(v any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	return e.Encode(v)
}

// ensureApproved asks at a terminal. Without one it fails, which stops scripts
// and most agents, though a program that fakes a terminal can still answer.
func ensureApproved(p core.Project, cs ...core.Command) error {
	var need []core.Command
	for _, c := range cs {
		if !core.Trusted(p.Path, c) {
			need = append(need, c)
		}
	}
	if len(need) == 0 {
		return nil
	}
	if _, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), ioctlGetTermios); err != nil {
		return fmt.Errorf("%s: %q is not approved: a person needs to run `dev trust` in %s", p.Name, need[0].Name, p.Path)
	}
	r := core.NewReview(p, need...)
	fmt.Fprintf(os.Stderr, "%s (%s) needs approval. This will run:\n", p.Name, p.Path)
	for _, l := range r.Lines {
		fmt.Fprintln(os.Stderr, "  "+l)
	}
	fmt.Fprint(os.Stderr, "Approve? [y/N] ")
	var answer string
	fmt.Scanln(&answer)
	if answer != "y" && answer != "Y" {
		return errors.New("not approved, nothing was run")
	}
	return r.Approve()
}

// trustGit allows git, and no commands, in every repository under folder.
func trustGit(cfg core.Config, folder string) error {
	root, err := filepath.Abs(folder)
	if err != nil {
		return err
	}
	if _, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), ioctlGetTermios); err != nil {
		return errors.New("a person needs to run this at a terminal")
	}
	var dirs []string
	for _, p := range core.Discover(cfg) {
		if _, err := os.Stat(filepath.Join(p.Path, ".git")); err == nil && core.Within(p.Path, root) && !core.GitTrusted(p.Path) {
			dirs = append(dirs, p.Path)
		}
	}
	if len(dirs) == 0 {
		fmt.Println("nothing to approve under", root)
		return nil
	}
	fmt.Fprintf(os.Stderr, "git will be allowed to run in:\n  %s\n", strings.Join(dirs, "\n  "))
	fmt.Fprint(os.Stderr, "Only say yes if none of these came from someone you don't trust. Approve? [y/N] ")
	var answer string
	fmt.Scanln(&answer)
	if answer != "y" && answer != "Y" {
		return errors.New("not approved")
	}
	for _, d := range dirs {
		if err := core.TrustGit(d); err != nil {
			return err
		}
	}
	return nil
}

func attach(name string, dirs []string) error {
	c, err := core.Session(name, dirs)
	if err != nil {
		return err
	}
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

func workspaces(cfg core.Config, args []string) error {
	if len(args) >= 2 && args[0] == "toggle" {
		name := ""
		if len(args) > 2 {
			name = args[2]
		}
		p, err := find(cfg, name)
		if err != nil {
			return err
		}
		added, err := core.Toggle(args[1], p.Path)
		if err == nil {
			fmt.Printf("%s: %s %s\n", args[1], map[bool]string{true: "added", false: "removed"}[added], p.Name)
		}
		return err
	}
	if len(args) > 0 {
		return errors.New("usage: dev ws [toggle <name> [project]]")
	}
	w, err := core.LoadWorkspaces()
	for name, dirs := range w {
		fmt.Printf("@%s\n  %s\n", name, strings.Join(dirs, "\n  "))
	}
	return err
}

// workspace applies a verb to every project of a workspace.
func workspace(verb, name string) error {
	w, err := core.LoadWorkspaces()
	if err != nil {
		return err
	}
	dirs, ok := w[name]
	if !ok {
		return fmt.Errorf("no workspace %q (see `dev ws`)", name)
	}
	switch verb {
	case "up":
		report, err := core.StartAll(dirs)
		for _, l := range report {
			fmt.Println(l)
		}
		return err
	case "down", "stop":
		n, err := core.StopAll(dirs)
		fmt.Printf("stopped %d process(es)\n", n)
		return err
	case "session":
		return attach(name, dirs)
	default:
		return fmt.Errorf("workspaces support up, down and session, not %q", verb)
	}
}

// version is set at build time.
var version = "dev"

func run(args []string) error {
	cfg, err := core.LoadConfig()
	if err != nil {
		return err
	}
	var extra []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, extra = args[:i], args[i+1:]
	}
	if len(args) == 0 {
		cwd, _ := os.Getwd()
		return ui.Run(cfg, cwd)
	}
	verb := args[0]
	follow := verb == "logs" && slices.Contains(args, "-f")
	gitOnly := verb == "trust" && slices.Contains(args, "--git")
	asJSON := slices.Contains(args, "--json")
	args = slices.DeleteFunc(args, func(a string) bool { return a == "--json" })
	if len(args) == 0 { // `dev --json` on its own
		verb, args = "ls", []string{"ls"}
	}
	args = slices.DeleteFunc(args[1:], func(a string) bool { return (follow && a == "-f") || (gitOnly && a == "--git") })
	if verb == "ws" {
		return workspaces(cfg, args)
	}
	if gitOnly {
		if len(args) != 1 {
			return errors.New("usage: dev trust --git <folder>")
		}
		return trustGit(cfg, args[0])
	}
	name := ""
	if len(args) > 1 {
		return fmt.Errorf("unexpected %q (put command arguments after --)", args[1])
	} else if len(args) == 1 {
		name = args[0]
	}

	switch verb {
	case "version", "--version":
		fmt.Println("homedev", version)
		return nil
	case "doctor":
		missing := false
		for _, t := range core.Doctor() {
			if t.Name == "lazygit" && cfg.GitUI != "" {
				_, err := os.Stat(cfg.GitUI)
				t.Found = err == nil
			}
			mark, kind := "ok     ", "optional"
			if t.Required {
				kind = "required"
			}
			if !t.Found {
				mark = "missing"
				missing = missing || t.Required
			}
			fmt.Printf("%s  %-9s %-9s %s\n", mark, t.Name, kind, t.Use)
		}
		if missing {
			return errors.New("a required tool is missing")
		}
		return nil
	case "help", "-h", "--help":
		fmt.Print(usage, "\nDASHBOARD KEYS  (press ? inside)\n\n", ui.Keys(), "\n")
		return nil
	case "df":
		return passthrough("", "docker system df")
	case "prune":
		return passthrough("", "docker system prune")
	case "agents":
		fmt.Print(agentsText)
		return nil
	case "ps":
		for _, x := range core.AllProcs() {
			state := "running"
			if !x.Alive() {
				state = x.State()
			}
			fmt.Printf("%-20s %-10s pid %-7d %s\n", state, x.Command, x.PID, x.Dir)
		}
		return nil
	case "stale":
		all := core.Discover(cfg)
		cs, _ := core.Containers()
		found := core.Leftovers(all, core.Listeners(), cs, time.Duration(cfg.StaleHours)*time.Hour)
		if asJSON {
			return printJSON(append([]core.Leftover{}, found...))
		}
		for _, x := range found {
			fmt.Printf("%-28s %-10s pid %-7d ports %v containers %d  %s\n", x.Project, x.Kind, x.PID, x.Ports, len(x.IDs), x.Reason)
		}
		if len(found) == 0 {
			fmt.Println("nothing left over")
		}
		return nil
	case "ls":
		if asJSON {
			all := core.Discover(cfg)
			return printJSON(core.Describe(all, all, false))
		}
		procs := core.Procs()
		for _, p := range core.Discover(cfg) {
			mark := " "
			if slices.ContainsFunc(procs, func(x core.Proc) bool { return core.Belongs(x.Dir, p.Path) }) {
				mark = "●"
			}
			fmt.Printf("%s %-32s %-24s %s\n", mark, p.Name, strings.Join(p.Stack, ","), p.Path)
		}
		return nil
	case "ports":
		ps := core.Discover(cfg)
		if asJSON {
			return printJSON(core.Ports(ps, core.Listeners()))
		}
		for _, l := range core.Listeners() {
			where := l.Dir
			if i := core.Owner(ps, l.Dir); i >= 0 {
				where = ps[i].Name
			}
			fmt.Printf(":%-6d %-18s pid %-7d %s\n", l.Port, l.Proc, l.PID, where)
		}
		return nil
	}

	if ws, ok := strings.CutPrefix(name, "@"); ok {
		return workspace(verb, ws)
	}
	p, err := find(cfg, name)
	if err != nil {
		return err
	}
	if asJSON && (verb == "info" || verb == "cmds") {
		all := core.Discover(cfg)
		if !slices.ContainsFunc(all, func(x core.Project) bool { return x.Path == p.Path }) {
			all = append(all, p)
		}
		return printJSON(core.Describe(all, []core.Project{p}, true)[0])
	}
	if verb == "up" || verb == "start" {
		for _, w := range core.StartWarnings(p) {
			fmt.Fprintln(os.Stderr, "warning:", w)
		}
	}
	switch verb {
	case "note", "notes":
		if len(extra) > 0 {
			return core.AddNote(p.Path, core.Sanitize(strings.Join(extra, " ")))
		}
		for _, l := range strings.Split(core.ReadNote(p.Path), "\n") {
			fmt.Println(core.Sanitize(l))
		}
	case "session":
		return attach(p.Name, []string{p.Path})
	case "trust":
		return ensureApproved(p, p.Commands...)
	case "untrust":
		return core.Untrust(p.Path)
	case "up":
		c, err := command(p, "start")
		if err != nil {
			return err
		}
		if err := ensureApproved(p, c); err != nil {
			return err
		}
		started, err := core.StartCommand(p, c)
		if err != nil {
			return err
		}
		time.Sleep(1500 * time.Millisecond)
		var failed []string
		for _, x := range started {
			if !x.Alive() && x.Failed() {
				for _, l := range core.Tail(x.Log, 15) {
					fmt.Fprintln(os.Stderr, "  "+core.Sanitize(l))
				}
				failed = append(failed, x.Command+" "+x.State())
				continue
			}
			fmt.Printf("started %s %s (pid %d): %s\n", p.Name, x.Command, x.PID, x.Run)
		}
		if len(failed) > 0 {
			return fmt.Errorf("%s: %s right after starting", p.Name, strings.Join(failed, "; "))
		}
		fmt.Println("logs: dev logs -f")
	case "down", "stop":
		n, err := core.Stop(p.Path)
		if err != nil {
			return err
		}
		fmt.Printf("stopped %d process(es) in %s\n", n, p.Name)
	case "logs":
		logs := core.Logs(p)
		if len(logs) == 0 {
			return fmt.Errorf("no logs for %s yet: run `dev up`", p.Name)
		}
		// A multi-service project shows every service; otherwise the newest log.
		show := logs[:1]
		if c, ok := p.Command("start"); ok {
			var parts []core.LogFile
			for _, l := range logs {
				if slices.Contains(c.Parts, l.Command) {
					parts = append(parts, l)
				}
			}
			if len(parts) > 0 {
				show = parts
			}
		}
		if follow {
			line := "tail -n 200 -f"
			for _, l := range show {
				line += " '" + strings.ReplaceAll(l.Path, "'", `'\''`) + "'"
			}
			return passthrough(p.Path, line)
		}
		for _, f := range show {
			if len(show) > 1 {
				fmt.Printf("==> %s <==\n", f.Command)
			}
			for _, l := range core.Tail(f.Path, 200) {
				fmt.Println(l)
			}
		}
	case "cmds":
		for _, c := range p.Commands {
			fmt.Printf("%-20s %-50s (%s)\n", c.Name, c.Run, c.Source)
		}
	case "info":
		g := core.GitStatus(p.Path)
		fmt.Printf("%s\n%s\n\npath   %s\nstack  %s\n", p.Name, p.Desc, p.Path, strings.Join(p.Stack, ", "))
		if g.Repo && g.Hidden {
			fmt.Printf("git    %s (not approved, so git was not run)\n", g.Branch)
		} else if g.Repo {
			fmt.Printf("git    %s, %d changed, %d ahead, %d behind\n", g.Branch, len(g.Changes), g.Ahead, g.Behind)
		}
		for _, w := range p.Warnings {
			fmt.Println("warn  ", w)
		}
	default:
		c, err := command(p, verb)
		if err != nil {
			return err
		}
		line := c.Run
		if len(extra) > 0 {
			if c.Source == "npm" {
				line += " --" // npm needs its own separator
			}
			for _, a := range extra {
				line += " '" + strings.ReplaceAll(a, "'", `'\''`) + "'"
			}
		}
		if err := ensureApproved(p, c); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "▶ %s: %s\n", p.Name, line)
		return passthrough(p.Path, line)
	}
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			os.Exit(max(1, exit.ExitCode()))
		}
		fmt.Fprintln(os.Stderr, "dev:", err)
		os.Exit(1)
	}
}
