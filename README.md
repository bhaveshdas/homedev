# homedev

One terminal dashboard and one command, `dev`, for every project on your machine.

It finds your projects, works out how to run each one, and shows what is running,
on which port, in which container and on which branch. No per-project setup.

**Status:** early. Developed on macOS; Linux is supported but less used.

## Install

Needs Go 1.26.4+ and `make`:

    git clone https://github.com/bhaveshdas/homedev && cd homedev && make install

This puts `homedev` in `~/.local/bin` and links `dev` to it, unless you already
have a `dev` command. Once a version is tagged, its release carries prebuilt archives: put the
`homedev` binary on your `PATH` and link `dev` to it.

Run `dev doctor` to check the tools it uses: `git`, `lsof` and `ps` are needed;
`docker`, `tmux`, `lazygit` and an editor are optional.

## Use

    dev                   dashboard (? shows the keys)
    dev help              every command
    dev up | down | logs  run a project in the background
    dev test | build | lint | install [project]
    dev ls | ports | ps | stale

## How commands are chosen

Highest first: `.homedev.yml`, then scripts you wrote (justfile, Makefile,
package.json), then language defaults, then Docker Compose.

    # .homedev.yml
    commands:
      start: docker compose up
      seed: ./scripts/seed.sh
    ports: [3000]

## Approvals

The first time you run a command in a project, `dev` shows it, along with the
scripts, makefiles or compose files behind it, and asks. Each command is approved
separately. Approvals lapse when a file that defines commands changes, and
nothing is recorded if a file changes while you are reading.

`git` is not run in a repository until you approve something in it, because a
repository's config can run programs. Until then you see the branch but no change
counts. `dev trust --git ~/code` allows git for the repositories already there.

**This is a guard against surprises, not a security boundary.** Approved code, and
the source files it calls, can do anything you can. A program that imitates a
terminal can answer the prompt, so don't rely on it to contain an agent.

## Failures and logs

A background run that exits stays listed with its exit code until you press `S`
or run `dev down`. On the Logs tab press `l`, then `j`/`k` to scroll, `/` to
search, `,`/`.` to switch logs and `y`/`Y` to copy.

## Ports and leftovers

Starting warns when a port the project is expected to use is taken. `dev stale`
(or `z`) lists servers and containers that are up in projects nobody has changed
for `stale_hours` (default 12).

## Notes, sessions, workspaces

    dev note [project] -- remember to rotate the key
    dev session [project]                tmux session for a project
    dev ws toggle work [project]         group projects
    dev up @work | down @work | session @work

## Agents and scripts

`dev ls|info|cmds|ports|stale --json` gives machine readable output, and
`dev agents` prints instructions to paste into `AGENTS.md` or `CLAUDE.md`.

## Files

| Path | Holds |
|---|---|
| `~/.config/homedev/config.yml` | `roots`, `depth`, `ignore`, `editor`, `git_ui`, `stale_hours` |
| `~/.config/homedev/workspaces.yml` | workspaces |
| `~/.local/share/homedev/` | notes and trust decisions |
| `~/.local/state/homedev/` | background process records and logs |

## License

MIT
