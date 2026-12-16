#!/usr/bin/env bash
# PostToolUse(Edit|Write): run the project's FORMATTERS (harness.conf) on the edited file. It cannot
# undo the edit; a failing formatter or linter goes back to Claude as context to fix. The Stop hook
# (verify.sh) is the gate.
. "$(dirname "$0")/lib.sh"
is_skipped_session && exit 0
in_ci && exit 0
[ ${#FORMATTERS[@]} -gt 0 ] || exit 0

f="$(field '.tool_input.file_path // .tool_response.filePath')"
[ -n "$f" ] && [ -f "$f" ] || exit 0
rel="${f#"$PROJECT_DIR"/}"
dir="$(cd "$(dirname "$f")" && pwd)"

msgs=""
for entry in "${FORMATTERS[@]}"; do
  glob="${entry%%|*}"
  cmd="${entry#*|}"
  # shellcheck disable=SC2053
  [[ "$rel" == $glob ]] || continue
  cmd="${cmd//\{\}/\"$f\"}"
  cmd="${cmd//\{dir\}/\"$dir\"}"
  if ! out="$(cd "$PROJECT_DIR" && bash -c "$cmd" 2>&1)"; then
    msgs="$msgs
$(tail -20 <<<"$out")"
  fi
done

if [ -n "$msgs" ]; then
  jq -cn --arg ctx "수정한 파일($rel)의 형식·정적 검사에서 문제가 나왔습니다 (끝내기 전에 고치세요):$msgs" \
    '{hookSpecificOutput:{hookEventName:"PostToolUse",additionalContext:$ctx}}'
fi
exit 0
