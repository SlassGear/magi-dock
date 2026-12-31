<p align="center">
  <img src="docs/assets/sg-00-cart.png" width="128" height="128" alt="SG-00 Magi Dock cartridge mark" />
  &nbsp;&nbsp;&nbsp;&nbsp;
  <img src="docs/assets/sg-00-unit.png" width="128" height="128" alt="SG-00 Magi Dock unit" />
</p>

<h1 align="center">SG-00 Magi Dock</h1>

<p align="center">
  <strong>Local-first Web Dock for Claude Code, Codex, Antigravity &amp; DeepSeek Harness CLIs</strong><br />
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

**SG-00 Magi Dock** runs on your machine next to `claude`, `codex`, `agy` and `dsh` and gives them a fast browser command dock. It drives the official CLIs through their own protocols, so your logins, settings, MCP servers, skills and project rules keep working, and every conversation stays in each CLI's own records. Use it locally at `http://magi.localhost:17880`, or sign in from your phone or another device.

## Highlights

- **Your CLIs, not a replacement.** Every Claude Code, Codex, Antigravity and DeepSeek Harness session on the machine, grouped by project. Continue any of them here or in a terminal.
- **Many agents at a glance.** See which session is working, which one waits for you, and what each changed. Approvals and questions arrive as cards, with desktop notifications.
- **Full control of a turn.** Steer it while it runs, queue follow-ups, interrupt; choose model, effort, plan mode and permissions per session; `/goal`, side chats, background tasks in a tray.
- **Moss and your assistants.** Moss is a personal assistant that carries on day to day and keeps a wiki from your conversations. Its conversation shows what you asked and what it answered, with the work in between folded. Ask it to set up assistants for recurring jobs; each is a folder in a git repository, and every change it makes in the background is a commit you can undo.
- **Knowledge you can browse.** The wiki Moss keeps opens at the top of the sidebar: read its pages, follow links and backlinks, search titles and text, or see it all as a graph. It is read-only; ask Moss to change a page.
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

| Your wiki, with backlinks and an outline | The wiki as a graph |
| --- | --- |
| ![A wiki page with the page list, the pages that link to it, its outline and its neighbours](docs/screenshots/wiki.png) | ![Every page of the wiki and its links, colored by group](docs/screenshots/wiki-graph.png) |

It is a single-user tool for your own machine, not a hosted service for a team.

## Quick start

**Requirements:** the [Claude Code](https://docs.anthropic.com/en/docs/claude-code) CLI and/or the [Codex](https://github.com/openai/codex) CLI and/or the Antigravity CLI (`agy`) and/or DeepSeek Harness (`dsh`), installed and logged in. On Windows, Claude Code also needs Git for Windows.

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

Open **http://magi.localhost:17880**. `install` starts Magi Dock now and at every login, moves an Agent Workbench install over ([docs/migration.md](docs/migration.md)), and records your `PATH` so it can find `claude`, `codex`, `agy` and `dsh`. To upgrade later, run `magi-dock update`; it restarts Magi Dock and ends running sessions. See [docs/install.md](docs/install.md) for service details, upgrades and uninstalling.

**From source** (Go 1.24+, Node.js 22+): `make build`, then `./bin/magi-dock install`.

### Upgrading from Agent Workbench

Agent Workbench (`agent-workbench`, `<= v0.7.91`) cannot update itself across the rename. Run `magi-dock install` once: it stops Agent Workbench, moves its data folder to Magi Dock's and removes the old program, so nothing named `agent-workbench` is left ([docs/migration.md](docs/migration.md) says what you update yourself). Or paste this prompt into Claude Code, Codex or Antigravity:

```text
Follow https://github.com/SlassGear/magi-dock/blob/main/docs/migration.md to move my Agent Workbench install to Magi Dock: detect my OS and architecture, download the latest release archive from https://github.com/SlassGear/magi-dock/releases and check its SHA-256 against checksums.txt, run `magi-dock install` (on Linux inside an Agent Workbench session, detached with `systemd-run --user`, passing PATH and HOME), check the result as the guide's "Check the move" says, then list what still names agent-workbench, AGENT_WORKBENCH_ or agent.localhost and update it with me.
```

**First steps:** pick a session in the sidebar or press **+** to start one. During a turn, Enter steers and Esc interrupts. Type `/` for commands and `$` for skills. To meet Moss, click **Moss · Set up** in the sidebar; the wiki under **Knowledge** needs it. More in [docs/usage.md](docs/usage.md).

## Command line

```text
magi-dock install     start at login and now (also upgrades, and moves Agent Workbench over)
magi-dock update      install the newest release and restart (--to vX.Y.Z for another)
magi-dock start|stop|status
magi-dock uninstall   remove the login start (--purge also deletes data)
magi-dock doctor      check claude, codex, agy, dsh, data directory and the platform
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

Works with Claude Code 2.1.330+, Codex 0.170+, Antigravity CLI 1.5.25+ and DeepSeek Harness 0.3 (0.3.0-rc.4+).

## License

The code is under [MIT](LICENSE). The SlassGear names, logos, animations and machine
artwork are not; they are under [LICENSE-VI.md](LICENSE-VI.md).

---

## More from SlassGear

Part of the [SlassGear](https://slassgear.com) open-source creator &amp; developer toolkit:

- **SG-00 Magi Dock** — Local-first web dock for coding agents · [SlassGear/magi-dock](https://github.com/SlassGear/magi-dock)
- **SG-01 Rift Frame** — Pixel character &amp; sprite animation studio · [SlassGear/rift-frame](https://github.com/SlassGear/rift-frame)
- **SG-02 Null Matte** — Sprite-sheet &amp; sequence chroma-key matting workbench · [SlassGear/null-matte](https://github.com/SlassGear/null-matte)
- **SG-03 Tape Deck** — Local AI music composition studio · [SlassGear/tape-deck](https://github.com/SlassGear/tape-deck)
