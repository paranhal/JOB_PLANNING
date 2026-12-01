package repository

import (
	"path/filepath"
	"testing"
)

// 95-234 마이그레이션 129: 취소 정보 컬럼 추가, 반차 정책 기본값 정정, 멱등, down.
func TestMigration129LeaveCancelInfo(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "m129.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, c := range []string{"cancel_by", "cancelled_at", "cancel_kind"} {
		if !tableHasColumn(db, "leave_requests", c) {
			t.Fatalf("%s 컬럼이 없다", c)
		}
	}
	// 옛 기본값(13:00) 정책 행이 있으면 14:00 으로 정정, 두 번 돌려도 같다
	if _, err := db.Exec(`INSERT OR REPLACE INTO leave_policies(org_id, half_am_end) VALUES ('O01','13:00')`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		_, _ = db.Exec(`DELETE FROM app_settings WHERE setting_key=?`, settingMigration129Done)
		applyLeaveCancelInfoV129(db)
	}
	var end string
	_ = db.QueryRow(`SELECT half_am_end FROM leave_policies WHERE org_id='O01'`).Scan(&end)
	if end != "14:00" {
		t.Fatalf("half_am_end=%q", end)
	}
	// 새 정책 행의 기본값도 14:00
	_, _ = db.Exec(`INSERT INTO leave_policies(org_id) VALUES ('O02')`)
	_ = db.QueryRow(`SELECT half_am_end FROM leave_policies WHERE org_id='O02'`).Scan(&end)
	if end != "14:00" {
		t.Fatalf("새 정책 기본값 %q", end)
	}
	down, err := leaveLedgerSQL("129_leave_cancel_info.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(down); err != nil {
		t.Fatal(err)
	}
	_ = db.QueryRow(`SELECT half_am_end FROM leave_policies WHERE org_id='O01'`).Scan(&end)
	if end != "13:00" {
		t.Fatalf("down 뒤 %q", end)
	}
}
