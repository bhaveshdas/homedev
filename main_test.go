package main

import "testing"

// Flags without a command once crashed with a slice out of range.
func TestFlagsWithoutACommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // scan an empty home, not the real one
	for _, args := range [][]string{{"--json"}, {"--json", "--json"}, {"--json", "--", "x"}} {
		if err := run(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
}
