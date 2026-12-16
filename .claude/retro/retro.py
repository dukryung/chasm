#!/usr/bin/env python3
"""claude-harness retro: what went wrong since the last retro, as improvement candidates.

Reads the harness record ($HARNESS_HOME/events.jsonl and its archives) for one project and groups
the signals a person or a rule could prevent next time:

  guard          a command the guard hook refused (repeated → a rule in CLAUDE.md, or a false alarm
                 in the kit)
  verify_fail    the Stop checks sent Claude back to fix something
  needs_human    the checks still failed after the retry (a person had to step in)
  stop_error     the session stopped on an error
  permission     Claude waited for a person's permission (→ allow rule or auto mode)
  review_high    the reviewer rated a change high risk
  no_review      a merge/pull request was opened without a reviewer run in that session
  uncommitted    files were edited in the project and the session never committed
  no_checks      code changed but harness.conf has no CHECKS (nothing verifies the work)

Each candidate has a stable key (kind:hash). The /retro command writes the keys it acted on into
the project's .claude/retro/LOG.md; a later retro reads that log and marks a candidate that came
back after its fix reached the target branch (the merge, found with git) as "재발" (recurred), which
raises its priority; "조치 안 함" lines are shown but never escalated. That is the recursion: fixes
are measured by the same record that found them.

No model calls, no network. Python 3.9+.

  retro.py                     report for the project in the current directory (since last retro)
  retro.py --days 30           ... for the last 30 days instead
  retro.py --json              the candidates as JSON
  retro.py --auto              also write pending.json for SessionStart / daily notices; prints
                               "<candidates>\t<high>\t<new since last notice>\t<report path>"
  retro.py --mark-done         the retro was reviewed: next one starts from now, pending cleared
  retro.py --discover 14       project folders with harness activity in the last 14 days
"""
import argparse
import glob
import hashlib
import json
import os
import re
import subprocess
import sys
from datetime import datetime, timedelta, timezone

HOME = os.environ.get("HARNESS_HOME") or os.path.expanduser("~/.claude/harness")
UTC = timezone.utc

KINDS = {
    # kind: (title, where a fix usually goes, weight)
    "needs_human": ("검사가 재시도 뒤에도 실패해 사람이 필요했음", "CLAUDE.md · harness.conf", 5),
    "stop_error": ("세션이 오류로 멈춤", "확인 (모델·네트워크·훅)", 4),
    "review_high": ("reviewer 가 위험도 high 로 판정", "reviewer.md · CLAUDE.md", 3),
    "verify_fail": ("끝내기 전 검사 실패로 되돌아감", "CLAUDE.md · harness.conf FORMATTERS", 2),
    "guard": ("guard 훅이 명령을 막음", "CLAUDE.md (우회법) · 키트 (오탐)", 2),
    "no_checks": ("코드가 바뀌었는데 CHECKS 가 비어 있음", "harness.conf CHECKS", 3),
    "no_review": ("reviewer 없이 MR/PR 을 엶", "CLAUDE.md (작업 흐름)", 2),
    "uncommitted": ("파일만 고치고 커밋 없이 끝남", "CLAUDE.md (작업 흐름)", 1),
    "permission": ("사람의 권한 승인을 기다림", "settings.json allow (읽기 전용만)", 1),
}


def parse_ts(s):
    try:
        return datetime.strptime(s, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=UTC)
    except (TypeError, ValueError):
        return None


def now():
    fixed = os.environ.get("RETRO_NOW")  # tests
    return parse_ts(fixed) if fixed else datetime.now(UTC).replace(microsecond=0)


def fmt_ts(d):
    return d.strftime("%Y-%m-%dT%H:%M:%SZ")


def events():
    files = sorted(glob.glob(os.path.join(HOME, "events-*.jsonl"))) + [os.path.join(HOME, "events.jsonl")]
    for f in files:
        try:
            with open(f, encoding="utf-8", errors="replace") as fh:
                for line in fh:
                    try:
                        e = json.loads(line)
                    except ValueError:
                        continue
                    if isinstance(e, dict):
                        yield e
        except OSError:
            continue


def project_root(path):
    try:
        out = subprocess.run(["git", "-C", path, "rev-parse", "--show-toplevel"], capture_output=True, text=True, timeout=10)
        if out.returncode == 0:
            return os.path.realpath(out.stdout.strip())
    except (OSError, subprocess.SubprocessError):
        pass
    return None


