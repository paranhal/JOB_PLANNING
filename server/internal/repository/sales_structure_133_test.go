package repository

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// 95-264: 마이그레이션 133 멱등 · 구 DB 순서(131 없음 → 131 → 133).

func tableExists133(db *sql.DB, name string) bool {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n)
	return n > 0
}

func TestMigration133CreatesTablesAndColumnsIdempotent(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "m133.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, tb := range []string{"sales_phases", "sales_packages", "sales_plans", "sales_plan_sites"} {
		if !tableExists133(db, tb) {
			t.Fatalf("%s 테이블이 없다", tb)
		}
	}
	for _, col := range []string{"package_id", "plan_id"} {
		if !tableHasColumn(db, "sales_activities", col) {
			t.Fatalf("sales_activities.%s 없음", col)
		}
	}
	var done string
	_ = db.QueryRow(`SELECT setting_value FROM app_settings WHERE setting_key='migration_133_done'`).Scan(&done)
	if done == "" {
		t.Fatal("migration_133_done 이 기록되지 않았다")
	}
	// 플래그를 지워 다시 돌려도(2회 실행) 오류 없이 같은 상태
	if _, err := db.Exec(`DELETE FROM app_settings WHERE setting_key='migration_133_done'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sales_phases(phase_id, sales_id, name) VALUES('P1','S1','keep')`); err != nil {
		t.Fatal(err)
	}
	applySalesStructureV133(db)
	applySalesStructureV133(db)
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM sales_phases`).Scan(&n)
	if n != 1 {
		t.Fatalf("재실행이 데이터를 건드렸다 %d", n)
	}
	// CHECK 제약
	if _, err := db.Exec(`INSERT INTO sales_phases(phase_id, sales_id, name, weight) VALUES('P2','S1','x',0)`); err == nil {
		t.Fatal("weight 0 이 들어갔다")
	}
	if _, err := db.Exec(`INSERT INTO sales_packages(package_id, phase_id, sales_id, name, track_mode) VALUES('K1','P1','S1','x','bad')`); err == nil {
		t.Fatal("잘못된 track_mode 가 들어갔다")
	}
}

// 구 DB: 131·132·133 이 모두 없는 상태에서 기동하면 순서대로 적용된다.
func TestMigration133OldDBOrder131To133(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := InitDB(path)
	if err != nil {
		t.Fatal(err)
	}
	// 131~133 이 적용되기 전 상태를 만든다
	for _, q := range []string{
		`DROP TABLE sales_plan_sites`, `DROP TABLE sales_plans`, `DROP TABLE sales_packages`, `DROP TABLE sales_phases`,
		`DROP TABLE sales_project_sites`,
		`DROP INDEX IF EXISTS ix_sact_pkg`, `DROP INDEX IF EXISTS ix_sa_site`, `DROP INDEX IF EXISTS ix_sales_act_site`,
		`ALTER TABLE sales_activities DROP COLUMN package_id`, `ALTER TABLE sales_activities DROP COLUMN plan_id`,
		`ALTER TABLE sales_activities DROP COLUMN site_customer_id`,
		`DELETE FROM app_settings WHERE setting_key IN ('migration_131_done','migration_132_done','migration_133_done')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	db2, err := InitDB(path)
	if err != nil {
		t.Fatalf("구 DB 기동 실패: %v", err)
	}
	defer db2.Close()
	for _, tb := range []string{"sales_project_sites", "sales_phases", "sales_packages", "sales_plans", "sales_plan_sites"} {
		if !tableExists133(db2, tb) {
			t.Fatalf("%s 없음", tb)
		}
	}
	for _, col := range []string{"site_customer_id", "package_id", "plan_id"} {
		if !tableHasColumn(db2, "sales_activities", col) {
			t.Fatalf("sales_activities.%s 없음", col)
		}
	}
}
