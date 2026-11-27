package repository

import (
	"path/filepath"
	"testing"
)

// 95-242 마이그레이션 123: 담당자 소속 O05 로 정정, 조건에 맞는 건만, 한 번만, 전후 기록.
func TestTaskOrgFix242(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "o242.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,is_active) VALUES ('O05','O05','사업관리팀','1')`,
		`INSERT INTO users(user_id,username,password_hash,full_name,role,is_active,org_id,email) VALUES ('UP','pns','x','박노선','support',1,'O05','p@a')`,
		`INSERT INTO work_tasks(task_id,work_type,title,status,org_id,assignee) VALUES
		 ('WT-3709','maintenance','점검A','waiting','O01','박노선'),
		 ('WT-3710','maintenance','점검B','waiting','O02','박노선'),
		 ('WT-X','maintenance','다른건','waiting','O01','박노선')`,
		`DELETE FROM app_settings WHERE setting_key='migration_123_done'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	applyTaskOrgFixV123(db)
	org := func(id string) string {
		var o string
		_ = db.QueryRow(`SELECT org_id FROM work_tasks WHERE task_id=?`, id).Scan(&o)
		return o
	}
	if org("WT-3709") != "O05" {
		t.Fatalf("정정 안 됨 %s", org("WT-3709"))
	}
	if org("WT-3710") != "O02" || org("WT-X") != "O01" {
		t.Fatal("조건에 맞지 않거나 대상이 아닌 건을 바꿨다")
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM task_org_fix_123`).Scan(&n)
	if n != 1 {
		t.Fatalf("전후 기록 %d", n)
	}
	_, _ = db.Exec(`UPDATE work_tasks SET org_id='O01' WHERE task_id='WT-3709'`)
	applyTaskOrgFixV123(db)
	if org("WT-3709") != "O01" {
		t.Fatal("두 번째 실행이 다시 바꿨다")
	}
}
