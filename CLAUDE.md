# chasm

글 읽기·사고 패턴 웹앱. 기획은 `docs/PLAN.md`, 실행법은 `README.md`. 여기에는 코드만 봐서는 모르는 규칙만 둔다.

## 서버 (Go)
- Go 는 **1.24** 로 맞춘다 (이 PC 의 Go). `go get` 이 `go.mod` 의 `go` 줄을 올리면 1.24 를 지원하는 버전을
  골라 다시 받는다 (`GOTOOLCHAIN=local go get 모듈@버전`). 툴체인 자동 내려받기에 기대지 않는다.
- 스키마는 `server/internal/db/migrations/NNNN_이름.sql` 을 **새로 추가**해서만 바꾼다. 적용된 파일은 고치지 않는다.
- 모든 사용자 데이터 쿼리는 `user_id` 로 거른다 (나중에 공개할 때를 위해).
- 비밀번호·세션 토큰은 평문으로 저장하거나 로그에 남기지 않는다 (bcrypt, sha256 만 저장).

## 웹 (React)
- 색·글꼴은 `web/src/theme.css` 의 변수만 쓴다. 디자인 기준은 PLAN 6장 「화면 디자인」과 시안.
- 애니메이션을 더하면 `prefers-reduced-motion` 에서 꺼지는지 확인한다 (theme.css 에 전역 규칙이 있음).

## 네트워크
- 샌드박스 안에서는 `go get`·`npm install`·`gh` 가 TLS 인증서 검증에 실패한다. 의존성 내려받기와 `gh` 만
  샌드박스 밖에서 돌린다. 빌드·테스트는 샌드박스 안에서 돈다.

## 브랜치·병합
- 작업 브랜치는 `main` 에서 따고 PR 도 `main` 으로 연다. `main`·`dev` 에 직접 push 하지 않는다 (guard 가 막음).
- 커밋·push 는 요청받았을 때만. `git add` 는 파일 이름으로 (`-A`·`.` 쓰지 않음).
- push 전에 reviewer 서브에이전트로 `origin/main` 기준 검토하고, 위험도를 PR 설명에 쓴다.

## 하네스 (claude-harness)
- `.claude/hooks`·`.claude/dashboard`·`.claude/retro/retro.py`·`.claude/commands/retro.md` 는 키트 복사본이다.
  고칠 일이 있으면 `~/Projects/claude-harness` 에서 고치고 `install.sh` 로 다시 설치한다.
- `.claude/harness.conf` 의 `CHECKS` 는 server(go build·vet·test)와 web(npm test·build)이다. 검사를 더할 때는
  지금 통과하는 명령만 넣는다.
- 회고: 반복된 실패·차단은 `/retro` 로 검토한다. 적용은 사람이 고른 것만, 기록은 `.claude/retro/LOG.md`.
- 작업을 마친 답변은 첫 문장에 무엇을 했는지 한 문장으로 쓴다 (대시보드 제목).
