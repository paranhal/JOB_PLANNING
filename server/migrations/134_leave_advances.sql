-- 95-277: 연차 마이너스(선사용) · 부여/사용 일수 수정 이력. 멱등.
-- 신청 시 잔여 부족분을 결근 대신 「선사용」으로 쓸 수 있고, 새 부여가 생기면 오래된 선사용부터 자동 정산한다.
ALTER TABLE leave_requests ADD COLUMN shortage_mode TEXT NOT NULL DEFAULT 'absence';
ALTER TABLE leave_requests ADD COLUMN advance_minutes INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS leave_advances (
  advance_id      TEXT PRIMARY KEY,
  user_id         TEXT NOT NULL,
  leave_req_id    TEXT,
  minutes         INTEGER NOT NULL CHECK (minutes > 0),
  settled_minutes INTEGER NOT NULL DEFAULT 0 CHECK (settled_minutes >= 0),
  source          TEXT NOT NULL DEFAULT 'leave',
  status          TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','cancelled')),
  note            TEXT NOT NULL DEFAULT '',
  created_by      TEXT NOT NULL DEFAULT '',
  created_at      TEXT NOT NULL DEFAULT (datetime('now','localtime')),
  CHECK (settled_minutes <= minutes)
);
CREATE INDEX IF NOT EXISTS idx_leave_adv_user ON leave_advances(user_id, status);
CREATE INDEX IF NOT EXISTS idx_leave_adv_req ON leave_advances(leave_req_id);

CREATE TABLE IF NOT EXISTS leave_corrections (
  corr_id           TEXT PRIMARY KEY,
  user_id           TEXT NOT NULL,
  org_id            TEXT NOT NULL DEFAULT '',
  year              INTEGER NOT NULL,
  before_grant_min  INTEGER NOT NULL,
  after_grant_min   INTEGER NOT NULL,
  before_used_min   INTEGER NOT NULL,
  after_used_min    INTEGER NOT NULL,
  reason            TEXT NOT NULL,
  created_by        TEXT NOT NULL DEFAULT '',
  created_at        TEXT NOT NULL DEFAULT (datetime('now','localtime'))
);
CREATE INDEX IF NOT EXISTS idx_leave_corr_user ON leave_corrections(user_id, created_at);

-- 부여 일수 수정(95-277): leave_grants 는 append-only 이지만 minutes·note 만은 관리자 수정으로 바꿀 수 있다.
-- 소비분(leave_consumptions)보다 작게는 서비스 계층이 거부한다. 다른 열 변경과 삭제는 여전히 막는다.
DROP TRIGGER IF EXISTS trg_leave_grants_no_upd;
CREATE TRIGGER trg_leave_grants_no_upd BEFORE UPDATE ON leave_grants
WHEN NEW.grant_id IS NOT OLD.grant_id OR NEW.user_id IS NOT OLD.user_id OR NEW.grant_key IS NOT OLD.grant_key
  OR NEW.granted_on IS NOT OLD.granted_on OR NEW.expires_on IS NOT OLD.expires_on OR NEW.source IS NOT OLD.source
  OR NEW.minutes < 0
BEGIN SELECT RAISE(ABORT, 'leave_grants append-only'); END;
