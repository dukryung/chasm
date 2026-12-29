-- 지적마다 그 사고 패턴을 고치는 방법: 더 정확하고 빠르게 추론하기 위한 기법(fix_method)과
-- 이번 글로 바로 해 볼 연습(fix_drill). 예전 지적은 빈 문자열.
ALTER TABLE findings ADD COLUMN fix_method TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN fix_drill  TEXT NOT NULL DEFAULT '';
