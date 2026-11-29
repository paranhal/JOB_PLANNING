package repository

import (
	"path/filepath"
	"testing"
)

// 95-250 마이그레이션 127: 미래로 들어간 AS 완료일시를 업무 완료일(11/25) 처리 시각으로. 조건에 맞는 건만, 한 번만, 전후 기록.
func TestASCompleteFix250(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "asfix.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`INSERT INTO customers(customer_id,org_name,official_name,is_active,org_id) VALUES ('C1','학교','학교',1,'O01')`,
		`INSERT INTO as_receipts(as_id,as_number,customer_id,receipt_datetime,start_datetime,complete_datetime,status,org_id) VALUES
		 ('R2611-098','R2611-098','C1','2026-11-25 18:03:00','2026-12-04 17:50:00','2026-12-04 18:00:00','completed','O01'),
		 ('R2611-100','R2611-100','C1','2026-11-25 18:07:00','2026-11-30 17:50:00','2026-11-30 18:00:00','completed','O01'),
		 ('R2611-101','R2611-101','C1','2026-11-25 18:09:00','2026-11-25 18:10:00','2026-11-25 18:11:55','completed','O01')`,
		`INSERT INTO as_processes(process_id,as_id,process_datetime,worker,work_type,work_content,process_number,result_code,time_spent) VALUES
		 ('P98','R2611-098','2026-11-25 18:07:15','최혜영','inquiry','중지','R2611-098-P01','done',30),
		 ('P100','R2611-100','2026-11-25 18:09:16','최혜영','inquiry','중지','R2611-100-P01','done',30),
		 ('P101','R2611-101','2026-11-25 18:11:55','최혜영','inquiry','중지','R2611-101-P01','done',30)`,
		`INSERT INTO work_tasks(task_id,work_type,title,status,org_id,source_type,source_id,work_date,complete_date) VALUES
		 ('WT-3988','as','a','complete','O01','as','R2611-098','2026-12-04','2026-11-25'),
		 ('WT-3990','as','b','complete','O01','as','R2611-100','2026-11-30','2026-11-25'),
		 ('WT-3991','as','c','complete','O01','as','R2611-101','2026-11-30','2026-11-25')`,
		`DELETE FROM app_settings WHERE setting_key='migration_127_done'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	applyASCompleteFixV127(db)
	get := func(id string) string {
		var s string
		_ = db.QueryRow(`SELECT strftime('%Y-%m-%d %H:%M:%S', complete_datetime) FROM as_receipts WHERE as_id=?`, id).Scan(&s)
		return s
	}
	if get("R2611-098") != "2026-11-25 18:07:15" || get("R2611-100") != "2026-11-25 18:09:16" {
		t.Fatalf("완료일시 정정 안 됨 %s %s", get("R2611-098"), get("R2611-100"))
	}
	if get("R2611-101") != "2026-11-25 18:11:55" {
		t.Fatalf("이미 11/25 인 건이 바뀌었다 %s", get("R2611-101"))
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM as_complete_fix_127`).Scan(&n)
	if n != 2 {
		t.Fatalf("전후 기록 %d (미래였던 2건만)", n)
	}
	_, _ = db.Exec(`UPDATE as_receipts SET complete_datetime='2026-12-04 18:00:00' WHERE as_id='R2611-098'`)
	applyASCompleteFixV127(db)
	if get("R2611-098") != "2026-12-04 18:00:00" {
		t.Fatal("두 번째 실행이 다시 바꿨다")
	}
}
