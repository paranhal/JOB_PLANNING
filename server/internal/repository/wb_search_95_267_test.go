package repository

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"customer-support/internal/model"
)

func TestParseSearchTerms95_267(t *testing.T) {
	cases := map[string][]string{
		"":                 nil,
		"   ":              nil,
		"  제민천   WT-3381 ": {"제민천", "wt-3381"},
		"WT3381":           {"wt-3381"},
		"ABC abc":          {"abc"},
	}
	for in, want := range cases {
		got := ParseSearchTerms(in)
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("%q → %v, want %v", in, got, want)
		}
	}
}

func TestMatchTaskTerms95_267(t *testing.T) {
	h := TaskSearchHay{TaskID: "WT-3381", Title: "제민천 2차 점검", Description: "50% 완료_메모 'a'", Customer: "공주시청", Sites: "한들물빛초등학교", Project: "BRT 사업", Assignees: []string{"박진규", "김순규"}, ASNumber: "AS-26-0001"}
	ok := func(q string, want bool) {
		t.Helper()
		if got := MatchTaskTerms(h, ParseSearchTerms(q)); got != want {
			t.Fatalf("%q → %v, want %v", q, got, want)
		}
	}
	ok("", true)
	ok("제민천", true)
	ok("제민천 2차", true)    // 여러 단어 AND
	ok("제민천 없는단어", false) // 하나라도 불일치
	ok("  제민천  ", true)   // 앞뒤 공백
	ok("wt-3381", true)   // 번호
	ok("WT3381", true)    // 하이픈 없는 번호
	ok("3381", true)      // 숫자만
	ok("3382", false)
	ok("한들", true)         // 사이트
	ok("공주시", true)        // 기관
	ok("brt", true)        // 대소문자(사업)
	ok("김순규", true)        // 공동 작업자 이름
	ok("as-26-0001", true) // AS 접수번호
	ok("50%", true)        // 특수문자는 글자 그대로
	ok("%", true)
	ok("_메모", true)
	ok("'a'", true)
	ok("100%", false)
	ok("ㄱㅈㅅㅊ", true) // 초성: 기관명 공주시청
	ok("ㅎㄷㅁㅂ", true) // 초성: 사이트명 한들물빛
	ok("ㅂㅈㄱ", false) // 담당자 이름 초성은 적용하지 않는다
	ok("ㅈㅁㅊ", false) // 제목 초성도 적용하지 않는다
	if MatchTaskTerms(h.HideAssignees(), ParseSearchTerms("박진규")) {
		t.Fatal("감춘 담당자 이름으로 일치하면 안 된다")
	}
}

func TestChoSung95_267(t *testing.T) {
	if got := ChoSung("공주시청 ABC 한들"); got != "ㄱㅈㅅㅊㅎㄷ" {
		t.Fatalf("%q", got)
	}
	if !IsChoTerm("ㄱㄴㅊ") || IsChoTerm("ㄱ나") || IsChoTerm("") {
		t.Fatal("IsChoTerm")
	}
}

func TestTaskSearchSnippet95_267(t *testing.T) {
	long := strings.Repeat("가", 80) + " 케이블 교체 " + strings.Repeat("나", 80)
	s := TaskSearchSnippet(long, []string{"케이블"}, 10)
	if !strings.Contains(s, "케이블") || !strings.HasPrefix(s, "…") || !strings.HasSuffix(s, "…") || len([]rune(s)) > 40 {
		t.Fatalf("%q", s)
	}
	if TaskSearchSnippet("내용", []string{"없음"}, 10) != "" {
		t.Fatal("불일치는 빈 값")
	}
}