def project_id(root):
    """Name plus a hash of the path: two checkouts called "api" keep separate retro state.
    record.sh computes the same (SessionStart notice)."""
    return "%s-%s" % (os.path.basename(root), hashlib.sha1(root.encode("utf-8")).hexdigest()[:6])


def state_dir(root):
    d = os.path.join(HOME, "retro", project_id(root))
    os.makedirs(d, exist_ok=True)
    return d


def conf_value(root, name):
    conf = os.path.join(root, ".claude", "harness.conf")
    if not os.path.isfile(conf):
        return ""
    try:
        out = subprocess.run(["bash", "-c", '. "$1" >/dev/null 2>&1; printf %s "${!2:-}"', "_", conf, name],
                             capture_output=True, text=True, timeout=10)
        return out.stdout.strip()
    except (OSError, subprocess.SubprocessError):
        return ""


def git(root, *args):
    try:
        out = subprocess.run(["git", "-C", root] + list(args), capture_output=True, text=True, timeout=30)
        return out.stdout if out.returncode == 0 else None
    except (OSError, subprocess.SubprocessError):
        return None


def target_ref(root):
    """Where a retro's fix counts as in effect: MR_TARGET (origin's first), else origin's default
    branch, else the current HEAD."""
    t = conf_value(root, "MR_TARGET")
    refs = ["origin/" + t, t] if t else []
    head = (git(root, "symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD") or "").strip()
    refs += [head, "HEAD"] if head else ["HEAD"]
    for r in refs:
        if r and git(root, "rev-parse", "-q", "--verify", r + "^{commit}") is not None:
            return r
    return "HEAD"


def merged_at(root, ref, k):
    """When the latest fix line for key k ("- [k] ...", not a "조치 안 함" line) reached ref, or None
    if it has not (the fix is still waiting in a merge/pull request). First-parent with -m: the
    merge commit's own diff counts, so its time is the merge, not the work commit (git < 2.31 needs
    -m for that). With fast-forward merges the work commit's time is used (a known limit)."""
    out = git(root, "log", "--first-parent", "-m", "--format=%cI", "-G", r"^- \[%s\]" % re.escape(k).replace(":", "[:]"),
              ref, "--", ".claude/retro/LOG.md")
    lines = [l for l in (out or "").splitlines() if l.strip()]
    if not lines:
        return None
    try:
        return datetime.fromisoformat(lines[0].strip().replace("Z", "+00:00")).astimezone(UTC)
    except ValueError:
        return None


def checks_count(root):
    conf = os.path.join(root, ".claude", "harness.conf")
    if not os.path.isfile(conf):
        return 0
    try:
        out = subprocess.run(["bash", "-c", 'CHECKS=(); . "$1" >/dev/null 2>&1; echo ${#CHECKS[@]}', "_", conf],
                             capture_output=True, text=True, timeout=10)
        return int(out.stdout.strip() or 0)
    except (OSError, subprocess.SubprocessError, ValueError):
        return 0


def norm(text):
    """A detail reduced to what repeats: no numbers, paths' line numbers, hex ids or extra space."""
    t = re.sub(r"[0-9a-f]{7,40}", "#", text or "")
    t = re.sub(r"\d+", "N", t)
    t = re.sub(r"\s+", " ", t).strip()
    return t[:120]


def key(kind, detail):
    return "%s:%s" % (kind, hashlib.sha1(norm(detail).encode("utf-8")).hexdigest()[:8])


def first_failure(detail):
    """verify.sh records the failing lines; the first one after the '[dir] command' header."""
    lines = [l for l in (detail or "").splitlines() if l.strip()]
    for l in lines:
        if not l.startswith("["):
            return l.strip()[:200]
    return lines[0][:200] if lines else ""


def guard_kind(reason):
    """The guard's refusal reasons changed wording across kit versions: group by what was refused."""
    if "비밀값" in reason:
        return "guard: secret file name in a command"
    if "force" in reason:
        return "guard: force push"
    if "push" in reason:
        return "guard: push to a protected branch or all branches"
    return "guard: " + reason[:80]


def edited_path(e, root):
    """The project-relative path a PostToolUse edit touched, or None (not an edit, or outside the
    project). Newer records carry kind/what; older ones only "Edit /abs/path" in detail."""
    if e.get("kind") == "edit":
        w = e.get("what") or ""
        return w if w and not w.startswith("/") else None
    if e.get("kind"):
        return None
    m = re.match(r"^(Edit|Write|MultiEdit|NotebookEdit) (/\S+)", e.get("detail") or "")
    if not m:
        return None
    p = os.path.realpath(m.group(2))
    return p[len(root) + 1:] if p.startswith(root + "/") else None


