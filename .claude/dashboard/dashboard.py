#!/usr/bin/env python3
"""Local dashboard of the Claude Code dev sessions, from the events the harness hooks record.

    python3 dashboard.py               # http://127.0.0.1:7777
    python3 dashboard.py --port 8000

It only listens on 127.0.0.1, answers only Host 127.0.0.1/localhost (DNS rebinding), and only reads
the event files under ~/.claude/harness (HARNESS_HOME to move it). One dashboard shows every project.

Two views:
  - 진행 중 세션: one card per session; its nodes are the stages of the session's latest request.
  - 전체 요청 기록: every request (one user prompt and what followed) of every session, newest first,
    paginated, with its own nodes and merge requests: what was asked and how it ended.
Stage nodes: 요청 → 구현 → 검사 → 리뷰 → 커밋 → push → MR → CI → 병합

CI and 병합 come from the GitLab API when ~/.claude/harness/gitlab.env holds HARNESS_GITLAB_URL
(e.g. https://gitlab.hessegg.com) and HARNESS_GITLAB_TOKEN (read_api). The token is only ever sent
to that exact host. Open merge requests are asked again after a minute; merged or closed ones are
final and kept in mr-cache.json, so a long history costs no API calls.

While it runs it also tells the dev Telegram chat (harness/telegram.env) about a session that has
waited for a person for more than 5 minutes and about failed CI pipelines. "Needs a person" and
errors are sent by the hooks themselves, so they arrive even when the dashboard is not running.
"""
import argparse
import glob
import json
import os
import re
import threading
import time
import urllib.parse
import urllib.request
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

HOME = os.environ.get("HARNESS_HOME", os.path.expanduser("~/.claude/harness"))
EVENTS = os.path.join(HOME, "events.jsonl")
MR_CACHE_FILE = os.path.join(HOME, "mr-cache.json")
WAIT_ALERT_AFTER = 5 * 60   # seconds a session waits for a person before Telegram
STALE_AFTER = 30 * 60       # seconds of silence after which "working" looks stuck
SHOW_HOURS = 48             # sessions active within this window are listed as live
PAGE_SIZE = 20

# Events that only add to the timeline and the nodes; they do not change the session's state.
SIDE_EVENTS = {"Commit", "Push", "MR", "Review", "Summary"}
COMMIT_RE = re.compile(r"^\[[^\]]+ [0-9a-f]{7,}\]\s*")
SIDE_STATES = {"blocked"}
URL_RE = re.compile(r"^https://[^\s\"'<>]+$")
EDIT_PREFIXES = ("Edit ", "Write ", "NotebookEdit ")


def parse_ts(s):
    return datetime.strptime(s, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc).timestamp()


# ---- events (current file, rolled-over archives, legacy .1), parsed once per file change ----
_file_cache = {}  # path -> ((mtime, size), [events])


def event_files():
    archives = sorted(glob.glob(os.path.join(HOME, "events-*.jsonl")))
    return [p for p in [EVENTS + ".1"] + archives + [EVENTS] if os.path.exists(p)]


def read_file(path):
    try:
        st = os.stat(path)
    except FileNotFoundError:
        return []
    key = (st.st_mtime, st.st_size)
    hit = _file_cache.get(path)
    if hit and hit[0] == key:
        return hit[1]
    out = []
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line:
                continue
            try:
                e = json.loads(line)
                e["t"] = parse_ts(e["ts"])
                out.append(e)
            except (ValueError, KeyError):
                continue
    _file_cache[path] = (key, out)
    return out


def load_events():
    out = []
    for p in event_files():
        out.extend(read_file(p))
    out.sort(key=lambda e: e["t"])
    return out


# ---- GitLab: CI and merge state of merge requests --------------------------------------------
GITLAB_TTL = 60          # seconds an open merge request's state is reused before asking again
_mr_cache = {}           # url -> (fetched_at, info or None)
_mr_lock = threading.Lock()
MR_RE = re.compile(r"^(https://[^/\s]+)/(.+?)/-/merge_requests/(\d+)$")
FINAL = ("merged", "closed")


def _load_final():
    try:
        with open(MR_CACHE_FILE, encoding="utf-8") as f:
            return {k: v for k, v in json.load(f).items() if v.get("state") in FINAL}
    except (FileNotFoundError, ValueError):
        return {}