func seedSearch267(t *testing.T) *WBRepo {
	t.Helper()
	db, err := InitDB(filepath.Join(t.TempDir(), "s267.db"))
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
	ex(`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,short_name,is_active,sort_order) VALUES('O03','O03','SI사업팀','SI',1,3)`)
	ex(`INSERT INTO users(user_id,username,password_hash,full_name,role,is_active,org_id) VALUES
		('U-LIB','lib1','x','도서관담당','tech',1,'O01'),('U-SI','si1','x','SI담당','tech',1,'O03')`)
	ex(`INSERT INTO customers(customer_id,org_name,official_name,is_active,org_id) VALUES
		('C-LIB','공주도서관','공주도서관',1,'O01'),('C-SI','한들물빛초등학교','한들물빛초등학교',1,'O03'),('C-SI2','동덕초등학교','동덕초등학교',1,'O03')`)
	ex(`INSERT INTO work_projects(project_id,name,status,org_id,is_test) VALUES
		('P-LIB','도서관통합사업','active','O01',0),('P-SI','스쿨넷사업','active','O03',0),('P-TEST','시험사업','active','O03',1)`)
	ex(`INSERT INTO as_receipts(as_id,as_number,receipt_datetime,customer_id,symptom,status,assigned_to,org_id,created_at,updated_at)
		VALUES('AS-1','AS-26-7777','2026-08-01 09:00:00','C-SI','증상','received','SI담당','O03','2026-08-01','2026-08-01')`)
	// 업무: ID, 유형, 제목, 내용, 상태, 사업, 조직, 담당, 날짜, 고객, source
	type tk struct{ id, wt, title, desc, st, proj, org, who, date, cust, src, srcID string }
	rows := []tk{
		{"WT-1", "admin", "도서관행정업무", "RFID 안테나 교체 메모", "waiting", "P-LIB", "O01", "도서관담당", "2026-07-01", "C-LIB", "", ""},
		{"WT-2", "project_work", "SI작업수행", "AP 설치", "in_progress", "P-SI", "O03", "SI담당", "2026-08-02", "", "", ""},
		{"WT-3", "as", "AS처리 건", "", "waiting", "", "O03", "SI담당", "2026-08-01", "C-SI", "as", "AS-1"},
		{"WT-4", "maintenance", "SI정기점검", "", "complete", "P-SI", "O03", "SI담당", "2026-06-10", "C-SI", "", ""},
		{"WT-5", "sales", "SI영업활동", "", "waiting", "", "O03", "SI담당", "2026-05-01", "", "", ""},
		{"WT-6", "admin", "시험사업업무", "", "waiting", "P-TEST", "O03", "SI담당", "2026-08-03", "", "", ""},
		{"WT-7", "admin", "취소된업무", "", "cancelled", "P-SI", "O03", "SI담당", "2026-08-03", "", "", ""},
		{"WT-8", "admin", "공동작업업무", "", "waiting", "P-SI", "O03", "SI담당", "2026-08-04", "", "", ""},
	}
	for _, r := range rows {
		ex(`INSERT INTO work_tasks(task_id,work_type,title,description,status,project_id,org_id,assignee,work_date,due_date,customer_id,source_type,source_id)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, r.id, r.wt, r.title, r.desc, r.st, nullEmpty267(r.proj), r.org, r.who, r.date, r.date, nullEmpty267(r.cust), nullEmpty267(r.src), nullEmpty267(r.srcID))
	}
	ex(`INSERT OR REPLACE INTO work_task_members(task_id,assignee,member_role,user_id) VALUES('WT-8','공동참여자','support','')`)
	ex(`INSERT INTO work_task_sites(task_id,customer_id) VALUES('WT-2','C-SI'),('WT-2','C-SI2')`)
	return NewWBRepo(db)
}

func nullEmpty267(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func ids267(ts []model.WorkTask) string {
	return strings.Join(SortTaskIDs(ts), ",")
}

func TestSearchTasks95_267_Fields(t *testing.T) {
	r := seedSearch267(t)
	run := func(org, q string) string {
		t.Helper()
		ts, _, err := r.SearchTasks(TaskSearchFilter{OrgID: org, Terms: ParseSearchTerms(q)})
		if err != nil {
			t.Fatal(err)
		}
		return ids267(ts)
	}
	cases := []struct{ org, q, want string }{
		{"O03", "", "WT-2,WT-3,WT-4,WT-5,WT-8"}, // 취소·테스트 사업 제외
		{"O03", "SI작업", "WT-2"},                 // 제목
		{"O03", "wt-4", "WT-4"},                 // 업무 번호
		{"O03", "AP 설치", "WT-2"},                // 내용 + AND
		{"O03", "한들", "WT-2,WT-3,WT-4"},         // 기관(AS·점검) + 사이트(WT-2)
		{"O03", "동덕", "WT-2"},                   // 사이트 전용
		{"O03", "스쿨넷", "WT-2,WT-4,WT-8"},        // 사업명
		{"O03", "공동참여자", "WT-8"},                // 공동 작업 구성원
		{"O03", "AS-26-7777", "WT-3"},           // AS 접수번호
		{"O03", "ㅎㄷㅁㅂ", "WT-2,WT-3,WT-4"},       // 초성(기관·사이트)
		{"O03", "시험사업", ""},                     // 테스트 사업 제외
		{"O03", "취소된", ""},                      // 취소 제외
		{"O03", "%", ""},                        // 특수문자는 글자 그대로
		{"O03", "_", ""},
		{"O03", "'", ""},
		{"O01", "", "WT-1"},
		{"O01", "RFID", "WT-1"},
	}
	for _, c := range cases {
		if got := run(c.org, c.q); got != c.want {
			t.Fatalf("org=%s q=%q → %q, want %q", c.org, c.q, got, c.want)
		}
	}
}

func TestSearchTasks95_267_OrgIsolation(t *testing.T) {
	r := seedSearch267(t)
	for _, q := range []string{"SI", "한들", "스쿨넷", "SI담당", "AP", "wt-2", "wt-3"} {
		ts, _, _ := r.SearchTasks(TaskSearchFilter{OrgID: "O01", Terms: ParseSearchTerms(q)})
		if len(ts) != 0 {
			t.Fatalf("O01 이 O03 업무를 찾았다: %q → %s", q, ids267(ts))
		}
	}
	for _, q := range []string{"도서관", "RFID", "wt-1", "공주도서관"} {
		ts, _, _ := r.SearchTasks(TaskSearchFilter{OrgID: "O03", Terms: ParseSearchTerms(q)})
		if len(ts) != 0 {
			t.Fatalf("O03 이 O01 업무를 찾았다: %q → %s", q, ids267(ts))
		}
	}
	// 전사(OrgAll)는 조건 없음
	all, _, _ := r.SearchTasks(TaskSearchFilter{OrgID: OrgAll})
	if len(all) != 6 {
		t.Fatalf("전사 6건 기대: %d", len(all))
	}
}

func TestSearchTasks95_267_FiltersAndCap(t *testing.T) {
	r := seedSearch267(t)
	get := func(f TaskSearchFilter) string {
		t.Helper()
		f.OrgID = "O03"
		ts, _, err := r.SearchTasks(f)
		if err != nil {
			t.Fatal(err)
		}
		return ids267(ts)
	}
	if got := get(TaskSearchFilter{WorkType: "as"}); got != "WT-3" {
		t.Fatal(got)
	}
	if got := get(TaskSearchFilter{WorkType: "admin"}); got != "WT-8" {
		t.Fatal(got)
	}
	if got := get(TaskSearchFilter{ProjectID: "P-SI"}); got != "WT-2,WT-4,WT-8" {
		t.Fatal(got)
	}
	if got := get(TaskSearchFilter{From: "2026-08-01", To: "2026-08-02"}); got != "WT-2,WT-3" {
		t.Fatal(got)
	}
	// 최근 일자순
	ts, _, _ := r.SearchTasks(TaskSearchFilter{OrgID: "O03"})
	if ts[0].TaskID != "WT-8" || ts[len(ts)-1].TaskID != "WT-5" {
		t.Fatalf("정렬: %v", ids267(ts))
	}
	// 상한
	ts, _, _ = r.SearchTasks(TaskSearchFilter{OrgID: "O03", Limit: 2})
	if len(ts) != 2 {
		t.Fatalf("limit: %d", len(ts))
	}
	_ = fmt.Sprint()
}
