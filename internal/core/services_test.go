package core

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

func services2(t *testing.T) Project {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	d := tree(t, map[string]string{".git/HEAD": "",
		"frontend/package.json": `{"scripts":{"dev":"exit 1"}}`, "backend/package.json": `{"scripts":{"dev":"sleep 20"}}`})
	return Load(d)
}

func TestOneFailedServiceIsReported(t *testing.T) {
	p := services2(t)
	c, _ := p.Command("start")
	// Stand in for npm so the test needs no Node.
	for i := range p.Commands {
		switch p.Commands[i].Name {
		case "frontend:start":
			p.Commands[i].Run, p.Commands[i].Source = "exit 1", ""
		case "backend:start":
			p.Commands[i].Run, p.Commands[i].Source = "sleep 20", ""
		}
	}
	approve(t, p.Path, p.Commands...)
	started, err := StartCommand(p, c)
	defer Stop(p.Path)
	if err != nil || len(started) != 2 {
		t.Fatalf("started %d, %v", len(started), err)
	}
	time.Sleep(700 * time.Millisecond)
	var states []string
	for _, x := range AllProcs() {
		state := "running"
		if !x.Alive() {
			state = x.State()
		}
		states = append(states, x.Command+" "+state)
	}
	if got := strings.Join(states, ", "); got != "frontend:start failed, exit 1, backend:start running" {
		t.Error(got)
	}
	if len(Logs(p)) != 2 {
		t.Errorf("each service needs its own log: %v", Logs(p))
	}
}

func TestForegroundServicesExitStatus(t *testing.T) {
	err := exec.Command("/bin/sh", "-c", together([]string{"(exit 3)", "(true)"})).Run()
	if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 3 {
		t.Errorf("want exit 3, got %v", err)
	}
}

func TestSubfolderRunsBelongToTheirRepo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := tree(t, map[string]string{".git/HEAD": "", "web/x": "", "nested/.git/HEAD": ""})
	for _, d := range []string{root + "/web", root + "/nested"} {
		nap := Command{Name: "start", Run: "sleep 20"}
		approve(t, d, nap)
		if _, err := Start(d, nap); err != nil {
			t.Fatal(err)
		}
	}
	defer Stop(root + "/nested")
	if n := len(Logs(Project{Path: root})); n != 1 {
		t.Errorf("root should list the subfolder log, got %d", n)
	}
	if n, _ := Stop(root); n != 1 {
		t.Errorf("stopping the repo should stop web only, stopped %d", n)
	}
	if left := Procs(); len(left) != 1 || left[0].Dir != root+"/nested" {
		t.Errorf("nested repo must keep running: %v", left)
	}
}