def read_log(root):
    """Keys in .claude/retro/LOG.md: acted on (a fix was made) and dismissed ("조치 안 함" lines:
    looked at and left alone on purpose), each with the retro's date heading."""
    acted, dismissed = {}, {}
    path = os.path.join(root, ".claude", "retro", "LOG.md")
    day = ""
    try:
        with open(path, encoding="utf-8") as fh:
            for line in fh:
                m = re.match(r"^##\s+(\d{4}-\d{2}-\d{2})", line)
                if m:
                    day = m.group(1)
                    continue
                into = dismissed if "조치 안 함" in line else acted
                for k in re.findall(r"\[([a-z_]+:[0-9a-f]{8})\]", line):
                    into[k] = max(into.get(k, ""), day)
    except OSError:
        pass
    for k in acted:
        dismissed.pop(k, None)  # a later fix overrides an earlier "leave it"
    return acted, dismissed


RESOLVE_DAYS = int(os.environ.get("RETRO_RESOLVE_DAYS") or 3)


def since_default(root):
    try:
        with open(os.path.join(state_dir(root), "last"), encoding="utf-8") as fh:
            d = parse_ts(fh.read().strip())
            if d:
                return d
    except OSError:
        pass
    return now() - timedelta(days=7)


def analyze(root, since):
    project = os.path.basename(root)
    acted, dismissed = read_log(root)
    ref = target_ref(root) if acted else "HEAD"
    fixed_at = {k: merged_at(root, ref, k) for k in acted}
    cands = {}

    def add(kind, detail, e, label=None):
        k = key(kind, label if label is not None else detail)
        c = cands.get(k)
        if c is None:
            c = cands[k] = {"key": k, "kind": kind, "title": KINDS[kind][0], "target": KINDS[kind][1],
                            "detail": (label if label is not None else detail)[:200], "count": 0,
                            "sessions": [], "first": e.get("ts"), "last": e.get("ts"), "examples": [],
                            "transcripts": [], "times": []}
        c["count"] += 1
        c["times"].append(e.get("ts") or "")
        c["last"] = e.get("ts") or c["last"]
        s = e.get("session") or ""
        if s and s not in c["sessions"]:
            c["sessions"].append(s)
        if detail and len(c["examples"]) < 3 and detail[:200] not in c["examples"]:
            c["examples"].append(detail[:200])
        t = e.get("transcript") or ""
        if t and t not in c["transcripts"] and len(c["transcripts"]) < 3:
            c["transcripts"].append(t)

    # One pass, in time order, per session.
    sess = {}
    inside = {}
    for e in events():
        if e.get("project") != project:
            continue
        cwd = e.get("cwd") or ""
        if cwd:  # another checkout with the same folder name is another project
            if cwd not in inside:
                r = os.path.realpath(cwd)
                inside[cwd] = r == root or r.startswith(root + "/")
            if not inside[cwd]:
                continue
        ts = parse_ts(e.get("ts"))
        if not ts or ts < since:
            continue
        sess.setdefault(e.get("session") or "", []).append(e)

    code_changed = False
    mrs_seen = set()
    for sid, evs in sess.items():
        evs.sort(key=lambda e: e.get("ts") or "")
        edited = committed = reviewed = False
        waiting = None
        last_ts = parse_ts(evs[-1].get("ts"))
        ended = any(e.get("event") == "SessionEnd" for e in evs) or (last_ts and now() - last_ts > timedelta(hours=2))
        for e in evs:
            ev, st, det = e.get("event"), e.get("state"), e.get("detail") or ""
            if ev == "PreToolUse" and st == "blocked":
                add("guard", e.get("what") or det, e, label=guard_kind(det))
            elif ev == "Stop" and st == "fixing":
                add("verify_fail", first_failure(det), e)
            elif ev == "Stop" and st == "needs_human":
                add("needs_human", first_failure(det), e)
            elif ev == "StopFailure":
                add("stop_error", det, e)
            elif ev == "Notification" and st == "waiting":
                waiting = e
            elif ev == "Review":
                reviewed = True
                if "high" in det:
                    add("review_high", det, e, label=e.get("branch") or det)
            elif ev in ("AgentRun", "AgentStart", "AgentStop") and (e.get("agent") == "reviewer"):
                reviewed = True
            elif ev == "Commit":
                committed = True
            elif ev == "MR" and not reviewed and det not in mrs_seen:
                mrs_seen.add(det)
                add("no_review", det, e, label="MR without reviewer")
            elif ev == "PostToolUse":
                if waiting is not None:
                    # The call that follows a permission prompt is the one that waited for it.
                    what = (det.split(" ", 2) + ["", ""])[:2]
                    tool = what[0]
                    arg = (what[1] or "").split("/")[0] if tool == "Bash" else ""
                    add("permission", "%s %s" % (tool, e.get("what") or det[:80]), waiting, label="%s %s" % (tool, arg))
                    waiting = None
                rel = edited_path(e, root)
                if rel:
                    edited = True
                    if not re.search(r"(^|/)(docs/|\.claude/)|\.md$", rel):
                        code_changed = True
        if edited and not committed and ended:
            add("uncommitted", "", evs[-1], label="edited without commit")

    if code_changed and checks_count(root) == 0:
        cands["no_checks"] = {"key": "no_checks:00000000", "kind": "no_checks", "title": KINDS["no_checks"][0],
                              "target": KINDS["no_checks"][1], "detail": ".claude/harness.conf 의 CHECKS 가 비어 있음",
                              "count": 1, "sessions": [], "first": fmt_ts(since), "last": fmt_ts(now()),
                              "examples": [], "transcripts": [], "times": [fmt_ts(now())]}

    out, pending = [], []
    for c in cands.values():
        c["sessions_n"] = len(c["sessions"])
        c["sessions"] = c["sessions"][:5]
        weight = KINDS[c["kind"]][2]
        score = weight * c["count"]
        c["recurred"] = c["dismissed"] = None
        if c["key"] in acted:
            fixed = fixed_at[c["key"]]
            if fixed is None:
                pending.append(c["key"])  # the fix is not merged yet: nothing to measure
                continue
            after = [t for t in c["times"] if parse_ts(t) and parse_ts(t) > fixed]
            if not after:
                continue  # every occurrence predates the fix
            # Only what happened after the fix reached the branch counts, and counts double.
            c["recurred"] = fixed.strftime("%Y-%m-%d %H:%M")
            c["count_after"] = len(after)
            score = weight * len(after) * 2
        elif c["key"] in dismissed:
            c["dismissed"] = dismissed[c["key"]]
        c["score"] = score
        high = score >= 6 or c["kind"] in ("needs_human", "stop_error") or c["recurred"]
        if c["dismissed"] and c["kind"] not in ("needs_human", "stop_error"):
            high = False  # a person chose to leave it: show it, do not push it up
        c["priority"] = "high" if high else "normal"
        del c["times"]
        out.append(c)
    out.sort(key=lambda c: (-c["score"], c["kind"], c["key"]))
    for i, c in enumerate(out, 1):
        c["id"] = "R%d" % i

    # Effect of earlier fixes: merged, watched for RESOLVE_DAYS or more, and not seen since.
    seen = {c["key"] for c in out}
    resolved = sorted(k for k, d in fixed_at.items()
                      if d and k not in seen and now() - d >= timedelta(days=RESOLVE_DAYS) and d >= since - timedelta(days=30))
    pending += [k for k, d in fixed_at.items() if d is None and k not in pending]
    return out, resolved, sorted(pending)


