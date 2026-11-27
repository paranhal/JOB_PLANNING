package handler

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"customer-support/internal/appclock"
	"customer-support/internal/repository"
)

// 95-227: KPI 건수는 (1) 오늘 이후 날짜를 뺀 구간과 같은 값이고 (2) 같은 사업이 두 행이어도 한 번만 센다.
func TestWeeklyKPIClippedAndDedupedByProject95_227(t *testing.T) {
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "kpi227.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,short_name,is_active,sort_order) VALUES ('O03','O03','SI사업팀','SI',1,3)`,
		`INSERT INTO customers(customer_id,org_name,official_name,is_active) VALUES ('C227','학교','학교',1)`,
		`INSERT INTO work_projects(project_id,name,status,org_id) VALUES ('WP227','사업227','active','O03')`,
		`INSERT INTO as_receipts(as_id,as_number,customer_id,receipt_datetime,complete_datetime,status,org_id,project_id) VALUES
		 ('AA','RA','C227','2026-11-24 10:00:00','2026-11-25 14:00:00','completed','O03','WP227'),
		 ('AB','RB','C227','2026-11-24 10:00:00','2026-11-30 18:00:00','completed','O03','WP227')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	repo := repository.NewStatsRepo(db)
	for i := 0; i < 2; i++ { // 같은 사업 두 행
		if _, err := repo.InsertWeeklyReportRow(repository.WeeklyReportRowInput{OrgID: "O03", DisplayName: "사업227", Kind: "project", ProjectID: "WP227", Active: true}); err != nil {
			t.Fatal(err)
		}
	}
	restore := appclock.SetFixed(time.Date(2026, 11, 27, 10, 0, 0, 0, time.Local))
	defer restore()
	kpi := func(week string) (int, int) {
		wm, _ := time.ParseInLocation("2006-01-02", week, time.Local)
		v, err := buildWeeklyReportView(repo, "O03", wm, false)
		if err != nil {
			t.Fatal(err)
		}
		as := 0
		for _, k := range v.KPI {
			if k.Label == "A/S 처리" {
				_, _ = fmtSscan(k.Value, &as)
			}
		}
		return as, len(v.Cards)
	}
	// 11/23 주(오늘 11/27): 11/25 완료 1건만, 두 행이어도 1건
	if as, cards := kpi("2026-11-30"); as != 1 || cards != 2 {
		t.Fatalf("회의일 11/30(실적 11/23 주) AS=%d 카드=%d want 1/2", as, cards)
	}
	// 11/30 주(아직 시작 전): 11/30 완료 입력은 집계에서 빠져 0건
	if as, _ := kpi("2026-12-07"); as != 0 {
		t.Fatalf("시작 전 주 AS=%d want 0", as)
	}
}

func fmtSscan(s string, n *int) (int, error) { return fmt.Sscanf(s, "%d건", n) }