_final = _load_final()   # url -> info of merged/closed merge requests (never asked again)


def _save_final():
    tmp = MR_CACHE_FILE + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(_final, f, ensure_ascii=False)
    os.chmod(tmp, 0o600)
    os.replace(tmp, MR_CACHE_FILE)


def gitlab_conf():
    conf = {}
    try:
        with open(os.path.join(HOME, "gitlab.env"), encoding="utf-8") as f:
            for line in f:
                if "=" in line and not line.lstrip().startswith("#"):
                    k, v = line.strip().split("=", 1)
                    conf[k.strip()] = v.strip().strip('"').strip("'")
    except FileNotFoundError:
        return None
    url = conf.get("HARNESS_GITLAB_URL", "").rstrip("/")
    if conf.get("HARNESS_GITLAB_TOKEN") and url.startswith("https://"):
        return {"url": url, "token": conf["HARNESS_GITLAB_TOKEN"]}
    return None


def fetch_mr(url, conf):
    """The merge request's state from the GitLab API, or None. Only for the configured host."""
    m = MR_RE.match(url or "")
    if not m or m.group(1).lower() != conf["url"].lower():
        return None  # never send the token to another host
    api = f"{conf['url']}/api/v4/projects/{urllib.parse.quote(m.group(2), safe='')}/merge_requests/{m.group(3)}"
    req = urllib.request.Request(api, headers={"PRIVATE-TOKEN": conf["token"]})
    with urllib.request.urlopen(req, timeout=10) as r:
        d = json.load(r)
    pipe = d.get("head_pipeline") or d.get("pipeline") or {}
    return {"state": d.get("state"), "merged_at": d.get("merged_at"), "title": d.get("title"),
            "merge_status": d.get("detailed_merge_status") or d.get("merge_status"),
            "pipeline": pipe.get("status"), "pipeline_id": pipe.get("id"), "pipeline_url": pipe.get("web_url")}


def mr_status(url):
    """State of a merge request (None when GitLab is not configured or the link is not its MR)."""
    if url in _final:
        return _final[url]
    conf = gitlab_conf()
    if not conf or not MR_RE.match(url or ""):
        return None
    with _mr_lock:
        hit = _mr_cache.get(url)
        if hit and time.time() - hit[0] < GITLAB_TTL:
            return hit[1]
    try:
        info = fetch_mr(url, conf)
    except Exception:
        info = hit[1] if hit else None  # keep the last known state on a network error
    with _mr_lock:
        _mr_cache[url] = (time.time(), info)
        if info and info.get("state") in FINAL:
            _final[url] = info
            try:
                _save_final()
            except OSError:
                pass
    return info


# ---- nodes -----------------------------------------------------------------------------------
def node(key, label, status, text="", detail="", link=""):
    return {"key": key, "label": label, "status": status, "text": text, "detail": detail,
            "link": link if URL_RE.match(link or "") else ""}


def mr_label(url):
    num = re.search(r"/(\d+)$", url or "")
    return ("!" + num.group(1)) if num else "MR"


def mr_view(url, live=True):
    """One merge request as the pages show it."""
    info = mr_status(url) if live else _final.get(url)
    v = {"url": url if URL_RE.match(url or "") else "", "label": mr_label(url), "state": "", "ci": "",
         "pipeline_url": "", "title": ""}
    if info:
        v.update(state=info.get("state") or "", ci=info.get("pipeline") or "", title=info.get("title") or "",
                 pipeline_url=info.get("pipeline_url") if URL_RE.match(info.get("pipeline_url") or "") else "")
    return v


CI_MAP = {"success": ("done", "통과"), "failed": ("error", "실패"), "running": ("active", "실행 중"),
          "pending": ("active", "대기"), "created": ("active", "생성"), "canceled": ("fail", "취소"),
          "skipped": ("skip", "건너뜀"), "manual": ("wait", "수동 실행 대기")}