def markdown(project, since, cands, resolved, pending=()):
    lines = ["# 하네스 회고 — %s" % project, "",
             "기간: %s ~ %s · 후보 %d건 (높음 %d)" % (fmt_ts(since), fmt_ts(now()), len(cands),
                                                 sum(c["priority"] == "high" for c in cands)), ""]
    if not cands:
        lines.append("개선 후보 없음.")
    for c in cands:
        mark = "🔴" if c["priority"] == "high" else "🟡"
        lines.append("## %s %s [%s] %s — %d회 · 세션 %d개" % (c["id"], mark, c["key"], c["title"], c["count"], c["sessions_n"]))
        if c["recurred"]:
            lines.append("- ⚠️ 재발: 조치가 %s 에 병합된 뒤 %d회 다시 나타남 → 그때의 조치가 부족했음" % (c["recurred"], c["count_after"]))
        if c["dismissed"]:
            lines.append("- ↪︎ %s 회고에서 '조치 안 함'으로 둔 것 (사유는 .claude/retro/LOG.md)" % c["dismissed"])
        lines.append("- 내용: %s" % c["detail"])
        lines.append("- 고칠 곳(제안): %s" % c["target"])
        lines.append("- 기간: %s ~ %s" % (c["first"], c["last"]))
        for x in c["examples"]:
            lines.append("- 예: `%s`" % x.replace("`", "'").replace("\n", " ⏎ "))
        if c["sessions"]:
            lines.append("- 세션: %s" % ", ".join(s[:8] for s in c["sessions"]))
        for t in c["transcripts"]:
            lines.append("- 기록: %s" % t)
        lines.append("")
    if resolved:
        lines += ["## 지난 조치 효과", ""] + ["- ✅ [%s] 병합 뒤 %d일 넘게 재발 없음" % (k, RESOLVE_DAYS) for k in resolved] + [""]
    if pending:
        lines += ["## 병합 대기 중인 조치", ""] + ["- ⏳ [%s] 아직 대상 브랜치에 병합되지 않아 효과를 재지 않음" % k for k in pending] + [""]
    return "\n".join(lines)


