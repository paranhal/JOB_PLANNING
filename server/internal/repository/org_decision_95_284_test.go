package repository

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func orgDecisionDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := InitDB(filepath.Join(t.TempDir(), "orgdec.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys=OFF`); err != nil { // 고객 행 없이 건만 만든다
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,kind,is_active,sort_order) VALUES ('O02','O02','미디어','business',1,20)`,
		`INSERT INTO users(user_id,username,password_hash,full_name,role,is_active,org_id) VALUES
			('uA','a','x','도서관담당','tech',1,'O01'),('uA2','a2','x','도서관담당2','tech',1,'O01'),('uB','b','x','미디어담당','tech',1,'O02')`,
		`INSERT INTO maintenance_plans(plan_id,org_id,plan_year,title) VALUES ('P1','O01',2026,'계획')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

func orgDecisionSeed(t *testing.T, db *sql.DB, kind, id string) {
	t.Helper()
	var q string
	switch kind {
	case OrgDecisionAS:
		q = `INSERT INTO as_receipts(as_id,as_number,customer_id,org_id,assigned_to,assigned_user_id) VALUES ('` + id + `','N-` + id + `','c','O01','도서관담당','uA')`
	case OrgDecisionTask:
		q = `INSERT INTO work_tasks(task_id,title,org_id,assignee,assignee_user_id) VALUES ('` + id + `','업무','O01','도서관담당','uA')`
	case OrgDecisionVisit:
		q = `INSERT INTO maintenance_visits(visit_id,plan_id,visit_date,customer_id,assignee,assignee_user_id) VALUES ('` + id + `','P1','2026-12-01','c','도서관담당','uA')`
	}
	if _, err := db.Exec(q); err != nil {
		t.Fatal(err)
	}
}

// TestOrgDecisionApplyTable 95-284 §4.2: 종류 × 선택 × 입력 오류. 오류면 아무것도 저장되지 않는다.
func TestOrgDecisionApplyTable(t *testing.T) {
	type want struct {
		err          error
		org, perform string
		assigneeID   string
		logged       bool
	}
	cases := []struct {
		name, kind, choice, assignee, reason string
		w                                    want
	}{
		{"AS 소속 이전", OrgDecisionAS, OrgChoiceTransfer, "uB", "조직 이동 확정", want{nil, "O02", "", "uB", true}},
		{"업무 소속 이전", OrgDecisionTask, OrgChoiceTransfer, "uB", "조직 이동 확정", want{nil, "O02", "", "uB", true}},
		{"점검 소속 이전 불가", OrgDecisionVisit, OrgChoiceTransfer, "uB", "조직 이동 확정", want{ErrOrgDecisionVisit, "O01", "", "uA", false}},
		{"AS 소속 유지·타조직 수행", OrgDecisionAS, OrgChoiceKeep, "uB", "타조직이 수행", want{nil, "O01", "O02", "uB", true}},
		{"업무 소속 유지", OrgDecisionTask, OrgChoiceKeep, "uB", "타조직이 수행", want{nil, "O01", "O02", "uB", true}},
		{"점검 소속 유지", OrgDecisionVisit, OrgChoiceKeep, "uB", "타조직이 수행", want{nil, "O01", "O02", "uB", true}},
		{"AS 담당자 변경", OrgDecisionAS, OrgChoiceChange, "uA2", "다시 배정", want{nil, "O01", "", "uA2", true}},
		{"업무 담당자 변경", OrgDecisionTask, OrgChoiceChange, "uA2", "다시 배정", want{nil, "O01", "", "uA2", true}},
		{"점검 담당자 변경", OrgDecisionVisit, OrgChoiceChange, "uA2", "다시 배정", want{nil, "O01", "", "uA2", true}},
		{"변경에 타조직 사람", OrgDecisionAS, OrgChoiceChange, "uB", "다시 배정", want{ErrOrgDecisionChangeIn, "O01", "", "uA", false}},
		{"사유 4자", OrgDecisionAS, OrgChoiceKeep, "uB", "네글자임", want{ErrOrgDecisionReason, "O01", "", "uA", false}},
		{"사유 공백", OrgDecisionTask, OrgChoiceTransfer, "uB", "      ", want{ErrOrgDecisionReason, "O01", "", "uA", false}},
		{"선택 없음", OrgDecisionAS, "", "uB", "사유가 충분함", want{ErrOrgDecisionChoice, "O01", "", "uA", false}},
		{"담당자 없음", OrgDecisionAS, OrgChoiceKeep, "", "사유가 충분함", want{ErrOrgDecisionAssignee, "O01", "", "uA", false}},
		{"같은 조직 이전", OrgDecisionTask, OrgChoiceTransfer, "uA2", "사유가 충분함", want{ErrOrgDecisionSame, "O01", "", "uA", false}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := orgDecisionDB(t)
			orgDecisionSeed(t, db, tc.kind, "X1")
			repo := NewOrgDecisionRepo(db)
			err := repo.Apply(OrgDecisionInput{Kind: tc.kind, ID: "X1", Choice: tc.choice, NewAssigneeID: tc.assignee, Reason: tc.reason, ActorID: "adm", Actor: "관리"})
			if err != tc.w.err {
				t.Fatalf("err=%v want %v", err, tc.w.err)
			}
			got, e := repo.Load(tc.kind, "X1")
			if e != nil {
				t.Fatal(e)
			}
			if got.OrgID != tc.w.org || got.PerformOrgID != tc.w.perform || got.AssigneeUserID != tc.w.assigneeID {
				t.Errorf("저장 상태 org=%s perform=%s assignee=%s want %s/%s/%s", got.OrgID, got.PerformOrgID, got.AssigneeUserID, tc.w.org, tc.w.perform, tc.w.assigneeID)
			}
			var n int
			_ = db.QueryRow(`SELECT COUNT(*) FROM data_change_logs WHERE entity_id='X1' AND summary LIKE '조직 귀속 선택%'`).Scan(&n)
			if (n == 1) != tc.w.logged || n > 1 {
				t.Errorf("감사 기록 %d건, 기대 %v", n, tc.w.logged)
			}
		})
	}
}

