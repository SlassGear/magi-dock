# Contributing

Thanks for helping. Bug reports, fixes and focused improvements are welcome; for larger changes, open an issue first so we can agree on the approach.

## Setup

You need Go 1.24+, Node.js 22+, and the `claude` and/or `codex` CLIs logged in if you want to try real sessions.

```sh
make build                      # web app (npm ci && npm run build) + bin/magi-dock
./bin/magi-dock doctor
```

Layout:

- `cmd/magi-dock`: the command line (`start`, `stop`, `install`, …) and per-OS service code.
- `internal/workbench`: the server: engines, native catalog, store, HTTP, previews.
- `web/`: the React + Vite interface, embedded into the binary from `web/dist`.
- `packaging/`, `.goreleaser.yaml`, `.github/workflows/`: releases and CI.

## Running a development instance

Keep your everyday workbench untouched by running a second one in the foreground with its own port and data directory:

```sh
./bin/magi-dock serve --listen 127.0.0.1:17890 --data-dir /tmp/aw-dev
```

It reads the same `~/.claude` and `~/.codex` records, so test in a scratch project directory. The interface is embedded at build time: after changing `web/`, run `make build` (or `npm run build` in `web/` and `go build -o bin/magi-dock ./cmd/magi-dock`) and restart `serve`; open pages offer to reload when the build changes. Once the service is installed, `./bin/magi-dock start` starts the installed binary, not your fresh build; use `serve` to try a build.

If a test instance works on a copy of a real repository (your assistants folder or a project), remove the copy's remotes right after copying (`git remote remove origin`, or point it at a local bare repository), and stop the instance before reusing the copy: the workbench pushes assistant commits to `origin` on its own (see [Backup to GitHub](docs/usage.md)), so test commits would land in the real remote.

## Updating the workbench you are working in

If you work from a session that runs inside the workbench you are about to replace, `install` restarts the service and ends that session with it: anything after it may never run, and a broken build leaves the session unable to come back.

- Finish everything else first: commits, pushes, releases and your report.
- Run the tests and `make build` separately and check they pass.
- Make the install the single last command, in its own transient unit so the restart can't kill it. `setsid` and `nohup` stay in the session's cgroup and die with it:

  ```sh
  systemd-run --user --unit aw-install --collect --setenv=PATH="$PATH" --setenv=HOME="$HOME" \
    sh -c './bin/magi-dock install > /dev/shm/aw-install.log 2>&1'
  ```

  Pass `PATH`: `install` records the caller's `PATH` for the service (see [docs/install.md](docs/install.md)), and the systemd user `PATH` usually lacks the directories where `claude` and `codex` live.
- Afterwards check `magi-dock status` and that `curl -H "Origin: http://127.0.0.1:17880" http://127.0.0.1:17880/api/agents/setup` finds both programs.

## Tests

```sh
go test -race ./...
GOOS=windows go vet ./... && GOOS=darwin go vet ./...
cd web && npm test && npm run typecheck && npm run format:check
```

