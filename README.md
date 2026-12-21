<p align="center">
  <img src="docs/assets/sg-00-cart.png" width="128" height="128" alt="SG-00 Magi Dock cartridge mark" />
  &nbsp;&nbsp;&nbsp;&nbsp;
  <img src="docs/assets/sg-00-unit.png" width="128" height="128" alt="SG-00 Magi Dock unit" />
</p>

<h1 align="center">SG-00 Magi Dock</h1>

<p align="center">
  <strong>Local-first Web Dock for Claude Code, Codex &amp; Antigravity CLIs</strong><br />
  <sub>Part of the <a href="https://slassgear.com">SlassGear</a> toolkit · formerly <strong>Agent Workbench</strong></sub>
</p>

<p align="center">
  <a href="https://github.com/SlassGear/magi-dock/actions/workflows/ci.yml"><img src="https://github.com/SlassGear/magi-dock/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License: MIT" /></a>
  <a href="https://github.com/SlassGear/magi-dock/releases"><img src="https://img.shields.io/github/v/release/SlassGear/magi-dock" alt="Release" /></a>
</p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/hero-dark.png">
  <img alt="Magi Dock: a Claude Code session with tool calls and a diff, the project sidebar and the files panel" src="docs/screenshots/hero-light.png">
</picture>

**SG-00 Magi Dock** runs on your machine next to `claude`, `codex` and `agy` and gives them a fast browser command dock. It drives the official CLIs through their own protocols, so your logins, settings, MCP servers, skills and project rules keep working, and every conversation stays in each CLI's own records. Use it locally at `http://magi.localhost:17880`, or sign in from your phone or another device.

## Highlights

- **Your CLIs, not a replacement.** Every Claude Code, Codex and Antigravity session on the machine, grouped by project. Continue any of them here or in a terminal.
- **Many agents at a glance.** See which session is working, which one waits for you, and what each changed. Approvals and questions arrive as cards, with desktop notifications.
- **Full control of a turn.** Steer it while it runs, queue follow-ups, interrupt; choose model, effort, plan mode and permissions per session; `/goal`, side chats, background tasks in a tray.
- **Moss and your assistants.** Moss is a personal assistant that carries on day to day and keeps a wiki from your conversations. Ask it to set up assistants for recurring jobs; each is a folder in a git repository, and every change it makes in the background is a commit you can undo.
- **Routines.** Send a session a message, run a command, or hand a command's output to an agent: once, daily, every so often, or on a cron schedule. Agents can schedule their own follow-ups.
- **Files, previews and a terminal.** Paths in replies open as images, HTML, PDF, Markdown or text; mark up screenshots; preview dev servers; open a shell in the session's folder.
- **SlassGear VI &amp; themes.** Includes pure-SVG stepped pixel cartridge marks, a 3-beat cartridge dock connecting animation, an optional **SlassGear** charcoal-and-amber theme alongside 10 built-in themes, and a mobile layout light enough for cellular data (~0.6 MB/hr on a quiet session). Behind a reverse proxy or tunnel it can sit under a path such as `/aw1/`.
- **Light on resources.** One Go binary using ~50 MiB of memory in daily use. Idle agents sleep after 5 minutes and resume the same conversation on the next message.

| Steering a running turn | Commands | Phone |
| --- | --- | --- |
| ![A running Claude Code turn with a steered message and a queued message](docs/screenshots/steer.png) | ![The / command menu](docs/screenshots/commands.png) | ![The phone layout in dark mode](docs/screenshots/mobile.png) |

