#!/usr/bin/env bash
# PreToolUse(Bash): refuse what the deny rules cannot see inside a shell command.
#  - touching secret files: .env and .env.* (but not .env.example*), names matching SECRET_REGEX
#    (default env*.yaml such as env.dev.yaml or env.*.yaml), the harness Telegram config.
#    Mentioning one of those names anywhere in the command (even in a commit message) is refused:
#    a false alarm is cheaper than a leak. Commit with `git commit -F <file>` in that case.
#  - pushing to PROTECTED_BRANCHES (they change through merge/pull requests), push --all/--mirror,
#    and force pushes (-f, --force, +refspec). --force-with-lease to a work branch is allowed.
# This is a string check, a second line behind the deny rules and the sandbox: it cannot see
# globs such as e*.yaml. exit 2 blocks the command and tells Claude why.
. "$(dirname "$0")/lib.sh"
is_skipped_session && exit 0

if [ "$HAVE_JQ" = 1 ]; then
  cmd="$(field .tool_input.command)"
else
  cmd="$INPUT" # no jq: check the raw hook input, which holds the command (fails closed)
fi
[ -n "$cmd" ] || exit 0

block() {
  record PreToolUse blocked "$1"
  echo "하네스가 막았습니다: $1" >&2
  exit 2
}

# ---- secret files ----------------------------------------------------------------------------
scan="${cmd//.env.example/}"
scan="${scan//process.env/}" # Node's process.env is code, not a file
if grep -Eq "$SECRET_REGEX" <<<"$scan" \
  || grep -Eq '(^|[^A-Za-z0-9_])\.env([^A-Za-z0-9_]|$)' <<<"$scan" \
  || grep -Eq '[A-Za-z0-9_-]\.env([[:space:]'\''";|&)<>]|$)' <<<"$scan" \
  || grep -Eq '(telegram|gitlab)\.env' <<<"$scan" \
  || grep -q '\.claude/harness/[a-z]*\.env' <<<"$scan"; then
  block "비밀값 설정 파일(.env*, env*.yaml, harness 의 telegram.env·gitlab.env)은 읽거나 다루지 않습니다. 설정 키는 .env.example 계열 파일을 보세요."
fi

# ---- pushes ----------------------------------------------------------------------------------
PROTECTED=" $PROTECTED_BRANCHES "
current_branch() { git -C "${CWD:-.}" rev-parse --abbrev-ref HEAD 2>/dev/null; }
is_git() { case "$1" in git | */git | \\git) return 0 ;; *) return 1 ;; esac; }

# check_push <words...>: the words of one simple command that may be a git push.
check_push() {
  local i=0 n=$# w
  local -a a=("$@")
  while [ $i -lt $n ] && ! is_git "${a[$i]}"; do i=$((i + 1)); done
  [ $i -lt $n ] || return 0
  i=$((i + 1))
  while [ $i -lt $n ]; do # git's own options: -C dir, -c k=v, --x
    w="${a[$i]}"
    case "$w" in
      -C | -c | --git-dir | --work-tree | --namespace) i=$((i + 2)) ;;
      -*) i=$((i + 1)) ;;
      *) break ;;
    esac
  done
  [ "${a[$i]:-}" = push ] || return 0
  i=$((i + 1))

  local force=0 repo=0
  local -a pos=()
  while [ $i -lt $n ]; do
    w="${a[$i]}"
    case "$w" in
      -f | --force) force=1 ;;
      --force-with-lease* | --force-if-includes) ;;
      --all | --mirror | --branches) block "git push ${w} 는 보호 브랜치까지 push 할 수 있어 하지 않습니다. 작업 브랜치만 이름으로 push 하세요." ;;
      --repo) repo=1; i=$((i + 1)) ;;
      --repo=*) repo=1 ;;
      -o | --push-option | --receive-pack | --exec) i=$((i + 1)) ;;
      -*) ;;
      *) pos+=("$w") ;;
    esac
    i=$((i + 1))
  done

  local -a specs=()
  if [ $repo = 1 ]; then
    specs=("${pos[@]}")
  elif [ ${#pos[@]} -gt 1 ]; then
    specs=("${pos[@]:1}")
  fi
  local -a dsts=()
  if [ ${#specs[@]} -eq 0 ]; then
    dsts+=("$(current_branch)") # `git push` / `git push origin`: the current branch
  else
    local r
    for r in "${specs[@]}"; do
      case "$r" in +*) force=1; r="${r#+}" ;; esac
      r="${r##*:}"
      r="${r#refs/heads/}"
      [ "$r" = HEAD ] && r="$(current_branch)"
      dsts+=("$r")
    done
  fi
  local d
  for d in "${dsts[@]}"; do
    case "$PROTECTED" in *" $d "*) block "${d} 에 직접 push 하지 않습니다. 작업 브랜치를 push 하고 MR(PR)로 병합하세요." ;; esac
  done
  [ $force = 1 ] && block "force push(-f, --force, +refspec)는 하지 않습니다. 자기 작업 브랜치에만 --force-with-lease 를 쓰세요."
  return 0
}

if grep -q 'push' <<<"$cmd" && grep -q 'git' <<<"$cmd"; then
  [ "$HAVE_JQ" = 0 ] && block "jq 가 없어 push 대상을 확인할 수 없습니다. jq 를 설치하거나 사람이 직접 push 하세요."
  # One simple command per line: split on ; & | && || and newlines, drop quotes.
  while IFS= read -r seg; do
    seg="$(tr -d '"'\''()`' <<<"$seg")"
    read -ra words <<<"$seg"
    [ ${#words[@]} -gt 0 ] && check_push "${words[@]}"
  done < <(sed -E 's/(\&\&|\|\||;|\||\&)/\n/g' <<<"$cmd")
fi
exit 0