def build_nodes(seg, state, mrs):
    """Stage nodes of one request (the events from its UserPromptSubmit on).

    state: the request's own end state (for the latest request, the session's state).
    mrs:   mr_view() of the merge requests the request created.
    status of a node: done · active · wait · fail · error · warn · blocked · skip · todo
    """
    tools = [e for e in seg if e.get("event") == "PostToolUse"]
    edits = [e for e in tools if project_edit(e)]
    stops = [e for e in seg if e.get("event") == "Stop"]
    blocked = [e for e in seg if e.get("state") == "blocked"]
    commits = [e for e in seg if e.get("event") == "Commit"]
    pushes = [e for e in seg if e.get("event") == "Push"]
    reviews = [e for e in seg if e.get("event") == "Review"]
    req = next((e for e in seg if e.get("event") == "UserPromptSubmit"), None)
    last = seg[-1] if seg else {}

    nodes = [node("request", "요청", "done", "", (req or {}).get("detail", ""))]

    tool_text = f"도구 {len(tools)}회" + (f" · 수정 {len(edits)}" if edits else "")
    if state == "waiting":
        impl = node("impl", "구현", "wait", "사람 대기", last.get("detail", ""))
    elif state == "error":
        impl = node("impl", "구현", "error", "오류로 멈춤", last.get("detail", ""))
    elif not tools and (stops or state not in ("working", "started", "stale")):
        impl = node("impl", "구현", "skip", "답변만")
    elif stops or state not in ("working", "started", "stale"):
        impl = node("impl", "구현", "done", tool_text, "\n".join(e.get("detail", "") for e in tools[-15:]))
    else:
        impl = node("impl", "구현", "active", tool_text or "시작", (tools[-1].get("detail", "") if tools else ""))
    if blocked:
        impl["text"] += f" · 차단 {len(blocked)}"
        impl["detail"] = (impl["detail"] + "\n\n차단됨:\n" + "\n".join(e.get("detail", "") for e in blocked[-5:])).strip()
    nodes.append(impl)

    if stops:
        # The latest stop that ran checks; a later "nothing changed" stop does not hide it.
        ran = [e for e in stops if e.get("detail") or e.get("state") != "done"]
        s = ran[-1] if ran else stops[-1]
        retries = sum(1 for e in stops if e.get("state") == "fixing")
        if s.get("state") == "needs_human":
            chk = node("check", "검사", "error", "사람 필요", s.get("detail", ""))
        elif s.get("state") == "fixing":
            chk = node("check", "검사", "fail", "실패 · 고치는 중", s.get("detail", ""))
        elif s.get("detail"):
            chk = node("check", "검사", "done", "통과" + (f" (재시도 {retries})" if retries else ""), s.get("detail", ""))
        else:
            chk = node("check", "검사", "skip", "변경 없음")
    else:
        chk = node("check", "검사", "todo")
    nodes.append(chk)

    if reviews:
        r = reviews[-1].get("detail", "")
        nodes.append(node("review", "리뷰", "warn" if "high" in r else "done", r.replace("위험도:", "").strip(), r))
    else:
        nodes.append(node("review", "리뷰", "todo"))

    nodes.append(node("commit", "커밋", "done", f"{len(commits)}개", "\n".join(e.get("detail", "") for e in commits))
                 if commits else node("commit", "커밋", "todo"))
    push_blocked = [e for e in blocked if "push" in (e.get("detail") or "")]
    if pushes:
        nodes.append(node("push", "push", "done", ", ".join(dict.fromkeys(e.get("detail", "") for e in pushes)),
                          "\n".join(e.get("detail", "") for e in pushes)))
    elif push_blocked:
        nodes.append(node("push", "push", "blocked", "차단됨", push_blocked[-1].get("detail", "")))
    else:
        nodes.append(node("push", "push", "todo"))

    if mrs:
        nodes.append(node("mr", "MR", "done", " · ".join(m["label"] for m in mrs),
                          "\n".join(m["url"] for m in mrs), mrs[-1]["url"]))
        known = [m for m in mrs if m["state"]]
        if not known:
            hint = "" if gitlab_conf() else "gitlab.env 없음"
            nodes.append(node("ci", "CI", "todo", hint))
            nodes.append(node("merge", "병합", "todo"))
        else:
            # CI: the worst pipeline wins (failed > running > ... > success)
            rank = ["error", "fail", "active", "wait", "todo", "skip", "done"]
            cis = [CI_MAP.get(m["ci"], ("todo", "파이프라인 없음" if not m["ci"] else m["ci"])) for m in known]
            st, txt = min(cis, key=lambda c: rank.index(c[0]))
            if len(known) > 1:
                txt = f"{sum(1 for c in cis if c[0] == 'done')}/{len(known)} 통과" if st == "done" else txt
            detail = "\n".join(f"{m['label']}: {m['ci'] or '없음'} {m['pipeline_url']}" for m in known)
            nodes.append(node("ci", "CI", st, txt, detail, next((m["pipeline_url"] for m in known if m["pipeline_url"]), "")))
            merged = sum(1 for m in known if m["state"] == "merged")
            closed = sum(1 for m in known if m["state"] == "closed")
            opened = len(known) - merged - closed
            mdetail = "\n".join(f"{m['label']}: {m['state']}" for m in known)
            if opened == 0 and merged:
                nodes.append(node("merge", "병합", "done", "병합됨" if len(known) == 1 else f"{merged}개 병합", mdetail))
            elif opened == 0:
                nodes.append(node("merge", "병합", "skip", "닫힘", mdetail))
            else:
                ready = all(m["ci"] == "success" for m in known if m["state"] == "opened")
                nodes.append(node("merge", "병합", "wait" if ready else "todo",
                                  ("병합 가능" if ready else "검토·병합 대기") + (f" ({merged}/{len(known)})" if merged else ""), mdetail))
    else:
        nodes.append(node("mr", "MR", "todo"))
        nodes.append(node("ci", "CI", "todo"))
        nodes.append(node("merge", "병합", "todo"))

    # A stage left undone before a later finished one was skipped.
    seen_done = False
    for n in reversed(nodes):
        if n["status"] in ("done", "warn", "blocked"):
            seen_done = True
        elif n["status"] == "todo" and seen_done:
            n["status"] = "skip"
            n["text"] = n["text"] or "건너뜀"
    return nodes


