# Installing SG-00 Magi Dock

Magi Dock (formerly Agent Workbench) is a single executable (`magi-dock`) with the web interface built in. Releases are published for macOS (Apple silicon and Intel in one universal binary), Windows (x64 and ARM64) and Linux (x64 and ARM64).

## Before you start

- Install and log in to the [Claude Code](https://docs.anthropic.com/en/docs/claude-code) CLI (`claude`) and/or the [Codex](https://github.com/openai/codex) CLI (`codex`). The workbench uses their logins and settings as they are.
- On Windows, Claude Code needs Git for Windows.

## Download

Get the file for your platform from the [Releases](https://github.com/SlassGear/magi-dock/releases) page:

| Platform | File |
| --- | --- |
| macOS | `magi-dock_<version>_macos_universal.tar.gz` |
| Windows | `magi-dock_<version>_windows_amd64.zip` (`_arm64` on ARM) |
| Linux | `magi-dock_<version>_linux_amd64.tar.gz` (or `_arm64`), or the `.deb` / `.rpm` package |

`checksums.txt` on the same page lists every file's SHA-256:

```sh
shasum -a 256 -c checksums.txt --ignore-missing     # macOS
sha256sum -c checksums.txt --ignore-missing          # Linux
```

```powershell
Get-FileHash .\magi-dock_<version>_windows_amd64.zip   # Windows: compare with checksums.txt
```

## macOS

```sh
tar -xzf magi-dock_*_macos_universal.tar.gz
xattr -dr com.apple.quarantine magi-dock   # the builds are not signed yet
./magi-dock install
```

`install` copies the program to `~/.local/bin/magi-dock`, creates/updates a compatibility symlink `~/.local/bin/agent-workbench -> magi-dock`, adds a launch agent (`~/Library/LaunchAgents/local.magi-dock.plist`, migrating any legacy `local.agent-workbench.plist`) that starts it at login, and starts it now. Data is in `~/Library/Application Support/magi-dock` (existing `~/Library/Application Support/agent-workbench` is smoothly reused); the log is `workbench.log` there.

## Windows

1. Unpack the zip. If Windows marks the files as downloaded, right-click → Properties → **Unblock**, or choose **More info → Run anyway** when SmartScreen asks (the builds are not signed yet).
2. In PowerShell, in the unpacked folder:

   ```powershell
   .\magi-dock.exe install
   ```

`install` copies `magi-dock.exe` and `magi-dockw.exe` to `%LOCALAPPDATA%\Programs\magi-dock` (keeping a compatibility `agent-workbench.exe` beside it), adds a login entry under `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` (migrating any legacy `agent-workbench` entry), and starts it in the background. `magi-dockw.exe` is the same program built without a console window; the login start and background runs use it. Data and the log are in `%LOCALAPPDATA%\magi-dock` (existing `%LOCALAPPDATA%\agent-workbench` is reused).

Windows Firewall may ask whether to allow connections the first time: deny it to use the workbench on this computer only, or allow private networks to reach it from other devices.

## Linux

From the archive:

```sh
tar -xzf magi-dock_*_linux_amd64.tar.gz
./magi-dock install
```

From a package (run `install` afterwards as your own user, not as root):

```sh
sudo apt install ./magi-dock_*_amd64.deb      # Debian, Ubuntu
sudo dnf install ./magi-dock-*.x86_64.rpm     # Fedora, RHEL
magi-dock install
```

`install` copies the program to `~/.local/bin/magi-dock` (a packaged `/usr/bin/magi-dock` is used where it is), creates/updates the compatibility symlink `~/.local/bin/agent-workbench -> magi-dock`, and enables a systemd user service, `~/.config/systemd/user/magi-dock.service` (stopping and disabling any legacy `agent-workbench.service` automatically to avoid port `17880` conflicts). Data goes to `~/.local/state/magi-dock` on a fresh install, or smoothly reuses an existing `~/.local/state/agent-workbench` without losing pairing codes, metadata or settings. It starts when you log in; to start it at boot before anyone logs in, run `loginctl enable-linger`.

Without a systemd user manager (WSL without systemd, containers), there is no login start: run `magi-dock start` when you need it.

## Using it

Open **http://magi.localhost:17880** (old `http://agent.localhost:17880` bookmarks continue to work seamlessly).

```sh
magi-dock status      # whether it runs, its addresses, data directory and login start
magi-dock stop        # end managed sessions and previews, then stop
magi-dock start       # start again
magi-dock doctor      # check claude, codex, agy, data directory and the platform
```

- **Upgrade:** `magi-dock update` (or **Settings → About → Install and restart**) downloads the newest release for this platform, checks it against the release's `checksums.txt`, and runs its `install`: it stops the old version, replaces the program and starts again; your data stays. The program in use is kept beside it (`magi-dock.previous`) and put back if the new one does not start. `update.log` in the data directory says what happened. A package manager's install updates with that package manager. You can also download a release and run its `install` yourself. Upgrading from an older `agent-workbench` install (`<= v0.7.91`) requires running `magi-dock install` once; see [Migrating from Agent Workbench](migration.md).
- **Uninstall:** `magi-dock uninstall` removes the login start and stops Magi Dock, keeping your data. Add `--purge` to also delete the data directory and the installed program (kept while another workbench still starts with it).
- **Address and data:** `install` accepts `--listen`, `--data-dir` and `--idle` and keeps them for the login start. The default `0.0.0.0:17880` is reachable from your local network (other devices need a pairing code or password, see [Access from other devices](usage.md#access-from-other-devices)); `--listen 127.0.0.1:17880` keeps it to this machine.

### Environment

The login start does not run through your shell, so `install` records the current `PATH`, the proxy variables (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY` and their lowercase forms), `CODEX_HOME`, `CODEX_SQLITE_HOME` and `CLAUDE_CONFIG_DIR` in `service-env.json` in the data directory (readable by you only). API keys and other variables are not recorded; add one with `--env NAME`, for example `magi-dock install --env ANTHROPIC_BASE_URL`. Run `install` again after changing your `PATH` or proxy. If `claude` or `codex` is not on the current `PATH` (as when `install` runs from a detached `systemd-run` unit or a minimal shell) but the `PATH` the previous install recorded finds more of them, `install` keeps that one and warns; any agent still not found is named in a warning. A program or home folder chosen in **Settings → Agents** takes precedence over these (see [Agents](usage.md#agents)).

## More than one workbench

Several workbenches can run for one user, for example one per account, each with its own data directory and address:

```sh
magi-dock install --data-dir ~/.local/state/magi-dock-work --listen 127.0.0.1:17881
magi-dock status --data-dir ~/.local/state/magi-dock-work
magi-dock stop --data-dir ~/.local/state/magi-dock-work
```

- The one in the default data directory is the default workbench, unchanged. Another needs its own `--listen` the first time, and is named after its port: the service `magi-dock-17881` (systemd unit, launchd agent `local.magi-dock-17881`, or Run entry on Windows), and its agents' units `magi-dock-17881-session-*`. The name and address are kept in `instance.json` in its data directory, so `start`, `stop`, `status` and `uninstall` find it from `--data-dir` alone.
- Each has its own settings. Choose each one's programs and home folders in **Settings → Agents**, or set `CLAUDE_CONFIG_DIR` and `CODEX_HOME` when installing it.
- Each signs in other devices on its own. Browsers share cookies between the ports of one address, so each workbench uses a cookie of its own: signing in to one does not sign you out of another.
- **Through a tunnel,** give each workbench its own public host name, for example a Cloudflare Tunnel with `aw.example.com` → `localhost:17880` and `aw-work.example.com` → `localhost:17881`, or put them under paths of one host name ([Under a path](#under-a-path)). Then, on this computer, open the second one at `http://magi.localhost:17881`, choose how other devices sign in, and add its public address (`https://aw-work.example.com`) to its **Allowed origins**.
- `install` moves an older login start of the same data directory, made under the default or legacy `agent-workbench` name, to the new one.
- They share the one installed program: `install` from either upgrades it for both.

## Under a path

A workbench can be served under a path prefix, such as `https://example.com/aw1/`, so a reverse proxy can put it beside other services, or several workbenches under one host name. Set the prefix in **Settings → Access → Path prefix**, which applies at once, or with `--base-path /aw1/` on `serve`, `start` or `install` (kept in the data directory; `--base-path /` goes back to the root).

- The proxy forwards the path as it is: `/aw1/…` reaches the workbench as `/aw1/…`, not stripped. It must pass WebSocket upgrades (terminals) and not buffer responses (the live event stream).
- A page address at the root (`http://magi.localhost:17880/`, or a tunnel that still points at the root) moves to the prefix, so these keep working with nothing changed. The API also answers at the root, for the `magi-dock` / `agent-workbench` commands and pages opened there. After a change in Settings, the previous prefix keeps working until the workbench restarts, so pages open there keep going and their addresses move to the new one. `--base-path` is refused while the workbench runs; change it in Settings then. Previews of dev servers stay on their own address (`p-….magi.localhost`) and, as through any proxy, open only on this computer.
- The sign-in cookie, the password prompt and the browser's own settings (theme, panel widths, choices of the new-session page) belong to the prefix, so workbenches under one host name keep them apart. Moving to another prefix starts those browser settings afresh; a device signed in with the pairing code stays signed in when it follows the move, and under the password the browser asks for it again.
- Add the proxy's address (`https://example.com`) to **Allowed origins** of each workbench behind it, as for a tunnel.

**cloudflared** (`~/.cloudflared/config.yml`; the path is a regular expression):

```yaml
ingress:
  - hostname: example.com
    path: ^/aw1(/|$)
    service: http://localhost:17880
  - hostname: example.com
    path: ^/aw2(/|$)
    service: http://localhost:17881
  - service: http_status:404
```

**nginx** (no path after the address in `proxy_pass`, so the prefix stays):

```nginx
location /aw1/ {
    proxy_pass http://127.0.0.1:17880;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $connection_upgrade;  # map $http_upgrade $connection_upgrade { default upgrade; '' close; }
    proxy_set_header Host $host;
    proxy_buffering off;
    proxy_read_timeout 1h;
}
```

**Caddy** (`handle`, not `handle_path`, which strips the prefix):

```caddyfile
example.com {
    redir /aw1 /aw1/
    redir /aw2 /aw2/
    handle /aw1/* {
        reverse_proxy 127.0.0.1:17880
    }
    handle /aw2/* {
        reverse_proxy 127.0.0.1:17881
    }
}
```

## Platform notes

- **Agent processes.** When the workbench runs as its systemd service on Linux, each agent runs as its own systemd unit, bound to that service. Everywhere else an agent is a child process kept with everything it starts in one process group (macOS, Linux without systemd) or Job Object (Windows). Ending a session ends the whole tree, and agents end when the workbench does.
- **Windows.** `C:\…` paths in replies are not yet turned into clickable path chips, and the login entry does not restart the workbench after a crash (macOS and Linux do). "Show in Files" opens File Explorer.
- **Unsigned builds.** macOS Gatekeeper and Windows SmartScreen warn the first time; allow it once as described above.
