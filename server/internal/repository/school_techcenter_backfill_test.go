package repository

import (
	"path/filepath"
	"testing"
)

// 95-232 마이그레이션 122: 학교 접수 12건 + 업무 → WP-020. 비어 있는 것만, 한 번만, 전후 기록.
func TestSchoolTechcenterBackfill232(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "r232.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ex := func(q string, a ...interface{}) {
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatal(q, err)
		}
	}
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,is_active) VALUES ('O02','O02','본사','1')`,
		`INSERT INTO customers (customer_id, org_name, official_name, is_active, org_id) VALUES ('C1','계룡초등학교','계룡초등학교',1,'O02')`,
		`INSERT OR IGNORE INTO work_projects(project_id,name,status,org_id) VALUES ('WP-020','테크센터','active','O02'),('WPX','다른','active','O02')`,
		`INSERT INTO as_receipts (as_id, as_number, customer_id, receipt_datetime, status, org_id, created_at, updated_at) VALUES
			('S1','R2610-091','C1','2026-10-12 10:00:00','completed','O02',datetime('now'),datetime('now')),
			('S2','R2610-094','C1','2026-10-12 11:00:00','completed','O02',datetime('now'),datetime('now')),
			('S3','R2610-999','C1','2026-10-12 12:00:00','completed','O02',datetime('now'),datetime('now'))`,
		`UPDATE as_receipts SET project_id='WPX' WHERE as_id='S2'`,
	} {
		ex(q)
	}
	for _, id := range []string{"S1", "S2", "S3"} {
		ex(`INSERT INTO work_tasks(task_id,work_type,title,status,org_id,source_type,source_id) VALUES (?,'admin','t','complete','O02','as',?)`, "T"+id, id)
	}
	ex(`DELETE FROM app_settings WHERE setting_key=?`, settingMigration122Done)
	applySchoolTechcenterBackfillV122(db)
	get := func(q string) string {
		var s string
		_ = db.QueryRow(q).Scan(&s)
		return s
	}
	if got := get(`SELECT COALESCE(project_id,'') FROM as_receipts WHERE as_id='S1'`); got != "WP-020" {
		t.Fatalf("접수 %q", got)
	}
	if got := get(`SELECT COALESCE(project_id,'') FROM work_tasks WHERE task_id='TS1'`); got != "WP-020" {
		t.Fatalf("업무 %q", got)
	}
	if got := get(`SELECT COALESCE(project_id,'') FROM as_receipts WHERE as_id='S2'`); got != "WPX" {
		t.Fatalf("이미 사업이 있는 접수를 덮어썼다 %q", got)
	}
	if got := get(`SELECT COALESCE(project_id,'') FROM as_receipts WHERE as_id='S3'`); got != "" {
		t.Fatalf("대상이 아닌 접수를 바꿨다 %q", got)
	}
	if got := get(`SELECT COUNT(*) FROM school_techcenter_backfill_122`); got != "2" {
		t.Fatalf("전후 기록 %s건 want 2", got)
	}
	ex(`UPDATE as_receipts SET project_id=NULL WHERE as_id='S1'`)
	applySchoolTechcenterBackfillV122(db)
	if got := get(`SELECT COALESCE(project_id,'') FROM as_receipts WHERE as_id='S1'`); got != "" {
		t.Fatalf("두 번째 실행이 다시 채웠다 %q", got)
	}
}