def work_title(seg, mrs):
    """What a request did, in one line, and where that came from.

    Priority: merge request title > commit subjects > Claude's own summary of the turn >
    the files it edited > the prompt (only when nothing else is known yet).
    Returns (title, source) with source in mr · commit · answer · files · prompt.
    """
    titles = [e.get("detail", "") for e in seg if e.get("event") == "Summary" and e.get("state") == "mr" and e.get("detail")]
    titles += [m.get("title") for m in mrs if m.get("title")]
    titles = list(dict.fromkeys(t for t in titles if t))
    if titles:
        return " · ".join(titles[:2]) + (f" 외 {len(titles) - 2}" if len(titles) > 2 else ""), "mr"
    commits = list(dict.fromkeys(COMMIT_RE.sub("", e.get("detail", "")) for e in seg if e.get("event") == "Commit"))
    commits = [c for c in commits if c]
    if commits:
        return " · ".join(commits[-2:]) + (f" 외 {len(commits) - 2}" if len(commits) > 2 else ""), "commit"
    answers = [e.get("detail", "") for e in seg if e.get("event") == "Summary" and e.get("state") == "answer" and e.get("detail")]
    if answers:
        return answers[-1], "answer"
    files = list(dict.fromkeys(os.path.basename(e.get("detail", "").split(" ", 1)[-1]) for e in seg
                               if project_edit(e)))
    if files:
        doing = "" if any(e.get("event") == "Stop" for e in seg) else " 중"
        return f"파일 {len(files)}개 수정{doing}: " + ", ".join(files[:4]) + (" …" if len(files) > 4 else ""), "files"
    prompt = next((e.get("detail", "") for e in seg if e.get("event") == "UserPromptSubmit"), "")
    return prompt or "(요청 전)", "prompt"


# ---- sessions and requests -------------------------------------------------------------------
def segment_state(seg):
    """How a finished request ended: the last state-changing event in it."""
    st = "started"
    for e in seg:
        if e.get("event") in SIDE_EVENTS or e.get("state") in SIDE_STATES:
            continue
        st = e.get("state") or st
    return st


def group_sessions(events):
    by = {}
    for e in events:
        sid = e.get("session") or "?"
        s = by.setdefault(sid, {"session": sid, "project": e.get("project", ""), "branch": e.get("branch", ""),
                                "started": e["t"], "last": e["t"], "state": "started", "since": e["t"],
                                "task": "", "detail": "", "events": []})
        s["last"] = e["t"]
        s["branch"] = e.get("branch") or s["branch"]
        s["project"] = e.get("project") or s["project"]
        s["events"].append(e)
        if e.get("event") in SIDE_EVENTS or e.get("state") in SIDE_STATES:
            continue
        if e.get("event") == "UserPromptSubmit" and e.get("detail"):
            s["task"] = e["detail"]
        st = e.get("state", "")
        if st != s["state"]:
            s["since"] = e["t"]
        s["state"] = st
        if st in ("fixing", "needs_human", "error", "waiting", "done"):
            s["detail"] = e.get("detail", "")
    return by


