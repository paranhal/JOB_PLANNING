package repository

import (
	"path/filepath"
	"testing"
)

// 95-244 마이그레이션 125: SI 담당자 업무를 SI사업팀 소속·사업으로. 조건에 맞는 건만, 한 번만, 전후 기록.
func TestSITaskMove244(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "si244.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,is_active) VALUES ('O01','O01','도서관','1'),('O03','O03','SI','1')`,
		`INSERT INTO users(user_id,username,password_hash,full_name,role,is_active,org_id,email) VALUES
		 ('US','s1','x','김상현','tech',1,'O03','s@a'),('UL','l1','x','도서관직원','tech',1,'O01','l@a')`,
		`INSERT INTO work_projects(project_id,name,status,org_id) VALUES ('WP-005','시험','active','O01'),('WP-020','테크센터','active','O03')`,
		`INSERT INTO customers(customer_id,org_name,official_name,is_active,org_id) VALUES ('C1','학교','학교',1,'O01')`,
		`INSERT INTO maintenance_plans(plan_id,plan_year,title,status,org_id) VALUES ('MP1',2026,'계획','approved','O01')`,
		`INSERT INTO maintenance_visits(visit_id,plan_id,visit_date,customer_id,product_type,completed,assignee,project_id) VALUES ('V930','MP1','2026-08-25','C1','KLAS',0,'김상현','WP-005')`,
		`INSERT INTO as_receipts(as_id,as_number,customer_id,receipt_datetime,status,org_id,project_id) VALUES ('AS952','R2608-061','C1','2026-08-28 10:00:00','completed','O01','WP-020')`,
		`INSERT INTO work_tasks(task_id,work_type,title,status,org_id,assignee,assignee_user_id,project_id,source_type,source_id) VALUES
		 ('WT-930','maintenance','점검','waiting','O01','김상현','US','WP-005','maintenance','V930'),
		 ('WT-952','as','AS','complete','O01','김상현','US','WP-020','as','R2608-061'),
		 ('WT-3356','admin','대상이지만 담당자가 도서관','waiting','O01','도서관직원','UL',NULL,'',''),
		 ('WT-OTHER','maintenance','대상 아님','waiting','O01','김상현','US','WP-005','','')`,
		`DELETE FROM app_settings WHERE setting_key='migration_125_done'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	applySITaskMoveV125(db)
	get := func(q string) string {
		var s string
		_ = db.QueryRow(q).Scan(&s)
		return s
	}
	if got := get(`SELECT org_id||'/'||COALESCE(project_id,'') FROM work_tasks WHERE task_id='WT-930'`); got != "O03/WP-020" {
		t.Fatalf("WT-930 %s", got)
	}
	if got := get(`SELECT org_id||'/'||COALESCE(project_id,'') FROM work_tasks WHERE task_id='WT-952'`); got != "O03/WP-020" {
		t.Fatalf("WT-952 %s", got)
	}
	if got := get(`SELECT COALESCE(project_id,'') FROM maintenance_visits WHERE visit_id='V930'`); got != "WP-020" {
		t.Fatalf("방문 사업 %s", got)
	}
	if got := get(`SELECT org_id FROM as_receipts WHERE as_id='AS952'`); got != "O03" {
		t.Fatalf("접수 소속 %s", got)
	}
	if got := get(`SELECT org_id FROM work_tasks WHERE task_id='WT-3356'`); got != "O01" {
		t.Fatalf("담당자가 SI가 아니면 옮기지 않는다 %s", got)
	}
	if got := get(`SELECT org_id FROM work_tasks WHERE task_id='WT-OTHER'`); got != "O01" {
		t.Fatalf("대상 ID가 아니면 옮기지 않는다 %s", got)
	}
	// 한 번만
	_, _ = db.Exec(`UPDATE work_tasks SET org_id='O01' WHERE task_id='WT-930'`)
	applySITaskMoveV125(db)
	if got := get(`SELECT org_id FROM work_tasks WHERE task_id='WT-930'`); got != "O01" {
		t.Fatalf("두 번째 실행이 다시 옮겼다 %s", got)
	}
}

// 95-244 마이그레이션 126: 087 이 되돌린 124·125 대상의 소속을 다시 옮긴다(되돌려진 건만).
func TestReapplyTaskOrg244(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "re244.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,is_active) VALUES ('O01','O01','도서관','1'),('O03','O03','SI','1'),('O05','O05','사업관리','1')`,
		`CREATE TABLE IF NOT EXISTS task_org_fix_124 (task_id TEXT PRIMARY KEY, before_org TEXT, after_org TEXT NOT NULL, applied_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS si_task_move_125 (kind TEXT NOT NULL, ref_id TEXT NOT NULL, before_value TEXT, after_value TEXT, applied_at TEXT, PRIMARY KEY (kind, ref_id))`,
		`INSERT INTO task_org_fix_124(task_id,before_org,after_org) VALUES ('A','O01','O05'),('B','O01','O05')`,
		`INSERT INTO si_task_move_125(kind,ref_id,before_value,after_value) VALUES ('task_org','C','O01','O03'),('task_org','D','O01','O03'),('task_project','C','','WP-020')`,
		`INSERT INTO work_tasks(task_id,work_type,title,status,org_id) VALUES
		 ('A','maintenance','a','waiting','O01'),('B','maintenance','b','waiting','O02'),
		 ('C','maintenance','c','waiting','O01'),('D','maintenance','d','waiting','O03')`,
		`DELETE FROM app_settings WHERE setting_key='migration_126_done'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	applySITaskMoveV126(db)
	org := func(id string) string {
		var o string
		_ = db.QueryRow(`SELECT org_id FROM work_tasks WHERE task_id=?`, id).Scan(&o)
		return o
	}
	if org("A") != "O05" || org("C") != "O03" {
		t.Fatalf("되돌려진 건을 다시 옮기지 못했다 A=%s C=%s", org("A"), org("C"))
	}
	if org("B") != "O02" {
		t.Fatalf("그 사이 다른 조직으로 바꾼 건을 건드렸다 B=%s", org("B"))
	}
	if org("D") != "O03" {
		t.Fatalf("이미 옮겨진 건이 바뀌었다 D=%s", org("D"))
	}
}
