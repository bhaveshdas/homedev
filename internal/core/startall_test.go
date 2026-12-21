package core

import (
	"strings"
	"testing"
)

func TestWorkspaceStartReportsFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	project := func(script string) string {
		return tree(t, map[string]string{".homedev.yml": "commands:\n  start: " + script + "\n"})
	}
	good, crash, none, unapproved := project("sleep 20"), project("exit 1"), tree(t, map[string]string{"x": ""}), project("sleep 20")
	for _, d := range []string{good, crash} {
		c, _ := Load(d).Command("start")
		approve(t, d, c)
	}
	defer Stop(good)

	if _, err := StartAll([]string{good}); err != nil {
		t.Fatalf("healthy workspace: %v", err)
	}
	if report, err := StartAll([]string{good}); err != nil {
		t.Errorf("starting twice is not a failure: %v %v", err, report)
	}
	for name, dir := range map[string]string{"crash": crash, "no start command": none, "not approved": unapproved} {
		report, err := StartAll([]string{good, dir})
		if err == nil || err.Error() != "1 of 2 projects did not start" {
			t.Errorf("%s: err = %v, report %v", name, err, report)
		}
		if strings.Contains(report[0], "already running") {
			t.Errorf("%s: failures should be listed first: %v", name, report)
		}
	}
}
