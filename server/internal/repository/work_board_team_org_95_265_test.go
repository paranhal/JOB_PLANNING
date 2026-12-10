package repository

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"customer-support/internal/model"
)

// 95-265: 대시보드 「팀 전체 · 지연」은 업무의 조직과 담당자의 현재 소속 조직이 모두 같은 업무만 보여 준다.

func teamOrgDB265(t *testing.T) (*sql.DB, *WorkBoardRepo) {
	t.Helper()
	db, err := InitDB(filepath.Join(t.TempDir(), "team265.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, u := range [][4]string{
		{"U-LIB", "도서관직원", "O01", "tech"},
		{"U-SI", "에스아이직원", "O03", "tech"},
		{"U-MED", "미디어직원", "O02", "tech"},
	} {
		if _, err := db.Exec(`INSERT INTO users (user_id, username, password_hash, full_name, role, org_id, is_active) VALUES (?,?,?,?,?,?,1)`,
			u[0], u[0], "x", u[1], u[3], u[2]); err != nil {
			t.Fatalf("user %s: %v", u[0], err)
		}
	}
	return db, NewWorkBoardRepo(db)
}

func delayedTask265(t *testing.T, db *sql.DB, id, org, assignee, uid string) {
	t.Helper()
	past := time.Now().AddDate(0, 0, -10).Format("2006-01-02")
	if _, err := db.Exec(`INSERT INTO work_tasks (task_id, title, work_type, status, due_date, assignee, assignee_user_id, org_id, created_by_user_id)
		VALUES (?,?,?,?,?,?,?,?,?)`, id, "지연 "+id, "admin", "waiting", past, assignee, uid, org, uid); err != nil {
		t.Fatalf("task %s: %v", id, err)
	}
}

func ids265(items []model.WorkListItem) string {
	var s []string
	for _, it := range items {
		s = append(s, it.RefID)
	}
	return strings.Join(s, ",")
}

func TestTeamDelayedScopedByOrg265(t *testing.T) {
	db, wb := teamOrgDB265(t)
	delayedTask265(t, db, "T-LIB", "O01", "도서관직원", "U-LIB")
	delayedTask265(t, db, "T-SI", "O03", "에스아이직원", "U-SI")
	delayedTask265(t, db, "T-MIX1", "O01", "에스아이직원", "U-SI") // 업무=도서관, 담당자=SI
	delayedTask265(t, db, "T-MIX2", "O03", "도서관직원", "U-LIB") // 업무=SI, 담당자=도서관
	delayedTask265(t, db, "T-NOASSIGN", "O01", "", "")

	lib, err := wb.ListBucketOrg(model.WorkBucketDelayed, "", nil, "O01", 0)
	if err != nil {
		t.Fatal(err)
	}
	got := ids265(lib)
	if strings.Contains(got, "T-SI") || strings.Contains(got, "T-MIX") {
		t.Fatalf("도서관 팀 전체에 타 조직 업무: %s", got)
	}
	if !strings.Contains(got, "T-LIB") || !strings.Contains(got, "T-NOASSIGN") {
		t.Fatalf("도서관 업무가 빠졌다: %s", got)
	}
	si, _ := wb.ListBucketOrg(model.WorkBucketDelayed, "", nil, "O03", 0)
	if g := ids265(si); strings.Contains(g, "T-LIB") || strings.Contains(g, "T-MIX") || strings.Contains(g, "T-NOASSIGN") || !strings.Contains(g, "T-SI") {
		t.Fatalf("SI 조회: %s", g)
	}
	all, _ := wb.ListBucketOrg(model.WorkBucketDelayed, "", nil, OrgAll, 0)
	for _, id := range []string{"T-LIB", "T-SI", "T-MIX1", "T-MIX2", "T-NOASSIGN"} {
		if !strings.Contains(ids265(all), id) {
			t.Fatalf("OrgAll 에서 %s 가 빠졌다: %s", id, ids265(all))
		}
	}
	// 담당자 표기는 지우지 않는다(업무를 제외할 뿐)
	for _, it := range lib {
		if it.RefID == "T-LIB" && it.Assignee != "도서관직원" {
			t.Fatalf("담당자 표기가 바뀌었다: %q", it.Assignee)
		}
	}
	// limit
	if one, _ := wb.ListBucketOrg(model.WorkBucketDelayed, "", nil, "O01", 1); len(one) != 1 {
		t.Fatalf("limit: %d", len(one))
	}
}

func TestTeamDashStatsScopedByOrg265(t *testing.T) {
	db, wb := teamOrgDB265(t)
	delayedTask265(t, db, "T-LIB", "O01", "도서관직원", "U-LIB")
	delayedTask265(t, db, "T-SI", "O03", "에스아이직원", "U-SI")
	delayedTask265(t, db, "T-MIX", "O01", "에스아이직원", "U-SI")
	today := time.Now().Format("2006-01-02")
	for _, r := range [][3]string{{"T-TODAY-LIB", "O01", "도서관직원"}, {"T-TODAY-SI", "O03", "에스아이직원"}} {
		uid := map[string]string{"도서관직원": "U-LIB", "에스아이직원": "U-SI"}[r[2]]
		if _, err := db.Exec(`INSERT INTO work_tasks (task_id, title, work_type, status, work_date, due_date, assignee, assignee_user_id, org_id, created_by_user_id)
			VALUES (?,?,?,?,?,?,?,?,?,?)`, r[0], r[0], "admin", "waiting", today, today, r[2], uid, r[1], uid); err != nil {
			t.Fatal(err)
		}
	}
	// 팀 전체(조직 O01): 지연·오늘·열린 건수와 목록 모두 도서관 것만
	stats, todayL, delayedL, _, _, err := wb.DashHomeOrg("", nil, "O01", 20, 20, 20, 20)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Delayed != 1 || ids265(delayedL) != "T-LIB" {
		t.Fatalf("팀 지연: stats=%d list=%s", stats.Delayed, ids265(delayedL))
	}
	if ids265(todayL) != "T-TODAY-LIB" {
		t.Fatalf("팀 오늘: %s", ids265(todayL))
	}
	// 전사: 기존과 같다
	statsAll, _, delAll, _, _, _ := wb.DashHomeOrg("", nil, OrgAll, 20, 20, 20, 20)
	if statsAll.Delayed != 3 || len(delAll) != 3 {
		t.Fatalf("전사 지연: %d/%d", statsAll.Delayed, len(delAll))
	}
	// 개인(mine) 집계는 기존 동작: 도서관 직원 본인에게 온 타 조직(SI) 업무도 보인다(공동 작업·배정)
	delayedTask265(t, db, "T-COOP", "O03", "도서관직원", "U-LIB")
	_, _, mineDel, _, _, _ := wb.DashHomeOrg("U-LIB", []string{"도서관직원"}, "O01", 20, 20, 20, 20)
	if !strings.Contains(ids265(mineDel), "T-COOP") {
		t.Fatalf("mine 지연에서 본인에게 온 타 조직 업무가 사라졌다: %s", ids265(mineDel))
	}
	_, _, teamDel, _, _, _ := wb.DashHomeOrg("", nil, "O01", 20, 20, 20, 20)
	if strings.Contains(ids265(teamDel), "T-COOP") {
		t.Fatalf("팀 전체에 타 조직 업무: %s", ids265(teamDel))
	}
}
