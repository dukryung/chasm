# chasm

아직 코드가 없는 새 프로젝트다. 스택·구조가 정해지면 이 파일에 코드만 봐서는 모르는 규칙만 덧붙인다.

## 브랜치·병합
- 작업 브랜치는 `main` 에서 따고 PR 도 `main` 으로 연다. `main`·`dev` 에 직접 push 하지 않는다 (guard 가 막음).
- 커밋·push 는 요청받았을 때만. `git add` 는 파일 이름으로 (`-A`·`.` 쓰지 않음).
- push 전에 reviewer 서브에이전트로 `origin/main` 기준 검토하고, 위험도를 PR 설명에 쓴다.

## 하네스 (claude-harness)
- `.claude/hooks`·`.claude/dashboard`·`.claude/retro/retro.py`·`.claude/commands/retro.md` 는 키트 복사본이다.
  고칠 일이 있으면 `~/Projects/claude-harness` 에서 고치고 `install.sh` 로 다시 설치한다.
- 스택이 정해지면 `.claude/harness.conf` 의 `CHECKS`·`FORMATTERS` 를 채운다 (지금 통과하는 명령만).
- 회고: 반복된 실패·차단은 `/retro` 로 검토한다. 적용은 사람이 고른 것만, 기록은 `.claude/retro/LOG.md`.
- 작업을 마친 답변은 첫 문장에 무엇을 했는지 한 문장으로 쓴다 (대시보드 제목).