// 수행 조직이 확정되면 수행 조직에서도 보이고, 선택 전에는 보이지 않는다.
func TestOrgDecisionKeepMakesVisibleToPerformOrg(t *testing.T) {
	db := orgDecisionDB(t)
	orgDecisionSeed(t, db, OrgDecisionAS, "X1")
	count := func(org string) int {
		frag, args, err := AppendVisibleOrgSQL("ar", org)
		if err != nil {
			t.Fatal(err)
		}
		sqlStr := `SELECT COUNT(*) FROM as_receipts ar WHERE 1=1` + frag
		var n int
		if err := db.QueryRow(sqlStr, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count("O02") != 0 || count("O01") != 1 {
		t.Fatal("선택 전 가시성이 다름")
	}
	if err := NewOrgDecisionRepo(db).Apply(OrgDecisionInput{Kind: OrgDecisionAS, ID: "X1", Choice: OrgChoiceKeep, NewAssigneeID: "uB", Reason: "타조직이 수행"}); err != nil {
		t.Fatal(err)
	}
	if count("O02") != 1 || count("O01") != 1 {
		t.Errorf("keep 후 O01=%d O02=%d", count("O01"), count("O02"))
	}
}

func TestOrgDecisionNeeded(t *testing.T) {
	for _, tc := range []struct {
		own, perf, as string
		want          bool
	}{
		{"O01", "", "O02", true}, {"O01", "", "O01", false}, {"O01", "O02", "O02", false},
		{"", "", "O02", false}, {"O01", "", "", false}, {"O01", "", OrgAll, false},
	} {
		if got := OrgDecisionNeeded(tc.own, tc.perf, tc.as); got != tc.want {
			t.Errorf("%+v got %v", tc, got)
		}
	}
}
