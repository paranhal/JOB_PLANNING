package repository

import (
	"database/sql"
	"testing"

	"customer-support/internal/model"
)

func syncLockSeed(t *testing.T) *sql.DB {
	t.Helper()
	db := orgDecisionDB(t)
	for _, q := range []string{
		`INSERT INTO as_receipts(as_id,as_number,customer_id,org_id) VALUES ('A1','N-A1','c','O02')`,
		`INSERT INTO work_tasks(task_id,title,org_id,source_type,source_id) VALUES ('T1','업무','O01','` + model.WBSourceAS + `','A1')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func scalar(t *testing.T, db *sql.DB, q string) string {
	t.Helper()
	var s string
	if err := db.QueryRow(q).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// 잠금/미잠금 × 기동 보정 2회.
func TestOrgSyncLockStartupRepair(t *testing.T) {
	for _, tc := range []struct {
		name        string
		unlock      bool
		wantOrg     string
		wantPending string
		secondNew   int
	}{
		{"잠금", false, "O01", "1", 0},
		{"해제", true, "O02", "0", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := syncLockSeed(t)
			if tc.unlock {
				if _, err := db.Exec(`INSERT INTO app_settings(setting_key,setting_value,updated_at) VALUES(?,?,'')`, SettingOrgSyncLock, "0"); err != nil {
					t.Fatal(err)
				}
			}
			n1, _, err := CorrectWorkTaskOrgFromSource(db)
			if err != nil {
				t.Fatal(err)
			}
			n2, _, err := CorrectWorkTaskOrgFromSource(db)
			if err != nil {
				t.Fatal(err)
			}
			if got := scalar(t, db, `SELECT org_id FROM work_tasks WHERE task_id='T1'`); got != tc.wantOrg {
				t.Errorf("org_id=%s want %s", got, tc.wantOrg)
			}
			if got := scalar(t, db, `SELECT COUNT(*) FROM org_resolve_pending`); got != tc.wantPending {
				t.Errorf("pending=%s want %s (1회=%d)", got, tc.wantPending, n1)
			}
			if n2 != tc.secondNew {
				t.Errorf("2회차 새 기록 %d, 기대 %d", n2, tc.secondNew)
			}
		})
	}
}

// 잠금/미잠금 × 동기화 쓰기 판정 2회.
func TestSyncMayWriteOrg(t *testing.T) {
	for _, tc := range []struct {
		name   string
		unlock bool
		want   bool
		rows   string
	}{{"잠금", false, false, "1"}, {"해제", true, true, "0"}} {
		t.Run(tc.name, func(t *testing.T) {
			db := syncLockSeed(t)
			if tc.unlock {
				_, _ = db.Exec(`INSERT INTO app_settings(setting_key,setting_value,updated_at) VALUES(?,?,'')`, SettingOrgSyncLock, "0")
			}
			r := &WBRepo{db: db}
			for i := 0; i < 2; i++ {
				if got := r.syncMayWriteOrg("T1", "as_sync", "O01", "O02"); got != tc.want {
					t.Errorf("%d회차 got %v", i+1, got)
				}
			}
			if !r.syncMayWriteOrg("T1", "as_sync", "O01", "O01") || !r.syncMayWriteOrg("T1", "as_sync", "O01", "") {
				t.Error("같은 조직·빈 원본은 항상 통과")
			}
			if got := scalar(t, db, `SELECT COUNT(*) FROM org_resolve_pending`); got != tc.rows {
				t.Errorf("pending=%s", got)
			}
		})
	}
}

func TestResolveOrgPending(t *testing.T) {
	setup := func() (*sql.DB, int64) {
		db := syncLockSeed(t)
		if _, _, err := CorrectWorkTaskOrgFromSource(db); err != nil {
			t.Fatal(err)
		}
		rows, _ := ListOrgPending(db, OrgAll, "")
		if len(rows) != 1 {
			t.Fatalf("pending %d", len(rows))
		}
		return db, rows[0].ID
	}
	db, id := setup()
	if _, err := ResolveOrgPending(db, []int64{id}, OrgPendingAccepted, "짧", "u", "관리", OrgAll); err != ErrOrgDecisionReason {
		t.Errorf("사유 검사 %v", err)
	}
	if n, _ := ResolveOrgPending(db, []int64{id}, OrgPendingAccepted, "사유가 충분함", "u", "관리", "O03"); n != 0 {
		t.Errorf("타 조직 범위인데 처리됨 %d", n)
	}
	if scalar(t, db, `SELECT org_id FROM work_tasks WHERE task_id='T1'`) != "O01" {
		t.Fatal("처리 전에 바뀜")
	}
	if n, err := ResolveOrgPending(db, []int64{id}, OrgPendingAccepted, "원본 조직으로 이전", "u", "관리", OrgAll); err != nil || n != 1 {
		t.Fatalf("accept %d %v", n, err)
	}
	if scalar(t, db, `SELECT org_id FROM work_tasks WHERE task_id='T1'`) != "O02" ||
		scalar(t, db, `SELECT COUNT(*) FROM data_change_logs WHERE entity_id='T1'`) != "1" {
		t.Error("이전·감사 기록 안 됨")
	}
	if n, _ := ResolveOrgPending(db, []int64{id}, OrgPendingAccepted, "원본 조직으로 이전", "u", "관리", OrgAll); n != 0 {
		t.Error("두 번 처리됨")
	}
	db2, id2 := setup()
	if n, _ := ResolveOrgPending(db2, []int64{id2}, OrgPendingDismissed, "현재 소속 유지", "u", "관리", "O01"); n != 1 || scalar(t, db2, `SELECT org_id FROM work_tasks WHERE task_id='T1'`) != "O01" {
		t.Error("dismiss 는 소속을 바꾸지 않는다")
	}
	// 유지한 뒤 다시 기동 보정을 해도 같은 건은 다시 열리지 않는다.
	if n, _, _ := CorrectWorkTaskOrgFromSource(db2); n != 0 {
		t.Errorf("처리한 건이 다시 기록됨 %d", n)
	}
}
