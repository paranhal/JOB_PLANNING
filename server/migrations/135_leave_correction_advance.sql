-- 95-279: 부여·사용 수정 이력에 「수정 후 미정산 선사용」 분을 함께 남긴다. 멱등(컬럼 추가만).
ALTER TABLE leave_corrections ADD COLUMN advance_after_min INTEGER NOT NULL DEFAULT 0;
