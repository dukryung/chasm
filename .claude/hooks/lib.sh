#!/usr/bin/env bash
# claude-harness: shared by every hook. Reads the hook input and the project's .claude/harness.conf,
# skips sessions that are not development (the admin-backend assist agent loop, CI jobs where
# asked), records events for the dashboard and tells the dev Telegram chat about problems.
#
# Events: $HARNESS_HOME/events.jsonl (default ~/.claude/harness), one JSON object per line:
#   {"ts","session","project","branch","cwd","event","state","detail","transcript"}
# At 5 MB it rolls over to events-<UTC time>.jsonl; the last 50 such files (~250 MB) are kept, so the
# dashboard's request history goes back that far. The dashboard reads all of them.
#
# Telegram: $HARNESS_HOME/telegram.env with HARNESS_TG_TOKEN and HARNESS_TG_CHAT. Claude cannot
# read that file (deny rule, sandbox, guard.sh).

HARNESS_HOME="${HARNESS_HOME:-$HOME/.claude/harness}"
EVENTS="$HARNESS_HOME/events.jsonl"

mkdir -p "$HARNESS_HOME/state" 2>/dev/null
umask 077

INPUT="$(cat)"
HAVE_JQ=1
command -v jq >/dev/null 2>&1 || HAVE_JQ=0
field() { [ "$HAVE_JQ" = 1 ] && jq -r "$1 // empty" <<<"$INPUT" 2>/dev/null; }

SESSION="$(field .session_id)"
CWD="$(field .cwd)"
PROJECT_DIR="${CLAUDE_PROJECT_DIR:-$CWD}"
TRANSCRIPT="$(field .transcript_path)"

# ---- project settings (.claude/harness.conf) --------------------------------------------------
# Defaults; the project's harness.conf overrides them. See templates/harness.conf.example.
PROTECTED_BRANCHES="dev staging prod main"
CHECKS=()            # "<run dir>|<trigger paths>|<command>": run when a trigger path changed
FORMATTERS=()        # "<path glob>|<command>": after an edit, {} = file, {dir} = its folder
IGNORE_PATHS="docs .claude"   # changes here (and *.md) never trigger checks
SECRET_REGEX='env[^[:space:]'\''"/;|&<>]*\.ya?ml'   # extra to .env / .env.* / telegram.env
SKIP_ENV_VARS="ASSIST_AGENT_LOOP"   # a session with any of these set to 1 is not development
CONF="$PROJECT_DIR/.claude/harness.conf"
# shellcheck disable=SC1090
[ -f "$CONF" ] && . "$CONF"

# Sessions the harness leaves alone: env markers (e.g. admin-backend's agent/run.sh sets
# ASSIST_AGENT_LOOP=1 on its `claude -p` loops).
is_skipped_session() {
  local v
  for v in $SKIP_ENV_VARS; do
    [ "${!v:-}" = 1 ] && return 0
  done
  return 1
}
# Kept for hooks written against the first admin-backend version.
is_assist_loop() { is_skipped_session; }

# CI jobs have their own checks and no dashboard; only guard.sh runs there.
in_ci() { [ -n "${CI:-}" ] || [ -n "${GITLAB_CI:-}" ] || [ -n "${GITHUB_ACTIONS:-}" ]; }

project_name() { basename "$(git -C "$PROJECT_DIR" rev-parse --show-toplevel 2>/dev/null || echo "$PROJECT_DIR")"; }
branch_name() { git -C "$PROJECT_DIR" rev-parse --abbrev-ref HEAD 2>/dev/null; }

# record <event> <state> [detail]
record() {
  [ "$HAVE_JQ" = 1 ] || return 0
  # Roll over at 5 MB into a timestamped archive. mkdir is the lock: of two hooks at once only one
  # rolls, and it checks the size again inside the lock.
  if [ -f "$EVENTS" ] && [ "$(wc -c <"$EVENTS" 2>/dev/null || echo 0)" -gt 5242880 ] \
    && mkdir "$HARNESS_HOME/.rotate.lock" 2>/dev/null; then
    if [ "$(wc -c <"$EVENTS" 2>/dev/null || echo 0)" -gt 5242880 ]; then
      mv -f "$EVENTS" "$HARNESS_HOME/events-$(date -u +%Y%m%dT%H%M%SZ).jsonl" 2>/dev/null
      # keep the newest 50 archives
      ls -1 "$HARNESS_HOME"/events-*.jsonl 2>/dev/null | sort -r | tail -n +51 | while read -r old; do rm -f "$old"; done
    fi
    rmdir "$HARNESS_HOME/.rotate.lock" 2>/dev/null
  fi
  jq -cn \
    --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    --arg session "$SESSION" \
    --arg project "$(project_name)" \
    --arg branch "$(branch_name)" \
    --arg cwd "$CWD" \
    --arg event "$1" \
    --arg state "$2" \
    --arg detail "${3:-}" \
    --arg transcript "$TRANSCRIPT" \
    '{ts:$ts,session:$session,project:$project,branch:$branch,cwd:$cwd,event:$event,state:$state,detail:$detail,transcript:$transcript}' \
    >>"$EVENTS" 2>/dev/null
}

# notify <text>: the dev chat, when configured. Never fails the hook.
notify() {
  local conf="$HARNESS_HOME/telegram.env"
  [ -f "$conf" ] || return 0
  (
    # shellcheck disable=SC1090
    . "$conf"
    [ -n "${HARNESS_TG_TOKEN:-}" ] && [ -n "${HARNESS_TG_CHAT:-}" ] || exit 0
    curl -s -m 10 -o /dev/null "https://api.telegram.org/bot${HARNESS_TG_TOKEN}/sendMessage" \
      --data-urlencode "chat_id=${HARNESS_TG_CHAT}" \
      --data-urlencode "text=$1" \
      --data-urlencode "disable_web_page_preview=true"
  ) >/dev/null 2>&1 || true
}

short_session() { printf '%s' "${SESSION:0:8}"; }
