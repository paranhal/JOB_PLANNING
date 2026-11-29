UPDATE as_receipts SET
  start_datetime=(SELECT f.before_start FROM as_complete_fix_127 f WHERE f.as_id=as_receipts.as_id),
  complete_datetime=(SELECT f.before_complete FROM as_complete_fix_127 f WHERE f.as_id=as_receipts.as_id)
 WHERE as_id IN (SELECT as_id FROM as_complete_fix_127 f WHERE f.after_complete=as_receipts.complete_datetime);
DROP TABLE IF EXISTS as_complete_fix_127;
DELETE FROM app_settings WHERE setting_key='migration_127_done';