def segments(s):
    evs = s["events"]
    starts = [i for i, e in enumerate(evs) if e.get("event") == "UserPromptSubmit"]
    if not starts:
        return [(0, evs)] if evs else []
    return [(a, evs[a:b]) for a, b in zip(starts, starts[1:] + [len(evs)])]


def project_edit(e):
    """An edit of a file in the session's project (not notes, memory or scratch files elsewhere)."""
    d = e.get("detail") or ""
    if e.get("event") != "PostToolUse" or not d.startswith(EDIT_PREFIXES):
        return False
    path = d.split(" ", 1)[-1]
    cwd = (e.get("cwd") or "").rstrip("/")
    return not (path.startswith("/") and cwd and not path.startswith(cwd + "/"))


def is_code(seg):
    """The request changed code: it edited project files, or committed, pushed or opened a merge request."""
    return any(project_edit(e) or e.get("event") in ("Commit", "Push", "MR") for e in seg)


def seg_mrs(seg):
    return list(dict.fromkeys(e.get("detail", "") for e in seg if e.get("event") == "MR" and e.get("detail")))


def all_requests(now=None, live_mr=False):
    """Every request of every session, newest first (no nodes yet: built per page)."""
    now = now or time.time()
    out = []
    for s in group_sessions(load_events()).values():
        segs = segments(s)
        for i, (_, seg) in enumerate(segs):
            latest = i == len(segs) - 1
            state = session_state(s, now) if latest else segment_state(seg)
            if not latest and state in ("working", "started", "waiting", "stale"):
                state = "ended"  # a later request followed, so this one stopped there
            edits = any(project_edit(e) for e in seg)
            side = any(e.get("event") in ("Commit", "Push", "MR") for e in seg)
            out.append({
                "id": f"{s['session']}:{i}", "session": s["session"], "project": s["project"],
                "branch": next((e.get("branch") for e in reversed(seg) if e.get("branch")), s["branch"]),
                "ts": seg[0]["ts"], "t": seg[0]["t"], "end": seg[-1]["t"],
                "task": next((e.get("detail", "") for e in seg if e.get("event") == "UserPromptSubmit"), "(요청 전)"),
                "title": "", "title_src": "",
                "state": state, "code": edits or side, "mrs": seg_mrs(seg), "_seg": seg,
            })
    out.sort(key=lambda r: -r["t"])
    return out


def session_state(s, now):
    st = s["state"]
    if st == "working" and now - s["last"] > STALE_AFTER:
        st = "stale"
    return st