- Go tests sit next to the code (`*_test.go`). Engines are faked in process; `internal/workbench/testdata/fakeagent` is a small program for process-level tests that run on every OS.
- Web tests use Vitest (`*.test.ts`) and cover pure logic (the transcript reducer, sidebar model, command routing, …).
- CI runs on Linux for every push; macOS and Windows run for releases and on manual dispatch.
- Browser tests and screenshot scripts run headless (Playwright's default; never pass `--headed`), so nothing opens on the desktop of someone using the same machine.

Optional acceptance scripts in `scripts/` use real agents or the real service:

- `scripts/native-roundtrip.py` creates dedicated test sessions with your logged-in CLIs (small real usage).
- `scripts/smoke.py --inference` runs it.
- `scripts/lifecycle.py` **stops and replaces your own `magi-dock.service`**; end your sessions first.

[docs/verification.md](docs/verification.md) records how each feature was verified.

## Documentation

Each fact lives in the one document that owns it; another document links to it rather than repeating it.

| Document | Owns |
| --- | --- |
| [README.md](README.md) | What Magi Dock is, a quick install, upgrade prompt, and the index of documents |
| [docs/install.md](docs/install.md) | Installing, the service, upgrading and uninstalling |
| [docs/migration.md](docs/migration.md) | One-time migration from Agent Workbench (`<= v0.7.91`) to Magi Dock |
| [docs/usage.md](docs/usage.md) | What the user sees and can do, and its limits |
| [docs/architecture.md](docs/architecture.md) | How it is built: processes, records, store, API, security, and each feature's mechanism |
| [docs/verification.md](docs/verification.md) | How each feature was verified |

- Update the owning document in the PR that changes the behaviour.
- Don't add ADRs or design documents. The plan and the reasons go in the PR and its issue; git keeps the history.
- Code comments point at the owning section (`docs/architecture.md#…`), when they point anywhere.
- A build, a test run or a simulation does not establish acceptance on a real device.

## Style

- Go: `gofmt`; short, domain-named packages.
- TypeScript/React: Prettier (`npm run format`); components in PascalCase.
- Colors: use the tokens in `web/src/style.css`. A new color token needs a value in every theme in `web/src/themes.css`; `themes.test.ts` checks that, and the contrast of each theme.
- Browser memory: caches and heavy objects belong to the view that made them (for example one session's transcript) and are released when the user leaves it. No module-level caches that grow with use; bound each cache, clear it on theme or session change, disconnect listeners and observers on unmount, and cancel pending async work. Check new caches with a forced-GC heap snapshot over repeated open/leave cycles. The page follows the same rule as the server: nothing grows with uptime (see [docs/architecture.md](docs/architecture.md)).
- Comments explain why, in plain English.
- Commits: short imperative subjects in Conventional Commits style (`feat: …`, `fix: …`, `docs: …`), with a body when the reason isn't obvious.
- Pull requests: describe the change, list the commands you ran to verify it, and include screenshots for visible changes (light and dark, and a phone width if the layout changes).

## Screenshots

The images in `docs/screenshots/` come from a demo project (`/dev/shm/aw-demo/acme-shop`; a project under `/tmp` would be listed as temporary, not under Projects) with a placeholder git author, and sessions created only for them, on a development instance, captured with Playwright at 1440×900 (390×844 at 2× for the phone). The sidebar search is set to the project's folder (`aw-demo`), so only its sessions show. Before saving, check that the page text shows nothing from your own machine: user names, home paths, host names, addresses, other projects, your own skills and commands. Delete the sessions afterwards.

## Releases

- `make dist` builds every archive, the `.deb` and `.rpm` packages and `checksums.txt` into `dist/` (a snapshot; needs Go and Node.js).
- To release, push a tag `vX.Y.Z` on `main`: the release workflow runs the tests once on Linux, macOS and Windows, and only when all pass does GoReleaser publish the GitHub release. That run is the check: don't dispatch CI on every platform or repeat the full suite before tagging. If it fails, nothing is published; deal with the failure then.
- `make release-check` validates the GoReleaser configuration.
- CI on `main` runs only on Linux, so while writing the change, mind what only macOS and Windows catch: file names that differ only by case, paths compared through `/var` → `/private/var` and Windows short names, and templates with CRLF line endings (`.gitattributes` keeps LF). A CI-like local run keeps your own tools off `PATH`: `env -i PATH=/usr/bin:/bin HOME=<scratch dir outside /tmp> GOCACHE=… GOMODCACHE=… $(command -v go) test ./...`, with test servers run outside the repository.
- Wait for one release workflow to finish before pushing the next tag. Release notes are GoReleaser's changelog; add highlights at the top with `gh release edit --notes-file`. Move a tag whose release never published only with the maintainer's OK.
- Releasing does not install. Installing restarts the service and ends every running session, so leave updating to whoever runs that workbench unless they ask; then follow [Updating the workbench you are working in](#updating-the-workbench-you-are-working-in).
