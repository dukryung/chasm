#!/bin/bash
# Runs chasm in the background on this Mac: starts at login, restarts if it stops, and keeps the
# Mac from sleeping while on power (caffeinate -s). Run again after pulling changes to rebuild.
#
#   server/deploy/install-launchd.sh            install or update
#   server/deploy/install-launchd.sh uninstall  stop and remove
#
# Settings (environment, optional): CHASM_ADDR (default 127.0.0.1:8081), CHASM_HOSTS (default this
# Mac's Tailscale name, if Tailscale is up).
set -euo pipefail

LABEL=com.chasm.server
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
SERVER="$(cd "$(dirname "$0")/.." && pwd)"
BIN="$SERVER/bin/chasm"
LOG="$HOME/Library/Logs/chasm.log"

if [[ "${1:-}" == "uninstall" ]]; then
  launchctl bootout "gui/$(id -u)/$LABEL" 2>/dev/null || true
  rm -f "$PLIST"
  echo "chasm 백그라운드 실행을 껐습니다."
  exit 0
fi

ADDR="${CHASM_ADDR:-127.0.0.1:8081}"
HOSTS="${CHASM_HOSTS:-}"
if [[ -z "$HOSTS" ]] && command -v tailscale >/dev/null; then
  # Only a running Tailscale counts: a stopped one still reports its last name.
  HOSTS="$(tailscale status --json 2>/dev/null | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["Self"]["DNSName"].rstrip(".") if d.get("BackendState") == "Running" else "")' 2>/dev/null || true)"
fi
if [[ -z "$HOSTS" ]]; then
  echo "주의: Tailscale 이름을 얻지 못했습니다 (꺼져 있거나 로그아웃). 이 Mac 에서만 접속됩니다." >&2
  echo "      Tailscale 을 켠 뒤 이 스크립트를 다시 실행하세요." >&2
fi
CLAUDE="$(command -v claude || true)"
[[ -n "$CLAUDE" ]] || { echo "claude CLI 를 찾지 못했습니다 (AI 피드백에 필요)." >&2; exit 1; }

echo "빌드: $BIN"
(cd "$SERVER" && GOTOOLCHAIN=local go build -o "$BIN" ./cmd/chasm)
(cd "$SERVER/../web" && npm run build >/dev/null)

mkdir -p "$(dirname "$PLIST")" "$(dirname "$LOG")"
cat > "$PLIST" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$LABEL</string>
  <key>ProgramArguments</key>
  <array>
    <string>/usr/bin/caffeinate</string><string>-s</string>
    <string>$BIN</string><string>serve</string>
  </array>
  <key>WorkingDirectory</key><string>$SERVER</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>CHASM_ADDR</key><string>$ADDR</string>
    <key>CHASM_HOSTS</key><string>$HOSTS</string>
    <key>CHASM_CLAUDE</key><string>$CLAUDE</string>
    <key>PATH</key><string>$(dirname "$CLAUDE"):/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin</string>
  </dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>10</integer>
  <key>StandardOutPath</key><string>$LOG</string>
  <key>StandardErrorPath</key><string>$LOG</string>
</dict>
</plist>
PLIST

launchctl bootout "gui/$(id -u)/$LABEL" 2>/dev/null || true
# bootout returns before the old server has stopped; bootstrapping too early fails (error 5).
for _ in $(seq 1 30); do
  launchctl print "gui/$(id -u)/$LABEL" >/dev/null 2>&1 || break
  sleep 0.5
done
if launchctl print "gui/$(id -u)/$LABEL" >/dev/null 2>&1; then
  echo "이전 서버가 아직 종료 중입니다. 잠시 뒤 이 스크립트를 다시 실행하세요." >&2
  exit 1
fi
launchctl bootstrap "gui/$(id -u)" "$PLIST"
echo "chasm 을 백그라운드로 켰습니다: http://$ADDR  (로그: $LOG)"
if [[ -n "$HOSTS" ]]; then
  echo "허용한 주소: $HOSTS (tailscale serve --bg ${ADDR##*:} 로 HTTPS 연결)"
fi
