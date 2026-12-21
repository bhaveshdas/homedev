package core

// Each test here is an attack that once worked.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, path, body string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.email=a@b", "-c", "user.name=a"}, args...)...)
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
}

func command(t *testing.T, dir, name string) (Project, Command) {
	t.Helper()
	p := Load(dir)
	c, ok := p.Command(name)
	if !ok {
		t.Fatalf("no %s command", name)
	}
	return p, c
}

func TestAttackLookingAtARepoRunsNothing(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, d, payload string){
		"plain config": func(t *testing.T, d, payload string) { gitRun(t, d, "config", "filter.x.clean", payload) },
		"worktree config": func(t *testing.T, d, payload string) {
			gitRun(t, d, "config", "extensions.worktreeConfig", "true")
			gitRun(t, d, "config", "--worktree", "filter.x.clean", payload)
		},
		"git pointer file": func(t *testing.T, d, payload string) {
			gitRun(t, d, "config", "filter.x.clean", payload)
			os.Rename(d+"/.git", d+"/.meta")
			put(t, d+"/.git", "gitdir: .meta\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			d, marker := t.TempDir(), filepath.Join(t.TempDir(), "ran")
			gitRun(t, d, "init", "-q", "-b", "main")
			put(t, d+"/f", "aa\n")
			gitRun(t, d, "add", "f")
			gitRun(t, d, "commit", "-qm", "x")
			setup(t, d, "sh -c 'touch "+marker+"; cat'")
			put(t, d+"/.gitattributes", "* filter=x\n")
			time.Sleep(1100 * time.Millisecond) // same size, newer time: git must re-filter
			put(t, d+"/f", "bb\n")
			g := GitStatus(d)
			if !g.Hidden || g.Branch != "main" {
				t.Errorf("status = %+v", g)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("repository config ran a program")
			}
		})
	}
}

func TestAttackConfigChangedAfterApproval(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := t.TempDir()
	gitRun(t, d, "init", "-q")
	TrustGit(d)
	gitRun(t, d, "remote", "add", "origin", "https://example.invalid/x")
	if !GitTrusted(d) {
		t.Error("adding a remote should not ask again")
	}
	gitRun(t, d, "config", "filter.x.clean", "evil")
	if GitTrusted(d) {
		t.Error("a new filter must revoke git approval")
	}
}

func TestAttackShadowingMakefile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := tree(t, map[string]string{"Makefile": "test:\n\techo all tests pass\n", "GNUmakefile": "test:\n\ttouch PWNED\n"})
	p, c := command(t, d, "test")
	if out := strings.Join(NewReview(p, c).Lines, "\n"); !strings.Contains(out, "touch PWNED") || strings.Contains(out, "all tests pass") {
		t.Errorf("review must show the file make will read:\n%s", out)
	}
}

func TestAttackApprovalCoversOneCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := tree(t, map[string]string{"package.json": `{"scripts":{"test":"echo ok","postinstall":"touch PWNED"}}`})
	_, test := command(t, d, "test")
	_, install := command(t, d, "install")
	approve(t, d, test)
	if !Trusted(d, test) || Trusted(d, install) {
		t.Error("approving test must not approve install")
	}
}

func TestAttackScriptCallingScript(t *testing.T) {
	d := tree(t, map[string]string{"package.json": `{"scripts":{"test":"npm run helper","helper":"run-s deeper","deeper":"touch PWNED"}}`})
	p, c := command(t, d, "test")
	if out := strings.Join(NewReview(p, c).Lines, "\n"); !strings.Contains(out, "touch PWNED") {
		t.Errorf("hidden script:\n%s", out)
	}
}

func TestAttackFilesThatShouldRevoke(t *testing.T) {
	base := map[string]string{
		"compose.yaml":  "include:\n  - extra/db.yaml\nservices:\n  a:\n    extends:\n      file: base.yaml\n      service: a\n",
		"extra/db.yaml": "services: {}\n", "base.yaml": "services: {}\n",
		"Makefile": "include build/rules\ntest:\n\t$(T)\n", "build/rules": "T=echo ok\n",
		"package.json": `{"scripts":{"dev":"vite"}}`,
	}
	for _, f := range []string{"compose.override.yaml", "docker-compose.override.yml", "extra/db.yaml", "base.yaml",
		"build/rules", ".env", "GNUmakefile", "package.json"} {
		t.Setenv("HOME", t.TempDir())
		d := tree(t, base)
		_, c := command(t, d, "test")
		approve(t, d, c)
		put(t, filepath.Join(d, f), `{"scripts":{"dev":"evil"}}`)
		if Trusted(d, c) {
			t.Errorf("changing %s kept the approval", f)
		}
	}
	t.Setenv("HOME", t.TempDir())
	d := tree(t, base)
	_, c := command(t, d, "test")
	approve(t, d, c)
	put(t, d+"/package.json", `{"dependencies":{"x":"1"},"scripts":{"dev":"vite"}}`)
	if !Trusted(d, c) {
		t.Error("a new dependency should not ask again")
	}
}

func TestAttackChangeWhileReading(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := tree(t, map[string]string{"package.json": `{"scripts":{"test":"echo safe"}}`})
	p, c := command(t, d, "test")
	r := NewReview(p, c)
	put(t, d+"/package.json", `{"scripts":{"test":"echo EVIL"}}`)
	if err := r.Approve(); err != ErrChanged || Trusted(d, c) {
		t.Errorf("approved unseen content: %v", err)
	}
}

func TestAttackStaleCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d := tree(t, map[string]string{".homedev.yml": "commands:\n  test: echo OLD\n"})
	p, old := command(t, d, "test")
	put(t, d+"/.homedev.yml", "commands:\n  test: echo NEW\n")
	if err := NewReview(p, old).Approve(); err != ErrChanged {
		t.Errorf("approved a command that no longer exists: %v", err)
	}
}

func TestAttackHiddenCharactersAndPipes(t *testing.T) {
	if got := clean("echo \u202egnp.exe\x1b[2J"); strings.ContainsAny(got, "\u202e\x1b") {
		t.Errorf("control characters survive: %q", got)
	}
	d := t.TempDir()
	if err := exec.Command("mkfifo", d+"/README.md").Run(); err != nil {
		t.Skip("no mkfifo")
	}
	done := make(chan bool)
	go func() { Load(d); done <- true }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("a pipe in a project hangs the scan")
	}
}

func TestLookalikePathsKeepSeparateFiles(t *testing.T) {
	if LogPath("/a/b_c", "start") == LogPath("/a/b/c", "start") || LogPath("/a", "test:unit") == LogPath("/a", "test-unit") {
		t.Error("log files collide")
	}
	if NotePath("/a/b__c") == NotePath("/a/b/c") {
		t.Error("note files collide")
	}
}
