# Migrating from Agent Workbench to SG-00 Magi Dock

**Agent Workbench** has been renamed to **SG-00 Magi Dock** (`magi-dock`) under the [SlassGear](https://slassgear.com) toolkit, and its GitHub repositories moved to:

- App: [SlassGear/magi-dock](https://github.com/SlassGear/magi-dock) (from `winkidney/agent-workbench`)
- Default assistant catalog: [SlassGear/magi-dock-assistants](https://github.com/SlassGear/magi-dock-assistants) (from `winkidney/agent-workbench-assistants`)

Because the release archive and binary name changed from `agent-workbench` to `magi-dock`, older builds (`<= v0.7.91`) cannot cross the rename via `agent-workbench update` or **Settings → About → Install and restart**. Running `magi-dock install` **once** performs a zero-loss in-place migration; future releases update normally via `magi-dock update` or Settings → About.

## What migrates automatically (zero data loss)

- **Data directory:** If your existing `agent-workbench` state directory is present and no `magi-dock` state directory exists yet, `magi-dock` reuses it directly — your SQLite store (`workbench.db`), `pairing-code`, `access-password.json`, `service-env.json`, `uploads/` and `catalogs/` stay intact:
  - Linux: `~/.local/state/agent-workbench`
  - macOS: `~/Library/Application Support/agent-workbench`
  - Windows: `%LOCALAPPDATA%\agent-workbench`
- **CLI compatibility:** `magi-dock install` installs `magi-dock` and automatically maintains an `agent-workbench` compatibility link beside it (`~/.local/bin/agent-workbench -> magi-dock` on Linux/macOS, `agent-workbench.exe` on Windows). Sessions receive `MAGI_DOCK_BIN`, `MAGI_DOCK_DATA_DIR`, `MAGI_DOCK_SESSION` and `MAGI_DOCK_MAILBOX` and, deprecated, the same variables under their `AGENT_WORKBENCH_*` names, and Claude Code's built-in `ask`/`reply` rules allow both `magi-dock` and `agent-workbench`.
- **Login service:** `magi-dock install` stops, disables and removes the legacy login start (`agent-workbench.service` on Linux, `local.agent-workbench.plist` on macOS, `HKCU\...\Run\agent-workbench` on Windows) before enabling `magi-dock` so port `17880` never conflicts.
- **Bookmarks, pairing & previews:** Remote devices keep their `workbench_session` cookie (no re-pairing). Both `http://magi.localhost:17880` and existing `http://agent.localhost:17880` bookmarks — including preview origins — continue to work.
- **Assistant catalogs:** Existing `~/assistants/assistants.lock.toml` entries pointing to `winkidney/agent-workbench-assistants.git` continue to work via GitHub's redirect to `SlassGear/magi-dock-assistants.git`.

## Option 1: One-liner prompt for a coding agent

Paste this prompt into Claude Code, Codex, Antigravity or another coding agent on the machine running `agent-workbench`:

```text
Follow https://github.com/SlassGear/magi-dock/blob/main/docs/migration.md to migrate my local agent-workbench installation to magi-dock without losing data: detect my OS/arch, download the latest magi-dock release archive from https://github.com/SlassGear/magi-dock/releases and verify its SHA-256 against checksums.txt (or build bin/magi-dock from my existing local git checkout if no magi-dock release is published yet), run `magi-dock install` (detached via `systemd-run --user` preserving PATH and HOME if on Linux inside an active workbench session), never purge data or rename local folders, and verify `magi-dock version`, `agent-workbench version`, and `magi-dock status`.
```

## Option 2: Upgrade from a GitHub release (manual)

> Run these commands in a normal terminal outside an active Agent Workbench session (`install` stops the old service and any sessions attached to it).

### Linux

```sh
# Download magi-dock_<version>_linux_<arch>.tar.gz and checksums.txt from:
# https://github.com/SlassGear/magi-dock/releases
sha256sum -c checksums.txt --ignore-missing
tar -xzf magi-dock_*_linux_*.tar.gz
./magi-dock install
```

If you installed via `.deb` or `.rpm`:

```sh
sudo apt install ./magi-dock_*_amd64.deb      # Debian / Ubuntu
# or: sudo dnf install ./magi-dock-*.x86_64.rpm   # Fedora / RHEL
magi-dock install
```

### macOS

```sh
# Download magi-dock_<version>_macos_universal.tar.gz and checksums.txt
shasum -a 256 -c checksums.txt --ignore-missing
tar -xzf magi-dock_*_macos_universal.tar.gz
xattr -dr com.apple.quarantine magi-dock
./magi-dock install
```

### Windows (PowerShell)

```powershell
# Unpack magi-dock_<version>_windows_<arch>.zip after verifying its SHA-256 with Get-FileHash
.\magi-dock.exe install
```

### Additional instances (`--data-dir`)

If you run more than one workbench instance (for example `--data-dir ~/.local/state/agent-workbench-work --listen 127.0.0.1:17881`), run `magi-dock install` once for each extra `--data-dir` as well; it migrates the legacy `agent-workbench-<port>` login start to `magi-dock-<port>` while keeping that instance's data directory and address.

## Option 3: Upgrade from a local source checkout

Keep your existing checkout directory path as is — only update its `origin` remote if you have not already:

```sh
git remote set-url origin https://github.com/SlassGear/magi-dock.git
git pull --ff-only
make build
./bin/magi-dock install
```

If you are running the install **from inside an active Agent Workbench session on Linux**, run it detached in its own transient unit so stopping `agent-workbench.service` does not terminate the installer:

```sh
systemd-run --user --unit magi-dock-install --collect \
  --working-directory="$(pwd)" \
  --setenv=PATH="$PATH" --setenv=HOME="$HOME" \
  sh -c './bin/magi-dock install > /dev/shm/magi-dock-install.log 2>&1'
```

## Verify the migration

```sh
magi-dock version && agent-workbench version   # both should print the same version
magi-dock status                               # Data should show your existing state dir
magi-dock doctor                               # verify claude / codex / agy are found
```

On Linux you can also confirm the systemd switchover:

```sh
ls -l ~/.local/bin/agent-workbench             # symlink -> magi-dock
systemctl --user is-active magi-dock.service   # active
systemctl --user is-active agent-workbench.service || true  # inactive / not-found
```

## Post-migration notes

- **Browser preferences:** Browser-local settings (theme, panel widths) are stored per origin. Opening `http://agent.localhost:17880` keeps your previous browser settings; opening `http://magi.localhost:17880` initializes browser settings once (pick **SlassGear** or your preferred theme from **⋯**). Server-side sessions, routines, assistants and pairing codes are shared between both URLs.
- **Assistant catalog URL (optional):** GitHub redirects `winkidney/agent-workbench-assistants` to `SlassGear/magi-dock-assistants` automatically. If you keep a custom catalog list in **Settings → Assistants → Catalogs…**, you may optionally update it to `https://github.com/SlassGear/magi-dock-assistants.git`.
- **Rollback:** Your data directory is never deleted by `install` or `uninstall` (without `--purge`). To roll back, run `magi-dock uninstall` (without `--purge`) and run `./agent-workbench install` from an earlier release archive.
