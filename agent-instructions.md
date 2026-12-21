## Local dev environment (`dev`)

Before starting, testing or building anything, check what is already there:

- `dev info --json`   this project's commands, running servers, expected ports, port conflicts, notes
- `dev ls --json`     every local project and whether it is running
- `dev ports --json`  which project and process holds each port

Run things through `dev` so the user can see them:

- `dev install`, `dev test`, `dev build`, `dev lint`
- If `dev` says a command is not approved, ask the user to run `dev trust` there. Do not answer the prompt yourself or run the command another way.
- `dev up` starts the dev server in the background; `dev logs` reads it; `dev down` stops it
- Do not start a second copy of a server that `dev info --json` shows as listening.
- Stop what you started when you are done. Do not kill other projects' processes.
