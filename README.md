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
| `CHASM_HOSTS` | (없음) | 로컬 주소 외에 더 응답할 호스트 이름, 쉼표로 구분. 로컬(127.0.0.1·localhost·::1)은 늘 허용 (DNS rebinding 방어) |

## 검사
```sh
cd server && go build ./... && go vet ./... && go test ./...
cd web && npm test && npm run build
```
