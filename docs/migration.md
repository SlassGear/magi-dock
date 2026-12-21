# Migrating from Agent Workbench to SG-00 Magi Dock

**Agent Workbench** (`agent-workbench`) is now **SG-00 Magi Dock** (`magi-dock`), part of the [SlassGear](https://slassgear.com) toolkit. Its repositories moved:

- App: [SlassGear/magi-dock](https://github.com/SlassGear/magi-dock) (was `winkidney/agent-workbench`)
- Default assistant catalog: [SlassGear/magi-dock-assistants](https://github.com/SlassGear/magi-dock-assistants) (was `winkidney/agent-workbench-assistants`)

Agent Workbench (`<= v0.7.91`) cannot update itself across the rename: its update looks for `agent-workbench` archives. Run `magi-dock install` **once**. It moves the install over to the new name and removes what Agent Workbench installed; after that, `magi-dock update` and **Settings → About** update as before.

## What `magi-dock install` does

1. **Stops Agent Workbench** and removes its login start: `agent-workbench.service` on Linux, `local.agent-workbench.plist` on macOS, the `agent-workbench` value under `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` on Windows. Its sessions end, as at any install.
2. **Moves the data folder** to Magi Dock's, whole: sessions, settings, pairing code, password, uploads and catalogs come along, and nothing is deleted.

   | | From | To |
   | --- | --- | --- |
   | Linux | `~/.local/state/agent-workbench` | `~/.local/state/magi-dock` |
   | macOS | `~/Library/Application Support/agent-workbench` | `~/Library/Application Support/magi-dock` |
   | Windows | `%LOCALAPPDATA%\agent-workbench` | `%LOCALAPPDATA%\magi-dock` |

   Where the login start cannot be set up (Linux without a systemd user manager), install changes nothing. When a `magi-dock` folder already exists, install still stops Agent Workbench and removes its login start, but keeps both folders, moves nothing and says so: move what you need yourself. If a process still runs from the old folder once Agent Workbench is stopped, install stops there and says so: stop it, then run install again. If the move itself fails (on Windows, a file another program holds open), Agent Workbench stays stopped, without its login start, and nothing is deleted: run install again.

   Until the move, `magi-dock start`, `serve` and `update` refuse to run, so they never begin an empty Magi Dock beside your data.
3. **Removes the old program:** `~/.local/bin/agent-workbench` and `agent-workbench.previous` on Linux and macOS; `%LOCALAPPDATA%\Programs\agent-workbench` on Windows. While an extra instance still starts with it (below), it stays and install says which. The `.deb` and `.rpm` packages of `magi-dock` replace the `agent-workbench` package.
4. **Installs and starts Magi Dock** under its own name: `magi-dock.service`, `local.magi-dock.plist`, the `magi-dock` Run value.

At its first start Magi Dock also rewrites what Agent Workbench marked as its own in your files: the block in the repository of assistants' `shared/agents/AGENTS.md` (and its copy in `~/.agents/AGENTS.md`), the secret-check `pre-commit` hook, and its lines in `.git/info/exclude`.

### Extra instances

An instance with its own `--data-dir` keeps that folder: it is yours and install does not move it. Run `magi-dock install --data-dir <folder>` once for each; its `agent-workbench-<port>` login start becomes `magi-dock-<port>`, with the address it had. Until then, `magi-dock status`, `stop` and `uninstall --data-dir <folder>` find it by its old name. When the last one has moved, install removes the old program. To rename the folder too, stop the instance, rename it, then run install with the new `--data-dir`. The old default folder, kept beside a `magi-dock` one, can run the same way as an extra instance, under `magi-dock-<port>`.

## What you update yourself

Nothing answers to the old names any more:

- **The command:** `agent-workbench` is gone; use `magi-dock`.
- **Session variables:** sessions get `MAGI_DOCK_BIN`, `MAGI_DOCK_DATA_DIR`, `MAGI_DOCK_SESSION` and `MAGI_DOCK_MAILBOX` only, not the `AGENT_WORKBENCH_*` names.
- **The address:** open `http://magi.localhost:17880`. `agent.localhost` is no longer Magi Dock's own: previews on `p-*.agent.localhost` and tunnels or proxies that send that name stop working (on this computer it still opens, as any `*.localhost` name does). Browser-only settings (theme, panel widths) belong to the address, so pick them once more at the new one. Sessions, routines, assistants and pairings are on the server and stay.
- **The password prompt:** it now says Magi Dock, so a browser that saved the password asks for it once more. Devices paired with the code stay signed in.
- **What names the old ones:** scripts, assistant rules, shell profiles, Claude Code or Codex settings, and bookmarks that name `agent-workbench`, `AGENT_WORKBENCH_`, `agent.localhost` or the old data folder. To find them:

  ```sh
  grep -rnE 'agent-workbench|AGENT_WORKBENCH_|agent\.localhost' ~/assistants ~/.agents ~/.claude/settings.json ~/.codex/config.toml ~/.zshrc ~/.bashrc ~/.profile 2>/dev/null
  ```

- **Catalog address (optional):** GitHub forwards `winkidney/agent-workbench-assistants` to `SlassGear/magi-dock-assistants`, so installed assistants keep updating. To name the new address, change it in **Settings → Assistants → Catalogs…** and in `assistants.lock.toml`.
- **A source checkout:** point it at the new repository, `git remote set-url origin https://github.com/SlassGear/magi-dock.git`. Its folder name is up to you.

## Option 1: a prompt for a coding agent

Paste this into Claude Code, Codex or Antigravity on the computer that runs Agent Workbench:

```text
Follow https://github.com/SlassGear/magi-dock/blob/main/docs/migration.md to move my Agent Workbench install to Magi Dock: detect my OS and architecture, download the latest release archive from https://github.com/SlassGear/magi-dock/releases and check its SHA-256 against checksums.txt, run `magi-dock install` (on Linux inside an Agent Workbench session, detached with `systemd-run --user`, passing PATH and HOME), check the result as the guide's "Check the move" says, then list what still names agent-workbench, AGENT_WORKBENCH_ or agent.localhost and update it with me.
```

## Option 2: from a release

> Run these in a terminal outside Agent Workbench: `install` stops it and every session in it.

### Linux

```sh
# magi-dock_<version>_linux_<arch>.tar.gz and checksums.txt from
# https://github.com/SlassGear/magi-dock/releases
sha256sum -c checksums.txt --ignore-missing
tar -xzf magi-dock_*_linux_*.tar.gz
./magi-dock install
```

With a package: `sudo apt install ./magi-dock_*_amd64.deb` (or `sudo dnf install ./magi-dock-*.x86_64.rpm`), then `magi-dock install` as your own user.

### macOS

```sh
# magi-dock_<version>_macos_universal.tar.gz and checksums.txt
shasum -a 256 -c checksums.txt --ignore-missing
tar -xzf magi-dock_*_macos_universal.tar.gz
xattr -dr com.apple.quarantine magi-dock
./magi-dock install
```

### Windows (PowerShell)

```powershell
# Check magi-dock_<version>_windows_<arch>.zip with Get-FileHash, then unpack it
.\magi-dock.exe install
```

## Option 3: from a source checkout

```sh
git remote set-url origin https://github.com/SlassGear/magi-dock.git
git pull --ff-only
make build
./bin/magi-dock install
```

From inside an Agent Workbench session on Linux, run install in its own transient unit, so stopping Agent Workbench does not stop the installer with the session:

```sh
systemd-run --user --unit magi-dock-install --collect \
  --working-directory="$(pwd)" \
  --setenv=PATH="$PATH" --setenv=HOME="$HOME" \
  sh -c './bin/magi-dock install > /dev/shm/magi-dock-install.log 2>&1'
```

## Check the move

```sh
magi-dock version
magi-dock status      # Data: the magi-dock folder
magi-dock doctor      # finds claude, codex and agy
```

Nothing of the old install is left:

```sh
command -v agent-workbench                    # nothing
ls ~/.local/state/agent-workbench             # no such folder (Linux)
systemctl --user is-active magi-dock.service  # active (Linux)
```

## Going back

Data is never deleted by `install`, or by `uninstall` without `--purge`. To go back: `magi-dock uninstall`, rename the `magi-dock` data folder back to `agent-workbench`, and run `./agent-workbench install` from an Agent Workbench release (`<= v0.7.91`).
