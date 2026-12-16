#!/usr/bin/env bash
# record.sh <hook event>: write the session's state and progress for the dashboard. Never blocks.
# Besides the hook events it notices, from the commands Claude runs: commits, pushes, merge/pull
# request links and titles, and the reviewer subagent's risk level. At Stop it records a one-line
# summary of the turn (Summary event) from Claude's final message, so the dashboard can title a
# request by what was done instead of by the prompt.
. "$(dirname "$0")/lib.sh"
is_skipped_session && exit 0
in_ci && exit 0

case "$1" in
  SessionStart)
    # The commit the session starts on: verify.sh checks everything changed since, committed or not.
    if [ -n "$SESSION" ] && [ ! -f "$HARNESS_HOME/state/$SESSION.base" ]; then
      git -C "$PROJECT_DIR" rev-parse HEAD >"$HARNESS_HOME/state/$SESSION.base" 2>/dev/null
    fi
    record SessionStart started "$(field .source)"
    # Retro candidates waiting for review (retro/daily.sh writes them): tell the person and Claude
    # on a fresh session. Nothing is applied without the person; /retro asks first.
    # Same folder name as retro.py's project_id: <name>-<first 6 of sha1(real path of the root)>.
    root="$(cd "$(git -C "$PROJECT_DIR" rev-parse --show-toplevel 2>/dev/null || echo "$PROJECT_DIR")" 2>/dev/null && pwd -P)"
    pend="$HARNESS_HOME/retro/$(basename "$root")-$(printf %s "$root" | shasum | cut -c1-6)/pending.json"
    case "$(field .source)" in startup | clear | "") ;; *) pend="" ;; esac
    if [ -n "$pend" ] && [ -f "$pend" ] && [ "$HAVE_JQ" = 1 ]; then
      n="$(jq -r '.count // 0' "$pend" 2>/dev/null)"; hi="$(jq -r '.high // 0' "$pend" 2>/dev/null)"
      rep="$(jq -r '.report // ""' "$pend" 2>/dev/null)"
      if [ "${n:-0}" -gt 0 ] 2>/dev/null; then
        jq -cn --arg m "🔁 하네스 회고: 개선 후보 ${n}건(높음 ${hi})이 검토를 기다립니다 — /retro" \
          --arg c "하네스 회고 대기: 개선 후보 ${n}건(높음 ${hi}), 보고서 ${rep}. 사용자가 /retro 를 실행하면 검토한다. 지금 요청과 관계없으면 따로 언급하지 않는다." \
          '{systemMessage:$m, hookSpecificOutput:{hookEventName:"SessionStart", additionalContext:$c}}'
      fi
    fi
    ;;
  UserPromptSubmit)
    # The first line of the request, short: what the session is working on.
    record UserPromptSubmit working "$(field .prompt | head -1 | cut -c1-120)"
    ;;
  PostToolUse)
    tool="$(field .tool_name)"
    target="$(field '.tool_input.file_path // .tool_input.command // .tool_input.description' | head -1 | cut -c1-120)"
    record PostToolUse working "$tool $target"
    if [ "$tool" = Bash ]; then
      cmd="$(field .tool_input.command)"
      resp="$(jq -r '.tool_response | if type == "string" then . else ((.stdout // "") + "\n" + (.stderr // "")) end' <<<"$INPUT" 2>/dev/null)"
      if grep -Eq '(^|[^A-Za-z0-9_])git([[:space:]].*)?[[:space:]]commit([[:space:]]|$)' <<<"$cmd"; then
        headf="$HARNESS_HOME/state/${SESSION:-nosession}.head"
        head="$(git -C "$PROJECT_DIR" rev-parse HEAD 2>/dev/null)"
        if grep -Eq '^\[[^]]+ [0-9a-f]{7,}\]' <<<"$resp"; then
          record Commit done "$(grep -Eo '^\[[^]]+ [0-9a-f]{7,}\].*' <<<"$resp" | head -1 | cut -c1-120)"
        elif [ -n "$head" ] && [ "$head" != "$(cat "$headf" 2>/dev/null)" ] \
          && [ $(( $(date +%s) - $(git -C "$PROJECT_DIR" log -1 --format=%ct 2>/dev/null || echo 0) )) -lt 300 ]; then
          # A quiet commit (-q) prints nothing: the project's HEAD moved to a fresh commit.
          record Commit done "$(git -C "$PROJECT_DIR" log -1 --format="[$(branch_name) %h] %s" 2>/dev/null | cut -c1-120)"
        fi
        [ -n "$head" ] && echo "$head" >"$headf"
      fi
      if grep -Eq '(^|[;&|[:space:]])git([[:space:]]+-[cC][[:space:]]+[^[:space:]]+)*[[:space:]]+push([[:space:]]|$)' <<<"$cmd" \
        && grep -Eq -- '->' <<<"$resp"; then
        record Push done "$(grep -Eo -- '-> [^[:space:]]+' <<<"$resp" | head -1 | sed 's/^-> //')"
      fi
      # Every merge/pull request link in the output (one command may open several).
      mrs="$(grep -Eo 'https://[^[:space:]"\\]+/(-/merge_requests|pull)/[0-9]+' <<<"$resp" | awk '!seen[$0]++')"
      while IFS= read -r mr; do
        [ -n "$mr" ] && record MR done "$mr"
      done <<<"$mrs"
      if [ -n "$mrs" ]; then
        # The title given with GitLab's push option: what this merge request does.
        title="$(grep -Eo 'merge_request\.title=[^"'\'']*' <<<"$cmd" | head -1 | sed 's/^merge_request\.title=//' | cut -c1-160)"
        [ -n "$title" ] && record Summary mr "$title"
      fi
    fi
    ;;
  Stop)
    # One line about what this turn did: a "요약:" line if Claude wrote one, else the first
    # sentence-like line of its final message (markdown stripped).
    msg="$(field .last_assistant_message)"
    if [ -z "$msg" ] && [ -f "$TRANSCRIPT" ]; then
      msg="$(tail -n 400 "$TRANSCRIPT" | jq -rs '[.[] | select(.type == "assistant") | .message.content[]? | select(.type == "text") | .text] | last // empty' 2>/dev/null)"
    fi
    [ -n "$msg" ] || exit 0
    line="$(grep -m1 -E '^[[:space:]]*(\*\*)?요약(\*\*)?[[:space:]]*:' <<<"$msg" | sed -E 's/^[[:space:]]*(\*\*)?요약(\*\*)?[[:space:]]*:[[:space:]]*//')"
    if [ -z "$line" ]; then
      line="$(awk '
        /^```/ { fence = !fence; next }
        fence { next }
        /^[[:space:]]*$/ { next }
        /^[[:space:]]*#/ { next }
        /^[[:space:]]*\|/ { next }
        /^[[:space:]]*[-=]{3,}[[:space:]]*$/ { next }
        { print; exit }' <<<"$msg")"
    fi
    line="$(sed -E 's/^[[:space:]]*(#+|[-*>]|[0-9]+\.)[[:space:]]+//; s/\*\*//g; s/`//g; s/[[:space:]]+/ /g' <<<"$line" | cut -c1-160)"
    [ -n "$line" ] && record Summary answer "$line"
    ;;
  Notification)
    msg="$(field .message | head -1 | cut -c1-200)"
    case "$(field .notification_type)" in
      idle_prompt) record Notification idle "$msg" ;; # done and waiting for the next request
      *) record Notification waiting "$msg" ;;          # a permission or a question waits for a person
    esac
    ;;
  SubagentStop)
    agent="$(field .agent_type)"
    risk="$(grep -Eo '위험도: *(low|normal|high)' <<<"$INPUT" | tail -1)"
    sub="$(field .agent_transcript_path)"
    if [ -z "$risk" ] && [ -f "$sub" ]; then
      risk="$(tail -c 20000 "$sub" | grep -Eo '위험도: *(low|normal|high)' | tail -1)"
    fi
    if [ -n "$risk" ] || [ "$agent" = reviewer ]; then
      record Review done "${risk:-리뷰 완료}"
    else
      record SubagentStop working "$agent"
    fi
    ;;
  StopFailure)
    err="$(field '.error // .error_type // .reason' | head -1 | cut -c1-200)"
    record StopFailure error "$err"
    notify "🔴 [$(project_name)] 세션 $(short_session) ($(branch_name)) 오류로 멈춤: ${err:-unknown}
▶ claude --resume ${SESSION}"
    ;;
  SessionEnd)
    record SessionEnd ended "$(field .reason)"
    ;;
esac
exit 0
