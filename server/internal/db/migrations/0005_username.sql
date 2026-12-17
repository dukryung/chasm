-- 로그인 아이디. 혼자 쓰더라도 아이디 + 비밀번호로 들어간다.
-- 아이디가 없는 기존 사용자는 다음 `chasm set-password` 때 아이디를 받는다 (그 전에는 로그인할 수 없다).
ALTER TABLE users ADD COLUMN username TEXT;
CREATE UNIQUE INDEX users_username ON users(username) WHERE username IS NOT NULL;