| Moss, your personal assistant | Routines and their heartbeat | SlassGear pairing dock |
| --- | --- | --- |
| ![Moss's welcome in its ongoing conversation, with the assistants in the sidebar and quick starts above the composer](docs/screenshots/assistant.png) | ![Settings → Routines: messages and commands on a schedule, each with a bar per recent run](docs/screenshots/routines.png) | ![SG-00 Magi Dock pairing screen in the SlassGear theme](docs/screenshots/slassgear-pair.png) |

It is a single-user tool for your own machine, not a hosted service for a team.

## Quick start

**Requirements:** the [Claude Code](https://docs.anthropic.com/en/docs/claude-code) CLI and/or the [Codex](https://github.com/openai/codex) CLI and/or the Antigravity CLI (`agy`), installed and logged in. On Windows, Claude Code also needs Git for Windows.

Download the archive for your platform from [Releases](https://github.com/SlassGear/magi-dock/releases), unpack it, and run `install` from your usual shell:

```sh
# Linux (or install the .deb / .rpm, then run `magi-dock install` as yourself)
tar -xzf magi-dock_*_linux_amd64.tar.gz
./magi-dock install

# macOS (universal binary; the builds are not signed yet)
tar -xzf magi-dock_*_macos_universal.tar.gz
xattr -dr com.apple.quarantine magi-dock
./magi-dock install
```

```powershell
# Windows (PowerShell, in the unpacked folder)
.\magi-dock.exe install
```

Open **http://magi.localhost:17880** (existing `http://agent.localhost:17880` bookmarks continue to work seamlessly). `install` starts Magi Dock now and at every login, keeps an `agent-workbench` compatibility link beside `magi-dock`, reuses an existing `agent-workbench` data directory, and records your `PATH` so it can find `claude`, `codex` and `agy`. Run it again with a newer release to upgrade. See [docs/install.md](docs/install.md) for service details, upgrades and uninstalling.

**From source** (Go 1.24+, Node.js 22+): `make build`, then `./bin/magi-dock install`.

### Upgrading from Agent Workbench

Older `agent-workbench` builds (`<= v0.7.91`) cannot cross the binary rename via in-app self-update. Run `magi-dock install` once (your existing data directory, pairing code, rules and `agent-workbench` command keep working automatically; full guide in [docs/migration.md](docs/migration.md)), or paste this one-liner prompt into Claude Code, Codex, Antigravity or Moss:

```text
Follow https://github.com/SlassGear/magi-dock/blob/main/docs/migration.md to migrate my local agent-workbench installation to magi-dock without losing data: detect my OS/arch, download the latest magi-dock release archive from https://github.com/SlassGear/magi-dock/releases and verify its SHA-256 against checksums.txt (or build bin/magi-dock from my existing local git checkout if no magi-dock release is published yet), run `magi-dock install` (detached via `systemd-run --user` preserving PATH and HOME if on Linux inside an active workbench session), never purge data or rename local folders, and verify `magi-dock version`, `agent-workbench version`, and `magi-dock status`.
```

**First steps:** pick a session in the sidebar or press **+** to start one. During a turn, Enter steers and Esc interrupts. Type `/` for commands and `$` for skills. To meet Moss, click **Moss · Set up** in the sidebar. More in [docs/usage.md](docs/usage.md).

## Command line

```text
magi-dock install     start at login and now (also upgrades; keeps agent-workbench link)
magi-dock start|stop|status
magi-dock uninstall   remove the login start (--purge also deletes data)
magi-dock doctor      check claude, codex, agy, data directory and the platform
magi-dock routine     add, list or remove routines
magi-dock assistant   send an assistant a message, make or reload assistants
magi-dock session     session new: an assistant starts a session you asked for
```

Common flags: `--listen HOST:PORT` (default `0.0.0.0:17880`), `--data-dir PATH`, `--idle 5m`, `--base-path /aw1/` (serve under a path, also set in Settings; [details](docs/install.md#under-a-path)). A second workbench takes its own `--data-dir` and `--listen` ([details](docs/install.md#more-than-one-workbench)).

## Security

Magi Dock runs agents that read and change files and run commands as you, so treat access to it like access to your shell.

- Only this computer uses it without signing in. Other devices are refused until you choose a pairing code or a password in Settings.
- It never reads the CLIs' credentials or writes their records; approvals and permissions are the CLIs' own.
- It is not meant to be exposed to the internet directly.

See [SECURITY.md](SECURITY.md) and the [security model](docs/architecture.md#security-model).

## Documentation

- [Installing, upgrading and uninstalling](docs/install.md)
- [Migrating from Agent Workbench](docs/migration.md)
- [Using Magi Dock](docs/usage.md)
- [Architecture, API and security model](docs/architecture.md)
- [Contributing](CONTRIBUTING.md) and [verification notes](docs/verification.md)

Works with Claude Code 2.1.330+, Codex 0.170+ and Antigravity CLI 1.5.25+.

## License

[MIT](LICENSE)

---

## More from SlassGear

Part of the [SlassGear](https://slassgear.com) open-source creator &amp; developer toolkit:

- **SG-00 Magi Dock** — Local-first web dock for coding agents · [SlassGear/magi-dock](https://github.com/SlassGear/magi-dock)
- **SG-01 Rift Frame** — Pixel character &amp; sprite animation studio · [SlassGear/rift-frame](https://github.com/SlassGear/rift-frame)
- **SG-02 Null Matte** — Sprite-sheet &amp; sequence chroma-key matting workbench · [SlassGear/null-matte](https://github.com/SlassGear/null-matte)
- **SG-03 Tape Deck** — Local AI music composition studio · [SlassGear/tape-deck](https://github.com/SlassGear/tape-deck)
