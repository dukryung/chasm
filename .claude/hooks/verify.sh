#!/usr/bin/env bash
# Stop: before Claude ends its turn, run the project's checks (harness.conf CHECKS) for what changed.
#  - pass           → the turn ends (state done)
#  - first failure  → exit 2: the turn goes on and Claude sees the failure to fix it (state fixing)
#  - still failing after that one retry → the turn ends and a person is needed (state needs_human,
#    Telegram)
# "Changed" is measured from the commit the session started on (SessionStart stores it), so work
# committed during the turn is checked too. A check runs when any of its trigger paths changed
# ("." = anything). Skipped in CI jobs.
. "$(dirname "$0")/lib.sh"
is_skipped_session && exit 0
in_ci && exit 0
[ ${#CHECKS[@]} -gt 0 ] || exit 0

retry="$(field .stop_hook_active)"
cd "$PROJECT_DIR" || exit 0

state="$HARNESS_HOME/state/${SESSION:-nosession}"
base="$(cat "$state.base" 2>/dev/null)"
git cat-file -e "${base:-x}^{commit}" 2>/dev/null || base="$(git merge-base HEAD '@{upstream}' 2>/dev/null || git rev-parse HEAD 2>/dev/null)"

ignored() {
  local f="$1" p
  case "$f" in *.md) return 0 ;; esac
  for p in $IGNORE_PATHS; do
    case "$f" in "$p" | "$p"/*) return 0 ;; esac
  done
  return 1
}

# Changed files since base: tracked (committed or not) and untracked, minus ignored paths.
changed="$(
  {
    git diff --name-only "$base" 2>/dev/null
    git ls-files -o --exclude-standard 2>/dev/null
  } | sort -u | while read -r f; do ignored "$f" || echo "$f"; done
)"
if [ -z "$changed" ]; then
  record Stop done ""
  exit 0
fi

# Fingerprint of the change: unchanged since the last pass in this session → nothing to check.
now="$(
  {
    git diff "$base" -- $(printf '%s\n' "$changed") 2>/dev/null
    git ls-files -o --exclude-standard 2>/dev/null | while read -r f; do ignored "$f" || cksum "$f" 2>/dev/null; done
  } | shasum | cut -d' ' -f1
)"
if [ "$now" = "$(cat "$state.passed" 2>/dev/null)" ]; then
  record Stop done ""
  exit 0
fi

# Which checks the change reaches.
selected=()
for c in "${CHECKS[@]}"; do
  triggers="$(cut -d'|' -f2 <<<"$c")"
  for t in $triggers; do
    if [ "$t" = . ] || grep -q -e "^${t}/" -e "^${t}\$" <<<"$changed"; then
      selected+=("$c")
      break
    fi
  done
done
if [ ${#selected[@]} -eq 0 ]; then
  echo "$now" >"$state.passed"
  record Stop done "해당 검사 없음"
  exit 0
fi

out=""
ok=1
names=""
for c in "${selected[@]}"; do
  dir="$(cut -d'|' -f1 <<<"$c")"
  cmd="$(cut -d'|' -f3- <<<"$c")"
  names="$names $dir"
  if ! res="$(cd "$PROJECT_DIR/$dir" && bash -c "$cmd" 2>&1)"; then
    ok=0
    out="$out
[$dir] $cmd
$res"
  fi
done

if [ $ok = 1 ]; then
  echo "$now" >"$state.passed"
  record Stop done "검사 통과:${names}"
  exit 0
fi

failed="$(grep -E -- '^\[|^(--- FAIL|FAIL|panic:|.*\.(go|ts|tsx|js|mjs|py):[0-9]+(:[0-9]+)?|.*error)' <<<"$out" | head -10)"
[ -n "$failed" ] || failed="$(tail -10 <<<"$out")"

if [ "$retry" = "true" ]; then
  record Stop needs_human "$failed"
  notify "🔴 [$(project_name)] 사람 필요 — 세션 $(short_session) ($(branch_name))
검사가 다시 고친 뒤에도 실패했습니다.
$(head -5 <<<"$failed")
▶ claude --resume ${SESSION}"
  jq -cn --arg m "검사가 여전히 실패합니다. 확인이 필요합니다 (대시보드에 🔴)." '{systemMessage:$m}'
  exit 0
fi

record Stop fixing "$failed"
{
  echo "끝내기 전 검사가 실패했습니다. 고친 뒤 다시 끝내세요:"
  grep -Ev '^(\?|ok)[[:space:]]' <<<"$out" | tail -80
} >&2
exit 2
