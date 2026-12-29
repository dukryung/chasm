# chasm

글을 읽고 쓴 나의 해석·목적·생각을 AI 가 짚어 주고, 쌓인 지적에서 사고 습관을 찾아 주는 웹앱.
기획: [docs/PLAN.md](docs/PLAN.md)

## 구조
- `server/` — Go 1.24. 표준 `net/http` + SQLite(`modernc.org/sqlite`, 순수 Go). 마이그레이션은 `internal/db/migrations/*.sql`
- `web/` — React 19 + TypeScript + Vite. 테스트는 Vitest

## 로컬 실행
```sh
# 1. 아이디와 비밀번호 정하기 (한 번만, 비밀번호를 바꿀 때도 같은 명령)
cd server && go run ./cmd/chasm set-password

# 2-a. 개발: 서버와 Vite 를 따로 (Vite 가 /api 를 8080 으로 넘김)
cd server && go run ./cmd/chasm serve        # http://127.0.0.1:8080
cd web && npm install && npm run dev         # http://127.0.0.1:5173

# 2-b. 빌드한 화면까지 서버 하나로
cd web && npm run build
cd server && go run ./cmd/chasm serve        # ../web/dist 를 함께 서빙
```

| 환경 변수 | 기본값 | 뜻 |
|---|---|---|
| `CHASM_ADDR` | `127.0.0.1:8080` | 여는 주소. 로컬 전용이 기본 |
| `CHASM_DATA` | `data` | DB 와 올린 PDF(`files/`)를 두는 폴더 (`server/` 기준) |
| `CHASM_DB` | `$CHASM_DATA/chasm.db` | SQLite 파일 |
| `CHASM_WEB_DIR` | `../web/dist` (있으면) | 빌드된 웹 |
| `CHASM_CLAUDE` | `claude` | 피드백에 쓰는 Claude Code CLI. 서버를 띄우는 사용자가 로그인돼 있어야 함 |
| `CHASM_AI_MODEL` | `opus` | 피드백 모델 (`claude --model` 값) |
| `CHASM_AI_EFFORT` | `high` | 피드백 effort (low·medium·high·xhigh·max) |
| `CHASM_PDFIMAGES` / `CHASM_PDFTOPPM` | `pdfimages` / `pdftoppm` | PDF 속 그림 꺼내기 / PDF 쪽을 그림으로 바꾸기 (poppler). `off` 면 쓰지 않는다 |
| `CHASM_PDFTOTEXT` | `pdftotext` | PDF 글자를 뽑을 poppler 의 pdftotext (`brew install poppler`). 없거나 `off` 면 내장 파서로 뽑는다 (한글 PDF 는 줄·문단이 사라질 수 있음) |
| `CHASM_HOSTS` | (없음) | 로컬 주소 외에 더 응답할 호스트 이름, 쉼표로 구분. 로컬(127.0.0.1·localhost·::1)은 늘 허용 (DNS rebinding 방어). 이 이름들로는 HTTPS 로 들어온다고 보고 로그인 쿠키에 Secure 를 붙인다 |

PDF 글자 뽑는 방식이 바뀐 뒤에는 이미 올린 PDF 도 다시 뽑을 수 있다 (그림도 함께 넣는다. 사용자가 「원문 고치기」로 고친 원문은 건드리지 않는다): `cd server && go run ./cmd/chasm reextract`

## 밖에서 쓰기 (Tailscale, 내 기기만)
서버는 이 Mac 에서 돈다 (AI 피드백이 이 Mac 에 로그인된 `claude` CLI 를 쓰기 때문). 인터넷에 공개하지 않고,
같은 Tailscale 계정에 로그인한 내 기기에서만 HTTPS 로 들어온다.

```sh
server/deploy/install-launchd.sh             # 로그인 때 자동 시작, 멈추면 다시 켬, 전원 연결 중엔 잠자기 막음
tailscale serve --bg 8081                    # https://<맥 이름>.<tailnet>.ts.net → 127.0.0.1:8081
server/deploy/install-launchd.sh uninstall   # 끄기
```
- Tailscale 을 먼저 켜고 설치한다. 설치 스크립트는 서버와 웹을 빌드하고, `CHASM_HOSTS` 에 이 Mac 의 Tailscale 이름을 넣는다. 코드를 받은 뒤 다시 돌리면 갱신된다.
- 로그: `~/Library/Logs/chasm.log`. 덮개를 닫으면 Mac 이 잠들어 접속이 끊긴다 (전원 연결 + 외부 모니터일 때는 유지).
- 휴대폰·다른 컴퓨터에는 Tailscale 앱을 깔고 같은 계정으로 로그인한다.

## 검사
```sh
cd server && go build ./... && go vet ./... && go test ./...
cd web && npm test && npm run build
```
