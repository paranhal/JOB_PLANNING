package repository

import (
	"path/filepath"
	"testing"
)

// 95-224 마이그레이션 128: category_code 컬럼 추가 + activity_kind 값 복사, 멱등, 되돌리기.
func TestMigration128CategoryCode(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "m128.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if !tableHasColumn(db, "work_tasks", "category_code") {
		t.Fatal("category_code 컬럼이 없다")
	}
	for _, q := range []string{
		`INSERT INTO work_projects(project_id,name,status,org_id,project_kind) VALUES ('WPX','사업','active','O01','project')`,
		`INSERT INTO work_tasks(task_id,title,work_type,status,org_id,activity_kind) VALUES ('K1','구분','admin','todo','O01','mgmt')`,
		`INSERT INTO work_tasks(task_id,title,work_type,status,org_id,project_id) VALUES ('K2','사업','admin','todo','O01','WPX')`,
		`INSERT INTO work_tasks(task_id,title,work_type,status,org_id) VALUES ('K3','미분류','admin','todo','O01')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	// 같은 DB 에 다시 적용(1회 표식을 지워 재실행) → 복사, 두 번 돌려도 같다
	for i := 0; i < 2; i++ {
		_, _ = db.Exec(`DELETE FROM app_settings WHERE setting_key=?`, settingMigration128Done)
		applyWorkTaskCategoryCodeV128(db)
	}
	get := func(id string) (string, int) {
		var c *string
		_ = db.QueryRow(`SELECT category_code FROM work_tasks WHERE task_id=?`, id).Scan(&c)
		var n int
		_ = db.QueryRow(`SELECT COUNT(*) FROM work_category_128 WHERE task_id=?`, id).Scan(&n)
		if c == nil {
			return "", n
		}
		return *c, n
	}
	if c, n := get("K1"); c != "mgmt" || n != 1 {
		t.Fatalf("K1 category=%q log=%d", c, n)
	}
	if c, n := get("K2"); c != "" || n != 0 {
		t.Fatalf("사업 업무는 그대로여야 한다: %q %d", c, n)
	}
	if c, n := get("K3"); c != "" || n != 0 {
		t.Fatalf("미분류는 그대로여야 한다(자동 추정 금지): %q %d", c, n)
	}
	// down: category_code → activity_kind 복원
	down, err := leaveLedgerSQL("128_work_task_category_code.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = db.Exec(`UPDATE work_tasks SET category_code='growth' WHERE task_id='K1'`) // 전환 뒤 사후 지정한 값도 복원돼야 한다
	if _, err := db.Exec(down); err != nil {
		t.Fatal(err)
	}
	var ak string
	_ = db.QueryRow(`SELECT activity_kind FROM work_tasks WHERE task_id='K1'`).Scan(&ak)
	if ak != "growth" {
		t.Fatalf("down 후 activity_kind=%q want growth", ak)
	}
}

// 95-224 §1: 구분 지정·해제는 category_code 에만 기록하고(activity_kind 는 더 쓰지 않는다), 사업 연결 시 구분은 비운다.
func TestSetTaskActivityWritesCategoryCode(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "cc.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`INSERT INTO work_tasks(task_id,title,work_type,status,org_id) VALUES ('C1','구분','admin','todo','O01')`); err != nil {
		t.Fatal(err)
	}
	repo := NewWBRepo(db)
	if _, _, err := repo.SetTaskActivity("O01", "C1", "mgmt"); err != nil {
		t.Fatal(err)
	}
	var cc, ak *string
	_ = db.QueryRow(`SELECT category_code, activity_kind FROM work_tasks WHERE task_id='C1'`).Scan(&cc, &ak)
	if cc == nil || *cc != "mgmt" || ak != nil {
		t.Fatalf("category_code=%v activity_kind=%v", cc, ak)
	}
	if got := repo.TaskActivityKind("C1"); got != "mgmt" {
		t.Fatalf("TaskActivityKind=%q", got)
	}
	// 해제
	if _, _, err := repo.SetTaskActivity("O01", "C1", ""); err != nil {
		t.Fatal(err)
	}
	if got := repo.TaskActivityKind("C1"); got != "" {
		t.Fatalf("해제 뒤 %q", got)
	}
}