def sessions(now=None):
    now = now or time.time()
    out = []
    for s in group_sessions(load_events()).values():
        if now - s["last"] > SHOW_HOURS * 3600 and s["state"] not in ("needs_human", "error"):
            continue
        s["state"] = session_state(s, now)
        segs = [sg for _, sg in segments(s)]
        # The card shows the session's work, not its conversation: the request in progress when it
        # is using tools, else the latest request that changed code (edits, commits, pushes, MRs).
        # Questions answered after it only add a note; a session without any work says so.
        latest = segs[-1] if segs else []
        active = s["state"] in ("working", "started", "waiting", "fixing", "stale", "needs_human", "error")
        work = [i for i, sg in enumerate(segs) if is_code(sg)]
        if latest and (is_code(latest) or (active and any(e.get("event") == "PostToolUse" for e in latest))):
            pick, state = len(segs) - 1, s["state"]
        elif work:
            pick = work[-1]
            state = segment_state(segs[pick])
            state = "done" if state in ("working", "started", "waiting", "stale", "idle") else state
        else:
            pick, state = len(segs) - 1, s["state"]
        seg = segs[pick] if segs else []
        seg_views = [mr_view(u) for u in seg_mrs(seg)]
        s["nodes"] = build_nodes(seg, state, seg_views)
        if seg and is_code(seg):
            s["title"], s["title_src"] = work_title(seg, seg_views)
        elif seg and pick == len(segs) - 1 and active and any(e.get("event") == "PostToolUse" for e in seg):
            tool = next(e.get("detail", "") for e in reversed(seg) if e.get("event") == "PostToolUse")
            s["title"], s["title_src"] = "작업 중 — 지금: " + tool, "now"
        else:
            s["title"], s["title_src"] = f"코드 작업 없음 · 질문·답변 {len(segs)}건", "qa"
        s["after"] = len(segs) - 1 - pick if segs else 0  # questions answered after the work shown
        all_mrs = list(dict.fromkeys(u for sg in segs for u in seg_mrs(sg)))
        views = [mr_view(u) for u in all_mrs]
        s["mrs"] = {"total": len(views), "merged": sum(1 for v in views if v["state"] == "merged"),
                    "open": sum(1 for v in views if v["state"] == "opened"),
                    "failed": sum(1 for v in views if v["ci"] == "failed" and v["state"] == "opened"),
                    "items": views}
        s["requests"] = len(segs)
        s["work_requests"] = len(work)
        s["timeline"] = [{"ts": e["ts"], "event": e.get("event"), "state": e.get("state"),
                          "detail": e.get("detail", "")} for e in s["events"][-80:]]
        del s["events"]
        s["age"] = int(now - s["since"])
        s["idle"] = int(now - s["last"])
        out.append(s)
    order = {"needs_human": 0, "error": 1, "waiting": 2, "fixing": 3, "stale": 4, "working": 5,
             "started": 6, "done": 7, "idle": 8, "ended": 9}
    out.sort(key=lambda s: (order.get(s["state"], 5), -s["last"]))
    return out


def period(rng, now=None):
    """(start, end, label) of a briefing period in local time: today, yesterday or the last 7 days."""
    now = now or time.time()
    lt = time.localtime(now)
    midnight = time.mktime((lt.tm_year, lt.tm_mon, lt.tm_mday, 0, 0, 0, 0, 0, -1))
    if rng == "yesterday":
        return midnight - 86400, midnight, "어제"
    if rng == "7d":
        return midnight - 6 * 86400, now + 1, "최근 7일"
    return midnight, now + 1, "오늘"