def discover(days):
    since = now() - timedelta(days=days)
    roots = set()
    for e in events():
        ts = parse_ts(e.get("ts"))
        cwd = e.get("cwd") or ""
        if ts and ts >= since and cwd and os.path.isdir(cwd):
            roots.add(cwd)
    found = set()
    for cwd in roots:
        r = project_root(cwd)
        if r and os.path.isfile(os.path.join(r, ".claude", "harness.conf")):
            found.add(r)
    return sorted(found)


def main():
    ap = argparse.ArgumentParser(description="claude-harness retro")
    ap.add_argument("--project", help="project folder (default: the git root of the current folder)")
    ap.add_argument("--since", help="UTC time, e.g. 2026-12-01T00:00:00Z (default: the last retro, else 7 days)")
    ap.add_argument("--days", type=int)
    ap.add_argument("--json", action="store_true")
    ap.add_argument("--auto", action="store_true")
    ap.add_argument("--mark-done", action="store_true")
    ap.add_argument("--discover", type=int, metavar="DAYS")
    a = ap.parse_args()

    if a.discover is not None:
        for r in discover(a.discover):
            print(r)
        return 0

    root = project_root(a.project or os.environ.get("CLAUDE_PROJECT_DIR") or os.getcwd())
    if not root:
        print("git 저장소가 아닙니다", file=sys.stderr)
        return 1
    project = os.path.basename(root)
    sd = state_dir(root)

    if a.mark_done:
        with open(os.path.join(sd, "last"), "w", encoding="utf-8") as fh:
            fh.write(fmt_ts(now()) + "\n")
        try:
            os.remove(os.path.join(sd, "pending.json"))
        except OSError:
            pass
        print("회고 완료 표시: 다음 회고는 %s 부터" % fmt_ts(now()))
        return 0

    if a.since:
        since = parse_ts(a.since)
        if not since:
            print("--since 형식: 2026-12-01T00:00:00Z", file=sys.stderr)
            return 1
    elif a.days:
        since = now() - timedelta(days=a.days)
    else:
        since = since_default(root)

    cands, resolved, pending = analyze(root, since)
    report = os.path.join(sd, now().strftime("%Y%m%d") + ".md")
    with open(report, "w", encoding="utf-8") as fh:
        fh.write(markdown(project, since, cands, resolved, pending) + "\n")

    if a.auto:
        pend = os.path.join(sd, "pending.json")
        old = set()
        try:
            with open(pend, encoding="utf-8") as fh:
                old = set(json.load(fh).get("keys", []))
        except (OSError, ValueError):
            pass
        # Left alone on purpose ("조치 안 함"): in the report, not in notices.
        cands = [c for c in cands if not c.get("dismissed")]
        keys = [c["key"] for c in cands]
        high = sum(c["priority"] == "high" for c in cands)
        new = len([k for k in keys if k not in old])
        if cands:
            with open(pend, "w", encoding="utf-8") as fh:
                json.dump({"project": project, "root": root, "count": len(cands), "high": high, "keys": keys,
                           "report": report, "ts": fmt_ts(now())}, fh, ensure_ascii=False)
        else:
            try:
                os.remove(pend)
            except OSError:
                pass
        print("%d\t%d\t%d\t%s" % (len(cands), high, new, report))
        return 0

    if a.json:
        json.dump({"project": project, "root": root, "since": fmt_ts(since), "report": report,
                   "candidates": cands, "resolved": resolved, "pending_merge": pending}, sys.stdout, ensure_ascii=False, indent=1)
        print()
    else:
        print(markdown(project, since, cands, resolved, pending))
        print("\n(보고서: %s)" % report)
    return 0


if __name__ == "__main__":
    sys.exit(main())
