# lazydev

One terminal dashboard and one command (`dev`) for every local project.

## Build

    go build -o lazydev . && ln -sfn "$PWD/lazydev" ~/.local/bin/dev

## Use

    dev                  dashboard (press ? for keys)
    dev start|test|build|lint|install [project]
    dev up|down|logs [project]
    dev ls | ports | cmds | info
    dev test api -- -run Foo

## How commands are chosen

Highest first: `.lazydev.yml`, then scripts you wrote (justfile, Makefile,
package.json), then language defaults, then Docker Compose.

    # .lazydev.yml
    commands:
      start: docker compose up
      seed: ./scripts/seed.sh

## Config: ~/.config/lazydev/config.yml

`roots`, `depth`, `ignore`, `editor`, `git_ui`.

## State

Background processes and logs live in `~/.local/state/lazydev`.
They keep running after the dashboard closes; `dev down` stops them.

## Notes, sessions, workspaces

    dev note [project] -- remember to rotate the key
    dev session [project]          tmux session, resumes where you left it
    dev ws toggle work [project]   group projects
    dev up @work | dev down @work | dev session @work

Notes are stored in `~/.local/share/lazydev/notes`, never in your repos.

## Leftovers, port clashes, agents

`dev stale` (or `z`) lists servers and containers that have been up, in projects
unchanged, for `stale_hours` (default 12). Starting warns when a port the project
is expected to use is taken; set `ports: [3000]` in `.lazydev.yml` to be exact.

`dev ls|info|ports|stale --json` is for scripts and agents. `dev agents` prints
instructions to paste into AGENTS.md or CLAUDE.md.

## Trust

The first time you run anything in a project, `dev` shows what will run and asks.
It asks again when a file that defines commands changes (for `package.json`, only
its scripts). Scripts and agents cannot answer the prompt; run `dev trust`
yourself. Trust covers the command definitions, not the code they execute, and
is not a sandbox.

## Failures and logs

A background run that exits stays listed with its exit code until you press `S`
(or `dev down`). `dev ps` lists runs. `dev up` reports a crash that happens in the
first 1.5 seconds. On the Logs tab press `l`, then `j`/`k` to scroll, `/` to
search, `,`/`.` to switch logs, `y`/`Y` to copy.