def briefing(rng="today", project="", now=None):
    """What was done in a period, grouped the way a person reads a status report.

    Sections: problems (needs a person, CI failed, error) · waiting (open MRs, work in progress) ·
    uncommitted (files edited, nothing committed, request over) · done (merged MRs, commits without
    an MR) · harness activity (refused commands, checks that failed and were fixed) · questions.
    A request belongs to the period when it was active in it.
    """
    start, end, label = period(rng, now)
    reqs = [r for r in all_requests(now) if r["end"] >= start and r["t"] < end]
    if project:
        reqs = [r for r in reqs if r["project"] == project]
    projects = sorted({r["project"] for r in all_requests(now) if r["project"]})

    def item(r, views, note=""):
        title, src = work_title(r["_seg"], views)
        return {"project": r["project"], "branch": r["branch"], "title": title, "title_src": src,
                "session": r["session"], "ts": r["ts"], "end": r["end"], "note": note,
                "mrs": views, "state": r["state"]}

    sec = {"problem": [], "waiting": [], "uncommitted": [], "done": []}
    # Edits a later request of the same session committed are not forgotten work.
    shipped_after = {}
    for r in all_requests(now):
        if any(e.get("event") in ("Commit", "Push", "MR") for e in r["_seg"]):
            i = int(r["id"].rsplit(":", 1)[1])
            shipped_after[r["session"]] = max(shipped_after.get(r["session"], -1), i)
    questions = 0
    commits = merged = opened = fixed = needs = 0
    for r in reqs:
        seg = r["_seg"]
        views = [mr_view(u) for u in r["mrs"]]
        if not is_code(seg):
            questions += 1
            continue
        n_commits = sum(1 for e in seg if e.get("event") == "Commit")
        commits += n_commits
        merged += sum(1 for v in views if v["state"] == "merged")
        opened += sum(1 for v in views if v["state"] == "opened")
        stops = [e for e in seg if e.get("event") == "Stop"]
        retried = any(e.get("state") == "fixing" for e in stops)
        if retried and stops and stops[-1].get("state") == "done":
            fixed += 1
        ci_failed = [v for v in views if v["ci"] == "failed" and v["state"] == "opened"]
        if r["state"] in ("needs_human", "error") or ci_failed:
            needs += 1
            why = "CI 실패" if ci_failed else ("검사 실패 — 사람 필요" if r["state"] == "needs_human" else "오류로 멈춤")
            sec["problem"].append(item(r, views, why))
        elif views and not any(v["state"] for v in views):
            sec["waiting"].append(item(r, views, "MR 상태 모름 (GitLab 연결 없음)"))
        elif any(v["state"] == "opened" for v in views):
            ready = all(v["ci"] == "success" for v in views if v["state"] == "opened")
            sec["waiting"].append(item(r, views, "병합 가능" if ready else "검토·병합 대기"))
        elif r["state"] in ("working", "started", "waiting", "fixing", "stale"):
            sec["waiting"].append(item(r, views, {"waiting": "사람 대기", "fixing": "검사 실패 · 고치는 중",
                                                  "stale": "응답 없음"}.get(r["state"], "진행 중")))
        elif views:
            sec["done"].append(item(r, views, "병합" if all(v["state"] == "merged" for v in views) else "닫힘"))
        elif n_commits:
            sec["done"].append(item(r, views, "커밋 (MR 없음)"))
        elif shipped_after.get(r["session"], -1) > int(r["id"].rsplit(":", 1)[1]):
            continue  # committed by a later request of the session
        else:
            sec["uncommitted"].append(item(r, views, "수정만 하고 커밋 안 함"))
    for k in sec:
        sec[k].sort(key=lambda x: (x["project"], -x["end"]))

    events = [e for e in load_events() if start <= e["t"] < end and (not project or e.get("project") == project)]
    blocked = [e.get("detail", "") for e in events if e.get("state") == "blocked"]
    blocks = {"비밀값": sum("비밀값" in b for b in blocked), "보호 브랜치": sum("push" in b and "force" not in b for b in blocked),
              "force push": sum("force" in b for b in blocked)}
    blocks["기타"] = len(blocked) - sum(blocks.values())
    work = sum(1 for r in reqs if is_code(r["_seg"]))
    return {"range": rng, "label": label, "start": start, "end": min(end, (now or time.time())),
            "projects": projects, "project": project,
            "stats": {"work": work, "questions": questions, "mrs": merged + opened, "merged": merged, "opened": opened,
                      "commits": commits, "fixed": fixed, "needs": needs, "blocked": len(blocked)},
            "blocks": {k: v for k, v in blocks.items() if v}, "sections": sec}


