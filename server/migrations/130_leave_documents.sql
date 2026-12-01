-- 95-235: 결재 완료(승인)·취소 시점의 근태허가원 HWPX 를 파일로 고정 저장하고 그 상태를 기록한다. 멱등.
CREATE TABLE IF NOT EXISTS leave_documents (
  doc_id       TEXT PRIMARY KEY,
  leave_req_id TEXT NOT NULL,
  kind         TEXT NOT NULL CHECK (kind IN ('approved','cancelled')),
  file_path    TEXT NOT NULL DEFAULT '',
  sha256       TEXT NOT NULL DEFAULT '',
  size         INTEGER NOT NULL DEFAULT 0,
  status       TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('ok','failed','pending')),
  error        TEXT NOT NULL DEFAULT '',
  attempts     INTEGER NOT NULL DEFAULT 0,
  queued_at    TEXT NOT NULL DEFAULT (datetime('now','localtime')),
  generated_at TEXT NOT NULL DEFAULT '',
  UNIQUE (leave_req_id, kind)
);
CREATE INDEX IF NOT EXISTS idx_leave_documents_status ON leave_documents(status);
