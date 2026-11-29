-- 95-250: AS 3건(R2611-098·100·101, 업무 WT-3988·3990·3991)의 완료일을 업무 완료일(2026-11-25)에 맞춘다(사용자 확정).
-- 접수 완료일시가 서비스 중지 실행일(11/30·12/04)로 들어가 있어 보고서 실적(11/23~11/29)에서 빠졌다.
-- 처리 이력(as_processes)의 처리 시각(11/25)을 완료일시로, 접수일시를 시작일시로 쓴다. 완료일시가 아직 미래 값일 때만 바꾸고 전후를 as_complete_fix_127 에 남긴다.
CREATE TABLE IF NOT EXISTS as_complete_fix_127 (
  as_id TEXT PRIMARY KEY, before_start TEXT, before_complete TEXT, after_start TEXT, after_complete TEXT,
  applied_at TEXT NOT NULL DEFAULT (datetime('now','localtime')));

INSERT OR IGNORE INTO as_complete_fix_127 (as_id, before_start, before_complete, after_start, after_complete)
SELECT ar.as_id, ar.start_datetime, ar.complete_datetime, ar.receipt_datetime,
       (SELECT MIN(p.process_datetime) FROM as_processes p WHERE p.as_id=ar.as_id AND date(p.process_datetime)='2026-11-25')
  FROM as_receipts ar
 WHERE ar.as_number IN ('R2611-098','R2611-100','R2611-101')
   AND date(ar.complete_datetime) > '2026-11-25'
   AND EXISTS (SELECT 1 FROM work_tasks t WHERE (t.source_id=ar.as_id OR t.source_id=ar.as_number) AND t.status='complete' AND t.complete_date='2026-11-25')
   AND EXISTS (SELECT 1 FROM as_processes p WHERE p.as_id=ar.as_id AND date(p.process_datetime)='2026-11-25');
UPDATE as_receipts SET
  start_datetime=(SELECT f.after_start FROM as_complete_fix_127 f WHERE f.as_id=as_receipts.as_id),
  complete_datetime=(SELECT f.after_complete FROM as_complete_fix_127 f WHERE f.as_id=as_receipts.as_id),
  updated_at=datetime('now','localtime')
 WHERE as_id IN (SELECT as_id FROM as_complete_fix_127) AND date(complete_datetime) > '2026-11-25';