def request_page(page=1, size=PAGE_SIZE, project="", kind="code", status="", q=""):
    """One page of the request history, with nodes and merge request states for its rows only."""
    rows = all_requests()
    projects = sorted({r["project"] for r in rows if r["project"]})
    if project:
        rows = [r for r in rows if r["project"] == project]
    if kind == "code":
        rows = [r for r in rows if r["code"]]
    if q:
        ql = q.lower()
        rows = [r for r in rows if ql in r["task"].lower() or ql in (r["branch"] or "").lower()
                or ql in work_title(r["_seg"], [_final.get(u, {}) for u in r["mrs"]])[0].lower()
                or r["session"].lower().startswith(ql) or any(ql in u.lower() for u in r["mrs"])]
    if status:
        def st(r):
            views = [mr_view(u) for u in r["mrs"]]
            if r["state"] in ("needs_human", "error") or any(v["ci"] == "failed" and v["state"] == "opened" for v in views):
                return "problem"
            if views and all(v["state"] == "merged" for v in views):
                return "merged"
            if r["state"] in ("working", "started", "waiting", "fixing", "stale") or any(v["state"] == "opened" for v in views):
                return "open"
            return "done"
        rows = [r for r in rows if st(r) == status]
    total = len(rows)
    pages = max(1, -(-total // size))
    page = min(max(1, page), pages)
    items = []
    for r in rows[(page - 1) * size: page * size]:
        views = [mr_view(u) for u in r["mrs"]]
        r = dict(r)
        seg = r.pop("_seg")
        r["nodes"] = build_nodes(seg, r["state"], views)
        r["title"], r["title_src"] = work_title(seg, views)
        r["mr_items"] = views
        r["duration"] = int(r["end"] - r["t"])
        items.append(r)
    return {"page": page, "pages": pages, "total": total, "size": size, "projects": projects, "items": items}


# ---- Telegram --------------------------------------------------------------------------------
def telegram_conf():
    conf = {}
    try:
        with open(os.path.join(HOME, "telegram.env"), encoding="utf-8") as f:
            for line in f:
                if "=" in line and not line.lstrip().startswith("#"):
                    k, v = line.strip().split("=", 1)
                    conf[k.strip()] = v.strip().strip('"').strip("'")
    except FileNotFoundError:
        return None
    if conf.get("HARNESS_TG_TOKEN") and conf.get("HARNESS_TG_CHAT"):
        return conf
    return None


def send(text):
    conf = telegram_conf()
    if not conf:
        return
    data = urllib.parse.urlencode({"chat_id": conf["HARNESS_TG_CHAT"], "text": text,
                                   "disable_web_page_preview": "true"}).encode()
    try:
        urllib.request.urlopen(f"https://api.telegram.org/bot{conf['HARNESS_TG_TOKEN']}/sendMessage", data, timeout=10)
    except Exception:
        pass


def watch():
    told = set()  # (session, since) of waits told; ("ci", url, pipeline id) of CI failures told
    while True:
        try:
            for s in sessions():
                key = (s["session"], s["since"])
                if s["state"] == "waiting" and s["age"] >= WAIT_ALERT_AFTER and key not in told:
                    told.add(key)
                    send(f"🟡 [{s['project']}] {s['age'] // 60}분째 사람을 기다림 — 세션 {s['session'][:8]} ({s['branch']})\n"
                         f"{s['detail'][:200]}\n▶ claude --resume {s['session']}")
                for m in s["mrs"]["items"]:
                    if m["ci"] == "failed" and m["state"] == "opened":
                        info = mr_status(m["url"]) or {}
                        ck = ("ci", m["url"], info.get("pipeline_id"))
                        if ck not in told:
                            told.add(ck)
                            send(f"🔴 [{s['project']}] CI 실패 — {m['url']}\n파이프라인: {m['pipeline_url'] or '-'}\n"
                                 f"▶ claude --resume {s['session']}")
        except Exception:
            pass
        time.sleep(30)


# ---- HTTP -------------------------------------------------------------------------------------
PAGE = os.path.join(os.path.dirname(os.path.abspath(__file__)), "index.html")


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send_body(self, code, ctype, body):
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def send_json(self, obj):
        self.send_body(200, "application/json; charset=utf-8", json.dumps(obj, ensure_ascii=False).encode())

    def do_GET(self):
        # DNS rebinding: a web page cannot reach 127.0.0.1 under its own host name.
        host = (self.headers.get("Host") or "").lower()
        if host not in (f"127.0.0.1:{self.server.server_port}", f"localhost:{self.server.server_port}"):
            self.send_body(403, "text/plain", b"forbidden host")
            return
        u = urllib.parse.urlparse(self.path)
        qs = urllib.parse.parse_qs(u.query)
        arg = lambda k, d="": (qs.get(k) or [d])[0]
        if u.path == "/api/sessions":
            self.send_json({"now": time.time(), "telegram": telegram_conf() is not None,
                            "gitlab": gitlab_conf() is not None, "sessions": sessions()})
        elif u.path == "/api/requests":
            try:
                page = int(arg("page", "1"))
            except ValueError:
                page = 1
            kind = arg("kind", "code")
            status = arg("status", "")
            self.send_json(request_page(page=page, project=arg("project")[:200],
                                        kind=kind if kind in ("code", "all") else "code",
                                        status=status if status in ("problem", "open", "merged", "done") else "",
                                        q=arg("q")[:200]))
        elif u.path == "/api/briefing":
            rng = arg("range", "today")
            self.send_json(briefing(rng if rng in ("today", "yesterday", "7d") else "today", project=arg("project")[:200]))
        elif u.path in ("/", "/index.html"):
            with open(PAGE, "rb") as f:
                self.send_body(200, "text/html; charset=utf-8", f.read())
        else:
            self.send_body(404, "text/plain", b"not found")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=7777)
    args = ap.parse_args()
    threading.Thread(target=watch, daemon=True).start()
    srv = ThreadingHTTPServer(("127.0.0.1", args.port), Handler)
    print(f"개발 세션 대시보드: http://127.0.0.1:{args.port}  (기록: {HOME})")
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
