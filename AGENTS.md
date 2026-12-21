# Working on homedev

For agents and people changing this repository. To *use* `dev` from another
project, see `agent-instructions.md` (printed by `dev agents`).

homedev is a Go terminal dashboard and CLI (`dev`) for the projects on a
machine. It targets macOS and Linux; Windows does not build.

## Commands

    make build                  # ./homedev
    make test                   # go vet and go test
    GOOS=linux go vet ./...     # catch Linux-only build breaks from macOS
    gofmt -l .                  # must print nothing; CI checks it

`make install` writes to `~/.local/bin`, and `make dist` builds release
archives. Don't run `make install` just to test a change.

## Layout

| Path | Holds |
|---|---|
| `main.go` | CLI verbs, approval prompt |
| `internal/core/` | everything that touches the system; no UI code |
| `internal/core/project.go`, `commands.go` | discovery and command resolution |
| `internal/core/trust.go`, `files.go` | approvals and safe file reading |
| `internal/core/system.go`, `services.go` | processes, ports, Docker, git |
| `internal/core/ports.go`, `stale.go` | port clashes and leftovers |
| `internal/ui/` | Bubble Tea dashboard |

The CLI and the dashboard must behave the same, so put behavior in `core`.

## Safety rules

This tool scans folders it did not create, including downloads. Keep these true:

- **Scanning runs nothing from a project.** Discovery only reads files. `git`
  runs only in approved repositories, because repository config can run programs.
- **Read project files with `read()`**, which refuses pipes and devices and caps
  the size.
- **Every path that executes project code checks `Trusted`** for that exact
  command, and shows it first with `NewReview`.
- **The review must show what will really run.** If you teach `commands.go` a
  new tool or file, add its files to `definitions` and `explain` in `trust.go`.
- **Text from files, logs or processes is sanitised** before it is printed.
- **Destructive actions ask first** (stop, kill, prune, compose down, push).
  Before signalling a process, check it is still the one that was shown.

Approval is a guard against surprises, not a sandbox. Don't describe it as more.

## Testing

- Point `HOME` at a temporary directory (`t.Setenv("HOME", t.TempDir())`) so
  tests never read or write real projects, approvals or notes.
- A security or process bug gets a regression test that fails without the fix.
  See `internal/core/attacks_test.go`. Use marker files as harmless payloads.
- To try the dashboard, run it in `tmux` against a throwaway `HOME`.
- Don't use `rm -rf` or `tmux kill-server` to clean up. Use fresh temporary
  directories and close only the sessions you created.
- Don't run prune, stop or kill actions against the real machine.

## Changes

Work on a branch and open a pull request. Don't push to `main`.
