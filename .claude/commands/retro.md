---
description: 하네스 회고 — 기록에서 반복된 실패·차단·대기를 찾아 개선안을 묻고, 적용하고, MR/PR 과 브리핑까지
argument-hint: "[--days N]"
---
<!-- claude-harness:retro — 키트가 관리하는 파일. install.sh 가 덮어쓴다. 고치려면 키트의 templates/commands/retro.md -->

하네스 회고를 진행한다. 목적: 지난 세션들에서 되풀이된 문제를 규칙·설정으로 막아, 다음 세션이 같은 실수를
하지 않게 한다. 적용은 **사람이 고른 것만** 한다.

## 1. 분석
`python3 .claude/retro/retro.py $ARGUMENTS --json` 를 실행한다 (인자가 없으면 지난 회고 이후, 처음이면 최근 7일).
후보가 없으면 "개선 후보 없음"과 `지난 조치 효과`만 알리고 `python3 .claude/retro/retro.py --mark-done` 후 끝낸다.

## 2. 원인 보기와 개선안
후보마다 (`priority: high`, `recurred` 부터):
- `examples` 와, 필요하면 `transcripts` 의 기록(JSONL)에서 그 시각 근처를 읽어 **왜** 일어났는지 한 줄로 정한다.
  기록 파일 전체를 읽지 말고 `grep`/`jq` 로 그 부분만 본다.
- 구체적인 수정안을 만든다: 고칠 파일, 바꿀 문장(전·후). 고칠 곳은 보통
  - `CLAUDE.md` — 반복되는 실수를 막는 한두 줄 규칙 (이미 있는 규칙이 지켜지지 않았다면 더 구체적으로)
  - `.claude/harness.conf` — CHECKS(빠진 검사 추가), FORMATTERS(포맷 때문에 실패)
  - `.claude/agents/reviewer.md` — 고위험 영역, 의도된 설계
  - `.claude/settings.json` `permissions.allow` — 자주 승인한 **읽기 전용·안전한** 명령만
  - 키트(`~/Projects/claude-harness`) — guard 오탐, 훅 버그처럼 모든 프로젝트에 해당하는 것. 프로젝트의
    `.claude/hooks`·`.claude/dashboard`·`.claude/retro` 는 키트 복사본이므로 고치지 않는다.
- `recurred` 가 있으면 지난 조치(`.claude/retro/LOG.md`)가 왜 부족했는지 쓰고 더 강한 조치를 낸다
  (규칙 문장 → 검사·훅으로).
- 조치가 필요 없으면(일회성, 의도된 차단) "조치 안 함"과 이유를 쓴다. `dismissed` 가 있는 후보(지난 회고에서
  조치 안 함으로 둔 것)는 상황이 달라지지 않았으면 다시 제안하지 않고 "조치 안 함 유지"로 둔다.

금지: 안전장치를 약하게 하는 수정안은 내지 않는다. 그런 문제는 표에 수정안으로 올리지 말고 "사람 판단 필요"로만
보고한다.
- deny 규칙·guard 검사·보호 브랜치(PROTECTED_BRANCHES)·샌드박스를 빼거나 넓히기
- 실패하는 검사를 CHECKS 에서 빼거나 약하게 하기, 테스트 건너뛰기
- `IGNORE_PATHS` 넓히기(그 경로는 검사가 안 돎), `SECRET_REGEX` 줄이기, `SKIP_ENV_VARS` 늘리기
- `.claude/settings.json` 의 hooks·deny·ask·defaultMode 바꾸기, 자동 모드 설정 바꾸기
  (`permissions.allow` 에 읽기 전용 명령을 더하는 것만 수정안으로 낼 수 있다)

## 3. 적용 전에 묻기 (필수)
표로 보여 준다: `ID | 우선 | 문제(횟수) | 원인 | 수정안(파일) `. 그다음 AskUserQuestion(multiSelect)으로
**무엇을 적용할지** 묻는다. 후보가 4개를 넘으면 우선순위 순으로 나눠 묻는다. 고르지 않은 것은 적용하지 않는다.
사람에게 물을 수 없는 실행(`claude -p` 등)이면 여기서 표만 남기고 멈춘다.

## 4. 적용 → 검사 → MR/PR
1. 대상 브랜치: `.claude/harness.conf` 의 `MR_TARGET` (없으면 origin 의 기본 브랜치). `git fetch origin` 후
   `origin/<대상>` 이 없으면 멈추고 사람에게 알린다.
2. `git switch -c retro/<YYYYMMDD> origin/<대상>` (작업 중인 변경이 있으면 먼저 사람에게 묻는다).
3. 고른 수정안을 적용한다. 키트 쪽 수정안은 이 브랜치에 넣지 않고 따로 보고한다(사람이 원하면 키트 저장소에서
   별도 브랜치·MR).
4. `.claude/retro/LOG.md` 맨 위(제목 아래)에 이번 회고를 덧붙인다. 키 표기를 지킨다. 다음 회고는 이 줄이
   대상 브랜치에 **병합된 시각** 이후의 신호만 재발로 센다. "조치 안 함" 줄의 키는 재발로 세지 않는다
   (적용하지 않기로 고른 후보도 이유와 함께 "조치 안 함"으로 남긴다):
   ```
   ## YYYY-MM-DD
   - [kind:xxxxxxxx] 문제 → 조치 (파일)
   - 조치 안 함: [kind:xxxxxxxx] 이유
   ```
5. reviewer 서브에이전트로 `origin/<대상>` 기준 검토. 지적이 있으면 고친다.
6. 바꾼 파일만 이름으로 `git add` 하고 커밋한다 (`chore(retro): <요약>`).
7. push 하고 MR/PR 을 연다. 설명에 아래 브리핑을 넣는다.
   - GitLab: `git push -u origin <브랜치> -o merge_request.create -o merge_request.target=<대상> -o "merge_request.title=chore(retro): <요약>"`
     (설명은 `-o merge_request.description=...` 또는 MR 생성 후 사람이 붙인다)
   - GitHub: `git push -u origin <브랜치>` 후 `gh pr create --base <대상> --title ... --body-file <파일>`
8. `python3 .claude/retro/retro.py --mark-done`

## 5. 브리핑 (마지막 답변, 첫 줄은 한 일 한 문장)
```
요약: 하네스 회고 — N건 중 M건 적용, MR <링크>
적용한 것
- [ID] 문제(횟수) → 조치 (파일)
조치 안 함 / 보류
- [ID] 이유
지난 조치 효과
- ✅/⚠️ ...
키트에 제안 (사람 판단)
- ...
다음 회고: 매일 자동 분석, 새 후보가 생기면 텔레그램과 다음 세션 시작 때 알림
```
