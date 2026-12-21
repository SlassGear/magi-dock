# /// script
# requires-python = ">=3.11"
# dependencies = []
# ///
"""A short digest of this computer's work sessions, for Moss's weekly tidy.

Reads Claude Code (~/.claude/projects/*/*.jsonl) and Codex
(~/.codex/sessions/**/*.jsonl) records of the last days, outside the
repository of assistants, and prints for each session only what the user
wrote and the agent's last reply, cut to an even share of --max-bytes. Tool calls,
tool output, thinking and notices are left out, so the digest stays small.
It reads only and saves nothing: Moss distils it (AGENTS.md, Weekly tidy).
Then, for each project of those sessions whose docs/adr/ (or doc/adr/,
docs/decisions/) still holds records that landed (accepted, superseded…), a line `adr <project> <count>`: they
are to be folded into the project's existing documents and deleted.

  uv run tools/work_digest.py [--days 7] [--max-bytes 40000]
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import time
from datetime import datetime, timedelta, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
USER_CUT = 300
LATER_CUT = 160
REPLY_CUT = 240
SESSION_SHARE = 1200
# Messages nobody typed: notices, continuations, commands, other agents.
SKIP_PREFIXES = (
    "<task-notification>",
    "<command-",
    "<local-command",
    "<system-reminder>",
    "<environment_context>",
    "<user_instructions>",
    "This session is being continued",
    "Caveat:",
    "[Routine:",
    "[From another session",
    "[Reply from",
    "[Magi Dock:",
    "[Workbench:",  # sessions from before the Magi Dock rename
    "You are running in the background",
    "# AGENTS.md instructions",
    "<codex_internal_context",
    "<turn_aborted>",
    "<user_shell_command>",
    "The following is the Codex agent history",  # Codex auto-review
)


def cut(text: str, n: int) -> str:
    text = " ".join(text.split())
    return text if len(text) <= n else text[: n - 1] + "…"


def texts(content) -> str:
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return "\n".join(
            b.get("text", "")
            for b in content
            if isinstance(b, dict) and b.get("type") in ("text", "input_text", "output_text")
        )
    return ""


def typed_by_user(text: str) -> bool:
    t = text.strip()
    return bool(t) and not t.startswith(SKIP_PREFIXES)


class Session:
    def __init__(self, agent: str, sid: str):
        self.agent, self.sid = agent, sid
        self.cwd = ""
        self.start = ""
        self.turns: list[tuple[str, str]] = []  # (user text, last reply)

    def user(self, text: str, ts: str) -> None:
        self.start = self.start or ts
        if self.turns and self.turns[-1][0] == text:
            return  # the same message again (a goal or a retry)
        self.turns.append((text, ""))

    def reply(self, text: str) -> None:
        if self.turns and text.strip():
            self.turns[-1] = (self.turns[-1][0], text)


def read_claude(path: Path, since: str) -> Session:
    s = Session("claude", path.stem)
    for line in path.open(encoding="utf-8", errors="replace"):
        try:
            o = json.loads(line)
        except ValueError:
            continue
        if o.get("isSidechain") or o.get("isMeta"):
            continue
        s.cwd = o.get("cwd") or s.cwd
        ts = o.get("timestamp") or ""
        msg = o.get("message") or {}
        if o.get("type") == "user" and ts >= since:
            text = texts(msg.get("content"))
            if typed_by_user(text):
                s.user(text, ts)
        elif o.get("type") == "assistant":
            s.reply(texts(msg.get("content")))
    return s


def read_codex(path: Path, since: str) -> Session:
    s = Session("codex", path.stem)
    for line in path.open(encoding="utf-8", errors="replace"):
        try:
            o = json.loads(line)
        except ValueError:
            continue
        p = o.get("payload") or {}
        if o.get("type") == "session_meta":
            s.sid = p.get("id") or s.sid
            s.cwd = p.get("cwd") or s.cwd
        elif o.get("type") == "response_item" and p.get("type") == "message":
            text = texts(p.get("content"))
            ts = o.get("timestamp") or ""
            if p.get("role") == "user" and ts >= since and typed_by_user(text):
                s.user(text, ts)
            elif p.get("role") == "assistant":
                s.reply(text)
    return s


def records(home: Path, days: int) -> list[tuple[str, Path]]:
    after = time.time() - days * 86400
    found = [("claude", p) for p in (home / ".claude" / "projects").glob("*/*.jsonl")]
    found += [("codex", p) for p in (home / ".codex" / "sessions").rglob("*.jsonl")]
    return [(a, p) for a, p in found if p.stat().st_mtime >= after]


def work_session(cwd: str, home: Path, root: Path) -> bool:
    """Work, not the assistants themselves or scratch folders."""
    if not cwd:
        return False
    p = Path(cwd)
    return not (p == root or root in p.parents or str(p).startswith("/tmp") or p == home)


# A record that landed says so in its status; one still planned, rejected
# or without a status (a template, an index) is not counted.
STATUS = re.compile(r"status\W{0,8}(\w+)", re.IGNORECASE)
LANDED = {"accepted", "implemented", "done", "landed", "superseded", "deprecated", "amended"}
ADR_DIRS = ("docs/adr", "doc/adr", "docs/decisions", "adr")


def landed_adrs(cwd: str, home: Path) -> tuple[Path, int] | None:
    """The project around cwd and how many of its ADRs landed."""
    p = Path(cwd)
    for d in (p, *p.parents):
        if d == home or d == d.parent:
            return None
        found = [d / a for a in ADR_DIRS if (d / a).is_dir()]
        if found:
            n = 0
            for f in (f for adr in found for f in adr.glob("*.md")):
                try:
                    head = f.read_text(encoding="utf-8", errors="replace")[:1500]
                except OSError:
                    continue
                m = STATUS.search(head)
                if m and m.group(1).lower() in LANDED:
                    n += 1
            return (d, n) if n else None
    return None


def digest(home: Path = Path.home(), root: Path = ROOT, days: int = 7, max_bytes: int = 40000,
           now: datetime | None = None) -> str:
    since = ((now or datetime.now(timezone.utc)) - timedelta(days=days)).strftime("%Y-%m-%dT%H:%M:%S")
    sessions = []
    for agent, path in records(home, days):
        s = read_claude(path, since) if agent == "claude" else read_codex(path, since)
        if s.turns and work_session(s.cwd, home, root):
            sessions.append(s)
    # The sessions where the user wrote most (steering is where lessons are)
    # fit in max_bytes, an even share each; the rest are only counted.
    keep = max(1, max_bytes // SESSION_SHARE)
    sessions.sort(key=lambda s: len(s.turns), reverse=True)
    shown, rest = sessions[:keep], sessions[keep:]
    shown.sort(key=lambda s: (s.cwd, s.start))
    share = max_bytes // max(1, len(shown)) - 80
    out: list[str] = []
    for s in shown:
        head = f"## {s.cwd} · {s.agent} {s.sid[:8]} · {s.start[:10]} · {len(s.turns)} turns"
        last = s.turns[-1][1]
        tail = f"  A (last): {cut(last, REPLY_CUT)}" if last else ""
        lines, used = [head], len(head.encode()) + len(tail.encode())
        for i, (user, _) in enumerate(s.turns):
            line = f"- U: {cut(user, USER_CUT if i == 0 else LATER_CUT)}"
            if i and used + len(line.encode()) > share:
                lines.append(f"- ({len(s.turns) - i} more messages)")
                break
            lines.append(line)
            used += len(line.encode()) + 1
        if tail:
            lines.append(tail)
        out.append("\n".join(lines) + "\n")
    if rest:
        counts: dict[str, int] = {}
        for s in rest:
            counts[s.cwd] = counts.get(s.cwd, 0) + 1
        out.append(f"Not shown, {len(rest)} shorter sessions: "
                   + ", ".join(f"{c} ({n})" for c, n in sorted(counts.items())) + "\n")
    adrs = {}
    for s in sessions:
        if (found := landed_adrs(s.cwd, home)) is not None:
            adrs[found[0]] = found[1]
    if adrs:
        out.append("".join(f"adr {d} {n}\n" for d, n in sorted(adrs.items())))
    return "\n".join(out)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--days", type=int, default=7)
    ap.add_argument("--max-bytes", type=int, default=40000)
    a = ap.parse_args()
    sys.stdout.write(digest(days=a.days, max_bytes=a.max_bytes))
    return 0


if __name__ == "__main__":
    sys.exit(main())
