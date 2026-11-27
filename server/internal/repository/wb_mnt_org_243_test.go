package repository

import (
	"path/filepath"
	"testing"

	"customer-support/internal/model"
)

// 95-243: 점검 방문 일일업무의 소속 조직 = 담당자 조직 → 점검계획 조직 → 사이트 조직. 동기화는 이미 있는 소속을 되돌리지 않는다.
func TestMaintenanceTaskOrgFollowsAssignee243(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "m243.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,is_active) VALUES ('O01','O01','도서관','1'),('O02','O02','미디어','1'),('O05','O05','사업관리','1')`,
		`INSERT INTO users(user_id,username,password_hash,full_name,role,is_active,org_id,email) VALUES
		 ('UP','pns','x','박노선','support',1,'O05','p@a'),
		 ('UD1','d1','x','동명이인','tech',1,'O01','d1@a'),('UD2','d2','x','동명이인','tech',1,'O02','d2@a')`,
		`INSERT INTO customers(customer_id,org_name,official_name,is_active,org_id) VALUES ('C1','공주시청','공주시청',1,'O01')`,
		`INSERT INTO maintenance_plans(plan_id,plan_year,title,status,org_id) VALUES ('MP2',2026,'테크센터 계획','approved','O02')`,
		`INSERT INTO maintenance_visits(visit_id,plan_id,visit_date,customer_id,product_type,completed,assignee) VALUES
		 ('V1','MP2','2026-11-13','C1','KLAS',0,'박노선'),
		 ('V2','MP2','2026-11-16','C1','KLAS',0,'동명이인'),
		 ('V3','MP2','2026-11-17','C1','KLAS',0,'')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	r := NewWBRepo(db)
	if _, err := r.ensureMaintenanceTasks("", "", "", ""); err != nil {
		t.Fatal(err)
	}
	org := func(visit string) string {
		var o string
		_ = db.QueryRow(`SELECT COALESCE(org_id,'') FROM work_tasks WHERE source_type='maintenance' AND source_id=?`, visit).Scan(&o)
		return o
	}
	if org("V1") != "O05" {
		t.Fatalf("담당자(사업관리팀) 조직이어야 한다: %q", org("V1"))
	}
	if org("V2") != "O02" {
		t.Fatalf("같은 이름이 여러 조직이면 담당자로 정하지 않고 점검계획 조직: %q", org("V2"))
	}
	if org("V3") != "O02" {
		t.Fatalf("담당자가 없으면 점검계획 조직: %q", org("V3"))
	}
	// 동기화(방문 담당·일정 변경)가 이미 있는 소속을 사이트(O01) 조직으로 덮어쓰지 않는다
	if _, err := db.Exec(`UPDATE maintenance_visits SET visit_date='2026-11-20' WHERE visit_id='V1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SyncMaintenanceTaskFromVisit("V1"); err != nil {
		t.Fatal(err)
	}
	if org("V1") != "O05" {
		t.Fatalf("동기화가 소속을 바꿨다: %q", org("V1"))
	}
	var wd string
	_ = db.QueryRow(`SELECT work_date FROM work_tasks WHERE source_id='V1'`).Scan(&wd)
	if wd != "2026-11-20" {
		t.Fatalf("일정 동기화는 그대로 되어야 한다 %s", wd)
	}
	// 사용자가 바로잡은 값(O05→O02)도 다시 동기화로 O01 이 되지 않는다
	_, _ = db.Exec(`UPDATE work_tasks SET org_id='O02' WHERE source_id='V1'`)
	_, _ = db.Exec(`UPDATE maintenance_visits SET visit_date='2026-11-21' WHERE visit_id='V1'`)
	_, _ = r.SyncMaintenanceTaskFromVisit("V1")
	if org("V1") != "O02" {
		t.Fatalf("정정한 소속이 되돌려졌다: %q", org("V1"))
	}
	_ = model.OrgIDUnassigned
}

// 95-244: 서버를 켤 때마다 도는 출처 보정(087)이 점검 업무의 소속을 사이트·고객 조직으로 되돌리지 않는다.
func TestStartupOrgCorrectionKeepsMaintenanceTaskOrg244(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "m244.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,is_active) VALUES ('O01','O01','도서관','1'),('O05','O05','사업관리','1')`,
		`INSERT INTO customers(customer_id,org_name,official_name,is_active,org_id) VALUES ('C1','공주시청','공주시청',1,'O01')`,
		`INSERT INTO maintenance_plans(plan_id,plan_year,title,status,org_id) VALUES ('MP1',2026,'계획','approved','O02')`,
		`INSERT INTO maintenance_visits(visit_id,plan_id,visit_date,customer_id,product_type,completed,assignee) VALUES ('V1','MP1','2026-11-13','C1','KLAS',0,'박노선')`,
		`INSERT INTO work_tasks(task_id,work_type,title,status,org_id,assignee,source_type,source_id) VALUES ('T1','maintenance','점검','waiting','O05','박노선','maintenance','V1')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	if _, _, err := CorrectWorkTaskOrgFromSource(db); err != nil {
		t.Fatal(err)
	}
	var o string
	_ = db.QueryRow(`SELECT org_id FROM work_tasks WHERE task_id='T1'`).Scan(&o)
	if o != "O05" {
		t.Fatalf("보정이 점검 업무 소속을 사이트 조직으로 되돌렸다: %q", o)
	}
}
