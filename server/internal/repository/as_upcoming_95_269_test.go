package repository

import (
	"path/filepath"
	"testing"
	"time"
)

// 95-269: 방문예정일이 아직 안 된 AS 는 지연으로 세지 않고 「진행예정」으로 표시하며, 경과일은 예정일 기준이다.
func TestASUpcomingScheduled269(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "asup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ex := func(q string, a ...interface{}) {
		t.Helper()
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	ex(`INSERT INTO customers(customer_id,org_name,official_name,is_active,org_id) VALUES('c1','기관','기관',1,'O01')`)
	now := time.Now()
	recv := now.AddDate(0, 0, -10).Format("2006-01-02 09:00:00")
	fut := now.AddDate(0, 0, 5).Format("2006-01-02")
	past := now.AddDate(0, 0, -2).Format("2006-01-02")
	ins := func(id, st, sched string) {
		ex(`INSERT INTO as_receipts(as_id,as_number,customer_id,receipt_datetime,status,org_id,visit_scheduled_date,symptom,urgency,created_at,updated_at)
			VALUES(?,?,?,?,?,'O01',?,'증상','normal',datetime('now'),datetime('now'))`, id, id, "c1", recv, st, sched)
	}
	ins("A-FUT", "in_progress", fut)   // 접수 10일 전, 예정일 미래 → 진행예정·경과 0·지연 아님
	ins("A-PAST", "in_progress", past) // 예정일이 2일 지남 → 경과 2(예정일 기준)
	ins("A-NOSCHED", "in_progress", "") // 예정일 없음 → 접수일 기준 10일
	r := NewASRepo(db)
	items, _, err := r.ListFiltered("O01", "", "", "", nil, "", "", 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]int{}
	up := map[string]bool{}
	for _, it := range items {
		by[it.ASID] = it.DaysElapsed
		up[it.ASID] = it.UpcomingScheduled
	}
	if by["A-FUT"] != 0 || !up["A-FUT"] {
		t.Fatalf("미래 예정: 경과=%d 진행예정=%v", by["A-FUT"], up["A-FUT"])
	}
	if by["A-PAST"] != 2 || up["A-PAST"] {
		t.Fatalf("예정일 지남: 경과=%d 진행예정=%v", by["A-PAST"], up["A-PAST"])
	}
	if by["A-NOSCHED"] != 10 || up["A-NOSCHED"] {
		t.Fatalf("예정일 없음: 경과=%d 진행예정=%v", by["A-NOSCHED"], up["A-NOSCHED"])
	}
	// 「접수 지연(3일↑)」 필터에서 미래 예정 건은 빠진다(지난 건·예정 없는 건은 남는다)
	od, total, err := r.ListFiltered("O01", "overdue", "", "", nil, "", "", 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, it := range od {
		got[it.ASID] = true
	}
	if total != 2 || got["A-FUT"] || !got["A-PAST"] || !got["A-NOSCHED"] {
		t.Fatalf("접수 지연 필터: total=%d %v", total, got)
	}
	// 저장 상태는 그대로
	var st string
	_ = db.QueryRow(`SELECT status FROM as_receipts WHERE as_id='A-FUT'`).Scan(&st)
	if st != "in_progress" {
		t.Fatalf("저장 상태가 바뀌었다: %s", st)
	}
}
