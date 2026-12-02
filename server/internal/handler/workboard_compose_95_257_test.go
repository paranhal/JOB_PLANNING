package handler

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"customer-support/internal/appclock"
	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-257: 새 업무 등록 공통 3블록(연결 대상 · 업무 구성 · 공동 작업) — 렌더·저장·검증·트랜잭션.

type env257 struct {
	e         *echo.Echo
	db        *sql.DB
	oa, me    *model.User // 도서관 조직관리자 · 같은 조직 일반 조직원
	cross     *model.User // 타 조직 조직원
	day       string
	projectID string
	seq       *int
}

func setup257(t *testing.T) env257 {
	t.Helper()
	e, db, me, cross, _ := seedPersonalBoard(t, "sqlite", filepath.Join(t.TempDir(), "c257.db"))
	oa, err := repository.NewUserRepo(db).GetByUsername("oa01")
	if err != nil || oa == nil {
		t.Fatal("oa01")
	}
	h := New(db)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.GET("/workboard/source-project", h.Workboard.SourceProject)
	g.GET("/workboard/sites/browse", h.Workboard.BrowseSites)
	g.POST("/workboard/tasks/:id/action/sites", h.Workboard.ImportProjectWorkSites)
	g.POST("/workboard/tasks/:id/update", h.Workboard.UpdateTask)
	ex := func(q string, a ...interface{}) {
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatal(q, err)
		}
	}
	for _, q := range []string{
		`INSERT INTO customers(customer_id,org_name,official_name,is_active,org_id) VALUES ('C1','가도서관','가도서관',1,'O01'),('C2','나도서관','나도서관',1,'O01'),('C9','타사업사이트','타사업사이트',1,'O01')`,
		`INSERT INTO work_projects(project_id,name,status,org_id) VALUES ('WP1','충남 구축 사업','active','O01'),('WP2','다른 사업','active','O01')`,
		`INSERT INTO project_sites(id,project_id,customer_id,site_name,org_id,is_active,status,sort_order) VALUES ('PS1','WP1','C1','가도서관','O01',1,'in_progress',1),('PS2','WP1','C2','나도서관','O01',1,'in_progress',2),('PS9','WP2','C9','타사업사이트','O01',1,'in_progress',1)`,
	} {
		ex(q)
	}
	return env257{e: e, db: db, oa: oa, me: me, cross: cross, day: appclock.Now().AddDate(0, 0, 9).Format("2006-01-02"), projectID: "WP1", seq: new(int)}
}

func (v env257) post(t *testing.T, u *model.User, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://localhost/workboard/tasks", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(jwtCookieVerified(t, u))
	v.e.ServeHTTP(rec, req)
	return rec
}

func (v env257) get(t *testing.T, u *model.User, path string, htmx bool) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil)
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	req.AddCookie(jwtCookieVerified(t, u))
	v.e.ServeHTTP(rec, req)
	return rec
}

func (v env257) n(q string, a ...interface{}) int {
	var n int
	_ = v.db.QueryRow(q, a...).Scan(&n)
	return n
}

func (v env257) s(q string, a ...interface{}) string {
	var s string
	_ = v.db.QueryRow(q, a...).Scan(&s)
	return s
}

// base 행정 업무 기본 폼(공통 필드는 호출하는 쪽에서 더한다).
func (v env257) slot() (string, string) {
	*v.seq++
	h := 6 + (*v.seq-1)/2
	m := ((*v.seq - 1) % 2) * 30
	end := m + 25
	return fmt.Sprintf("%02d:%02d", h, m), fmt.Sprintf("%02d:%02d", h, end)
}

func (v env257) base(title string) url.Values {
	st, en := v.slot()
	return url.Values{
		"work_type": {"admin"}, "title": {title}, "work_date": {v.day}, "due_date": {v.day},
		"start_time": {st}, "end_time": {en}, "assignee": {v.oa.FullName},
		"redirect": {"/workboard/board?view=day&date=" + v.day + "&auto=0"},
	}
}

func (v env257) taskID(title string) string {
	return v.s(`SELECT task_id FROM work_tasks WHERE title=? AND parent_task_id IS NULL ORDER BY created_at DESC LIMIT 1`, title)
}

func ok303(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()
	if rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("%s: %d %s %s", what, rec.Code, rec.Header().Get("Location"), clipBody(rec.Body.String()))
	}
}

// ── 화면 ──

func TestCommonBlocksOnAllFiveForms257(t *testing.T) {
	v := setup257(t)
	for _, kind := range []string{"as", "maintenance", "project_work", "admin", "sales"} {
		rec := v.get(t, v.oa, "/workboard/new-work/form?kind="+kind+"&date="+v.day, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 폼 %d", kind, rec.Code)
		}
		b := rec.Body.String()
		if strings.Count(b, "data-wb-common") != 1 {
			t.Fatalf("%s: 공통 조각이 정확히 한 번이어야 한다(%d)", kind, strings.Count(b, "data-wb-common"))
		}
		for _, hook := range []string{"data-common-link", "data-common-compose", "data-common-collab", `name="link_target"`, `name="compose_kind"`, `name="period_mode"`, "data-collab", `data-compose-radio="subs"`, `data-link-radio="later"`} {
			if !strings.Contains(b, hook) {
				t.Fatalf("%s 폼에 %s 가 없다", kind, hook)
			}
		}
		wantSites := kind == "project_work" || kind == "admin"
		if got := strings.Contains(b, `data-compose-radio="sites"`); got != wantSites {
			t.Fatalf("%s: 「여러 개의 사이트」 표시 %v want %v", kind, got, wantSites)
		}
		if strings.Contains(b, "data-link-target") { // 옛 행정 폼의 중복 연결 대상 블록
			t.Fatalf("%s: 옛 연결 대상 블록이 남았다", kind)
		}
	}
}

// ── 연결 대상 ──

func TestLinkTargetProjectCategoryLaterXOR257(t *testing.T) {
	v := setup257(t)
	f := v.base("사업 연결 업무")
	f.Set("link_target", "project")
	f.Set("project_id", "WP1")
	f.Set("compose_kind", "single")
	ok303(t, v.post(t, v.oa, f), "사업 연결")
	id := v.taskID("사업 연결 업무")
	if v.s(`SELECT COALESCE(project_id,'') FROM work_tasks WHERE task_id=?`, id) != "WP1" || v.s(`SELECT COALESCE(category_code,'') FROM work_tasks WHERE task_id=?`, id) != "" {
		t.Fatal("사업 연결 저장")
	}

	g := v.base("구분 연결 업무")
	g.Set("link_target", "category")
	g.Set("activity_kind", "mgmt")
	ok303(t, v.post(t, v.oa, g), "구분 연결")
	id = v.taskID("구분 연결 업무")
	if v.s(`SELECT COALESCE(category_code,'') FROM work_tasks WHERE task_id=?`, id) != "mgmt" || v.s(`SELECT COALESCE(project_id,'') FROM work_tasks WHERE task_id=?`, id) != "" {
		t.Fatal("구분 연결 저장")
	}

	l := v.base("나중에 지정 업무")
	l.Set("link_target", "later")
	ok303(t, v.post(t, v.oa, l), "나중에 지정")
	id = v.taskID("나중에 지정 업무")
	if v.s(`SELECT COALESCE(project_id,'')||COALESCE(category_code,'') FROM work_tasks WHERE task_id=?`, id) != "" {
		t.Fatal("나중에 지정은 사업·구분이 모두 비어야 한다")
	}

	// 사업과 구분을 함께 보내면 거부, 업무는 만들어지지 않는다
	x := v.base("둘 다 지정")
	x.Set("link_target", "project")
	x.Set("project_id", "WP1")
	x.Set("activity_kind", "mgmt")
	if rec := v.post(t, v.oa, x); rec.Code != http.StatusBadRequest {
		t.Fatalf("XOR 위반 %d", rec.Code)
	}
	if v.taskID("둘 다 지정") != "" {
		t.Fatal("거부했는데 업무가 저장됐다")
	}
}

func TestLinkTargetAllTypesAcceptCategory257(t *testing.T) {
	v := setup257(t)
	// 영업 활동: 업무 구분(영업=tech)
	s := v.base("영업 구분 업무")
	s.Set("work_type", "sales")
	s.Set("link_target", "category")
	s.Set("activity_kind", "tech")
	ok303(t, v.post(t, v.oa, s), "영업 구분")
	if v.s(`SELECT COALESCE(category_code,'') FROM work_tasks WHERE task_id=?`, v.taskID("영업 구분 업무")) != "tech" {
		t.Fatal("영업 업무에 구분이 저장되지 않았다")
	}
	// 작업 수행: 사업 없이 구분
	p := url.Values{
		"work_type": {"project_work"}, "title": {"구분만 작업"}, "work_subtype": {"build"}, "work_date": {v.day}, "due_date": {v.day},
		"assignee": {v.oa.FullName}, "link_target": {"category"}, "activity_kind": {"asset"}, "compose_kind": {"single"},
		"redirect": {"/workboard/board"},
	}
	ok303(t, v.post(t, v.oa, p), "작업 수행 구분")
	if v.s(`SELECT COALESCE(category_code,'') FROM work_tasks WHERE task_id=?`, v.taskID("구분만 작업")) != "asset" {
		t.Fatal("작업 수행 업무에 구분이 저장되지 않았다")
	}
	// 존재하지 않는 구분은 거부
	bad := v.base("없는 구분")
	bad.Set("link_target", "category")
	bad.Set("activity_kind", "nope")
	if rec := v.post(t, v.oa, bad); rec.Code != http.StatusBadRequest || v.taskID("없는 구분") != "" {
		t.Fatalf("없는 구분 %d", rec.Code)
	}
}

func seedAS257(t *testing.T, v env257, id, project string) {
	t.Helper()
	nows := appclock.Now().Format("2006-01-02 15:04:05")
	if _, err := v.db.Exec(`INSERT OR IGNORE INTO customers (customer_id, org_name, official_name, is_active, org_id) VALUES ('CAS','AS고객','AS고객',1,?)`, model.OrgIDLibrary); err != nil {
		t.Fatal(err)
	}
	var proj interface{}
	if project != "" {
		proj = project
	}
	if _, err := v.db.Exec(`INSERT INTO as_receipts (as_id, as_number, customer_id, receipt_datetime, symptom, status, assigned_to, org_id, project_id, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`, id, "R-"+id, "CAS", nows, "증상", "received", "", model.OrgIDLibrary, proj, nows, nows); err != nil {
		t.Fatal(err)
	}
}

func asForm257(v env257, id string) url.Values {
	st, en := v.slot()
	return url.Values{
		"work_type": {"as"}, "source_id": {id}, "work_date": {v.day}, "start_time": {st}, "end_time": {en},
		"assignee": {v.oa.FullName}, "redirect": {"/workboard/board?view=day&date=" + v.day + "&auto=0"},
	}
}

func TestASLinkLockedAndFreeChoice257(t *testing.T) {
	v := setup257(t)
	// 원본에 사업이 있으면 잠금: 요청이 다른 사업·구분을 보내도 원본 값을 쓴다(위조 무시)
	seedAS257(t, v, "AS-L", "WP1")
	rec := v.get(t, v.oa, "/workboard/source-project?kind=as&id=AS-L", false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"project_id":"WP1"`) {
		t.Fatalf("원본 사업 조회 %d %s", rec.Code, rec.Body.String())
	}
	f := asForm257(v, "AS-L")
	f.Set("link_target", "project")
	f.Set("project_id", "WP2") // 위조
	r0 := v.post(t, v.oa, f)
	ok303(t, r0, "잠금 AS")
	if got := v.s(`SELECT COALESCE(project_id,'') FROM work_tasks WHERE source_type='as' AND source_id='AS-L'`); got != "WP1" {
		t.Fatalf("잠금인데 요청값이 쓰였다 %q", got)
	}
	if got := v.s(`SELECT COALESCE(project_id,'') FROM as_receipts WHERE as_id='AS-L'`); got != "WP1" {
		t.Fatalf("원본이 바뀌었다 %q", got)
	}

	// 원본에 사업이 없으면 고른 사업이 업무와 접수에 함께 저장된다
	seedAS257(t, v, "AS-F", "")
	g := asForm257(v, "AS-F")
	g.Set("link_target", "project")
	g.Set("project_id", "WP2")
	ok303(t, v.post(t, v.oa, g), "자유 AS")
	if v.s(`SELECT COALESCE(project_id,'') FROM work_tasks WHERE source_type='as' AND source_id='AS-F'`) != "WP2" ||
		v.s(`SELECT COALESCE(project_id,'') FROM as_receipts WHERE as_id='AS-F'`) != "WP2" {
		t.Fatal("원본에 사업이 없을 때 고른 사업이 업무·접수에 함께 저장되지 않았다")
	}

	// 구분 선택(사업 없음)
	seedAS257(t, v, "AS-C", "")
	c := asForm257(v, "AS-C")
	c.Set("link_target", "category")
	c.Set("activity_kind", "service")
	ok303(t, v.post(t, v.oa, c), "구분 AS")
	if v.s(`SELECT COALESCE(category_code,'') FROM work_tasks WHERE source_type='as' AND source_id='AS-C'`) != "service" {
		t.Fatal("AS 업무에 구분이 저장되지 않았다")
	}
}

// ── 업무 구성 ──

func TestComposeSubsLoadsAndPeriod257(t *testing.T) {
	v := setup257(t)
	// 하루 · 하부 작업(직접 입력 부하량 합 100)
	f := v.base("하부 하루")
	f.Set("link_target", "later")
	f.Set("compose_kind", "subs")
	f.Set("period_mode", "day")
	f["sub_name"] = []string{"배선", "설치"}
	f["load_pct"] = []string{"40", "60"}
	f["sub_to"] = []string{"", ""}
	ok303(t, v.post(t, v.oa, f), "하부 하루")
	pid := v.taskID("하부 하루")
	if v.n(`SELECT COUNT(*) FROM work_tasks WHERE parent_task_id=?`, pid) != 2 {
		t.Fatal("하부 작업 2개가 저장되지 않았다")
	}
	if v.s(`SELECT load_pct FROM work_tasks WHERE parent_task_id=? AND title='배선'`, pid) != "40" {
		t.Fatal("부하량 저장")
	}

	// 여러 날 · 자동 균등(33/33/34)
	g := v.base("하부 여러 날")
	g.Set("link_target", "later")
	g.Set("compose_kind", "subs")
	g.Set("period_mode", "multi")
	g.Set("due_date", appclock.Now().AddDate(0, 0, 11).Format("2006-01-02"))
	g.Set("auto_load", "1")
	g["sub_name"] = []string{"가", "나", "다"}
	g["load_pct"] = []string{"", "", ""}
	g["sub_to"] = []string{"", "", ""}
	ok303(t, v.post(t, v.oa, g), "하부 여러 날")
	pid = v.taskID("하부 여러 날")
	rows, err := v.db.Query(`SELECT load_pct FROM work_tasks WHERE parent_task_id=? ORDER BY task_id`, pid)
	if err != nil {
		t.Fatal(err)
	}
	sum := 0.0
	for rows.Next() {
		var f float64
		_ = rows.Scan(&f)
		sum += f
	}
	rows.Close()
	if sum != 100 {
		t.Fatalf("자동 균등 합계 %v", sum)
	}
	if v.s(`SELECT COALESCE(due_date,'') FROM work_tasks WHERE task_id=?`, pid) == v.day {
		t.Fatal("여러 날인데 종료일이 시작일로 맞춰졌다")
	}
	if v.s(`SELECT load_pct FROM work_tasks WHERE parent_task_id=? ORDER BY task_id DESC LIMIT 1`, pid) != "34" {
		t.Fatal("마지막 하부 작업이 34 가 아니다")
	}
}

func TestComposeValidationRejectsAndSavesNothing257(t *testing.T) {
	v := setup257(t)
	count := func() int { return v.n(`SELECT COUNT(*) FROM work_tasks WHERE title LIKE '거부%'`) }
	mk := func(title string, mut func(url.Values)) url.Values {
		f := v.base(title)
		f.Set("link_target", "later")
		f.Set("compose_kind", "subs")
		f["sub_name"] = []string{"가", "나"}
		f["load_pct"] = []string{"50", "50"}
		f["sub_to"] = []string{"", ""}
		mut(f)
		return f
	}
	cases := map[string]func(url.Values){
		"거부 합계99":    func(f url.Values) { f["load_pct"] = []string{"50", "49"} },
		"거부 합계101":   func(f url.Values) { f["load_pct"] = []string{"60", "41"} },
		"거부 이름 비었음":  func(f url.Values) { f["sub_name"] = []string{"가", " "} },
		"거부 부하량 비었음": func(f url.Values) { f["load_pct"] = []string{"100", ""} },
		"거부 종료일 이전": func(f url.Values) {
			f.Set("period_mode", "multi")
			f.Set("due_date", appclock.Now().AddDate(0, 0, 1).Format("2006-01-02"))
		},
		"거부 종료일 없음": func(f url.Values) { f.Set("period_mode", "multi"); f.Set("due_date", "") },
		"거부 배정자 없음": func(f url.Values) { f["sub_to"] = []string{"U-NOPE", ""} },
		"거부 구성 모름":  func(f url.Values) { f.Set("compose_kind", "weird") },
	}
	for title, mut := range cases {
		if rec := v.post(t, v.oa, mk(title, mut)); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", title, rec.Code, clipBody(rec.Body.String()))
		}
	}
	if count() != 0 {
		t.Fatalf("거부된 요청으로 업무가 %d건 저장됐다", count())
	}
}

func TestComposeSitesNeedProjectAndOwnSites257(t *testing.T) {
	v := setup257(t)
	pw := func(title string, mut func(url.Values)) *httptest.ResponseRecorder {
		f := url.Values{
			"work_type": {"project_work"}, "title": {title}, "work_subtype": {"build"}, "work_date": {v.day}, "due_date": {v.day},
			"assignee": {v.oa.FullName}, "compose_kind": {"sites"}, "redirect": {"/workboard/board"},
		}
		mut(f)
		return v.post(t, v.oa, f)
	}
	// 사업 없이 사이트 구성 → 거부
	if rec := pw("거부 사업 없는 사이트", func(f url.Values) {
		f.Set("link_target", "category")
		f.Set("activity_kind", "asset")
		f["site_id"] = []string{"C1"}
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("사업 없는 사이트 구성 %d", rec.Code)
	}
	// 다른 사업의 사이트 → 거부
	if rec := pw("거부 타 사업 사이트", func(f url.Values) {
		f.Set("link_target", "project")
		f.Set("project_id", "WP1")
		f["site_id"] = []string{"C9"}
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("타 사업 사이트 %d", rec.Code)
	}
	// 사이트를 고르지 않음 → 거부
	if rec := pw("거부 사이트 없음", func(f url.Values) { f.Set("link_target", "project"); f.Set("project_id", "WP1") }); rec.Code != http.StatusBadRequest {
		t.Fatalf("사이트 없음 %d", rec.Code)
	}
	// 정상: 사업 소속 사이트 두 곳
	rec := pw("사이트 구성 작업", func(f url.Values) {
		f.Set("link_target", "project")
		f.Set("project_id", "WP1")
		f["site_id"] = []string{"C1", "C2"}
	})
	ok303(t, rec, "사이트 구성")
	id := v.taskID("사이트 구성 작업")
	if v.n(`SELECT COUNT(*) FROM work_task_sites WHERE task_id=?`, id) != 2 {
		t.Fatal("사이트 두 곳이 업무에 연결되지 않았다")
	}
	if v.n(`SELECT COUNT(*) FROM work_task_sites WHERE task_id=? AND project_site_id IS NOT NULL`, id) != 2 {
		t.Fatal("사업 사이트 연결(project_site_id)이 없다")
	}
	// 접수·점검·영업은 사이트 구성이 없다
	seedAS257(t, v, "AS-S", "")
	f := asForm257(v, "AS-S")
	f.Set("compose_kind", "sites")
	f["site_id"] = []string{"C1"}
	if rec := v.post(t, v.oa, f); rec.Code != http.StatusBadRequest {
		t.Fatalf("AS 사이트 구성 %d", rec.Code)
	}
	s := v.base("거부 영업 사이트")
	s.Set("work_type", "sales")
	s.Set("compose_kind", "sites")
	if rec := v.post(t, v.oa, s); rec.Code != http.StatusBadRequest {
		t.Fatalf("영업 사이트 구성 %d", rec.Code)
	}
}

// ── 공동 작업 · 배정 ──

func TestCollabSavedOnEveryTypeAndValidated257(t *testing.T) {
	v := setup257(t)
	// 같은 조직 전체
	f := v.base("공동 조직 업무")
	f.Set("link_target", "later")
	f.Set("compose_kind", "single")
	f.Set("collab", "1")
	f.Set("collab_scope", "org")
	ok303(t, v.post(t, v.oa, f), "공동 org")
	if v.s(`SELECT COALESCE(collab_scope,'') FROM work_tasks WHERE task_id=?`, v.taskID("공동 조직 업무")) != "org" {
		t.Fatal("공동 작업 범위(org)")
	}
	// 지정(타 조직 포함)
	g := v.base("공동 지정 업무")
	g.Set("link_target", "later")
	g.Set("compose_kind", "single")
	g.Set("collab", "1")
	g.Set("collab_scope", "members")
	g["collab_member"] = []string{v.me.UserID, v.cross.UserID}
	ok303(t, v.post(t, v.oa, g), "공동 members")
	id := v.taskID("공동 지정 업무")
	if v.s(`SELECT COALESCE(collab_scope,'') FROM work_tasks WHERE task_id=?`, id) != "members" || v.n(`SELECT COUNT(*) FROM work_collab_members WHERE task_id=?`, id) != 2 {
		t.Fatal("지정 공동 작업(타 조직 포함) 저장")
	}
	// AS 에서도 같은 필드로 저장된다
	seedAS257(t, v, "AS-K", "")
	a := asForm257(v, "AS-K")
	a.Set("compose_kind", "single")
	a.Set("collab", "1")
	a.Set("collab_scope", "org")
	ok303(t, v.post(t, v.oa, a), "AS 공동")
	if v.s(`SELECT COALESCE(collab_scope,'') FROM work_tasks WHERE source_type='as' AND source_id='AS-K'`) != "org" {
		t.Fatal("AS 업무 공동 작업")
	}
	// 체크하지 않으면 등록자만 수행
	n := v.base("공동 없음 업무")
	n.Set("link_target", "later")
	n.Set("compose_kind", "single")
	ok303(t, v.post(t, v.oa, n), "공동 없음")
	if v.s(`SELECT COALESCE(collab_scope,'') FROM work_tasks WHERE task_id=?`, v.taskID("공동 없음 업무")) != "" {
		t.Fatal("체크하지 않았는데 공동 작업이 켜졌다")
	}
	// 지정 범위인데 사용자 없음 / 없는 사용자 → 거부
	for title, members := range map[string][]string{"거부 지정 비었음": nil, "거부 없는 사용자": {"U-NOPE"}} {
		b := v.base(title)
		b.Set("link_target", "later")
		b.Set("compose_kind", "single")
		b.Set("collab", "1")
		b.Set("collab_scope", "members")
		b["collab_member"] = members
		if rec := v.post(t, v.oa, b); rec.Code != http.StatusBadRequest || v.taskID(title) != "" {
			t.Fatalf("%s: %d", title, rec.Code)
		}
	}
}

func TestSubAndSiteAssignmentsCreatePending257(t *testing.T) {
	v := setup257(t)
	f := v.base("배정 하부 업무")
	f.Set("link_target", "later")
	f.Set("compose_kind", "subs")
	f["sub_name"] = []string{"내 몫", "남에게"}
	f["load_pct"] = []string{"50", "50"}
	f["sub_to"] = []string{"", v.cross.UserID} // 타 조직 포함
	ok303(t, v.post(t, v.oa, f), "하부 배정")
	pid := v.taskID("배정 하부 업무")
	if v.n(`SELECT COUNT(*) FROM work_assignments WHERE task_id=? AND target_type='subtask' AND status='pending' AND to_user_id=?`, pid, v.cross.UserID) != 1 {
		t.Fatal("하부 작업 배정이 대기(pending)로 만들어지지 않았다")
	}
	if v.n(`SELECT COUNT(*) FROM work_assignments WHERE task_id=?`, pid) != 1 {
		t.Fatal("「내가 수행」 줄에 배정이 만들어졌다")
	}
	// 사이트 배정
	g := url.Values{
		"work_type": {"project_work"}, "title": {"배정 사이트 작업"}, "work_subtype": {"build"}, "work_date": {v.day}, "due_date": {v.day},
		"assignee": {v.oa.FullName}, "link_target": {"project"}, "project_id": {"WP1"}, "compose_kind": {"sites"}, "redirect": {"/workboard/board"},
		"site_id": {"C1", "C2"}, "assign_type": {"site"}, "assign_target": {"C2"}, "assign_to": {v.me.UserID},
	}
	ok303(t, v.post(t, v.oa, g), "사이트 배정")
	id := v.taskID("배정 사이트 작업")
	if v.n(`SELECT COUNT(*) FROM work_assignments WHERE task_id=? AND target_type='site' AND target_id='C2' AND status='pending'`, id) != 1 {
		t.Fatal("사이트 배정이 만들어지지 않았다")
	}
	// 자기 자신 · 선택하지 않은 사이트에는 배정할 수 없다
	for title, to := range map[string][2]string{"거부 자기 배정": {"C1", v.oa.UserID}, "거부 미선택 사이트": {"C9", v.me.UserID}} {
		b := url.Values{
			"work_type": {"project_work"}, "title": {title}, "work_subtype": {"build"}, "work_date": {v.day}, "due_date": {v.day},
			"assignee": {v.oa.FullName}, "link_target": {"project"}, "project_id": {"WP1"}, "compose_kind": {"sites"}, "redirect": {"/workboard/board"},
			"site_id": {"C1"}, "assign_type": {"site"}, "assign_target": {to[0]}, "assign_to": {to[1]},
		}
		if rec := v.post(t, v.oa, b); rec.Code != http.StatusBadRequest || v.taskID(title) != "" {
			t.Fatalf("%s: %d", title, rec.Code)
		}
	}
}

// ── 트랜잭션 ──

func TestCompositeRollsBackEverythingOnFailure257(t *testing.T) {
	v := setup257(t)
	// 배정 저장 단계에서 실패하게 만든다(업무·하부 작업·공동 작업은 이미 쓴 뒤다).
	if _, err := v.db.Exec(`CREATE TRIGGER trg257_fail BEFORE INSERT ON work_assignments BEGIN SELECT RAISE(ABORT, 'boom257'); END`); err != nil {
		t.Fatal(err)
	}
	f := v.base("롤백 업무")
	f.Set("link_target", "later")
	f.Set("compose_kind", "subs")
	f.Set("collab", "1")
	f.Set("collab_scope", "members")
	f["collab_member"] = []string{v.me.UserID}
	f["sub_name"] = []string{"가", "나"}
	f["load_pct"] = []string{"50", "50"}
	f["sub_to"] = []string{"", v.me.UserID}
	if rec := v.post(t, v.oa, f); rec.Code == http.StatusSeeOther && !strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("실패해야 하는데 성공했다 %s", rec.Header().Get("Location"))
	}
	for name, q := range map[string]string{
		"업무":     `SELECT COUNT(*) FROM work_tasks WHERE title IN ('롤백 업무','가','나')`,
		"공동 작업자": `SELECT COUNT(*) FROM work_collab_members`,
		"배정":     `SELECT COUNT(*) FROM work_assignments`,
		"작업 사이트": `SELECT COUNT(*) FROM work_task_sites`,
	} {
		if n := v.n(q); n != 0 {
			t.Fatalf("부분 저장이 남았다: %s %d건", name, n)
		}
	}
	// 같은 요청이 트리거를 지우면 정상 저장된다(되돌림이 이후 등록을 막지 않는다)
	if _, err := v.db.Exec(`DROP TRIGGER trg257_fail`); err != nil {
		t.Fatal(err)
	}
	ok303(t, v.post(t, v.oa, f), "재시도")
	if v.n(`SELECT COUNT(*) FROM work_tasks WHERE title IN ('롤백 업무','가','나')`) != 3 {
		t.Fatal("재시도 저장")
	}
}

// ── 회귀: 공통 필드를 보내지 않는 옛 요청은 종전대로 ──

func TestLegacyRequestsWithoutCommonFieldsStillWork257(t *testing.T) {
	v := setup257(t)
	f := v.base("옛 요청 업무")
	ok303(t, v.post(t, v.oa, f), "옛 행정 요청")
	if v.taskID("옛 요청 업무") == "" {
		t.Fatal("옛 요청이 저장되지 않았다")
	}
	seedAS257(t, v, "AS-OLD", "")
	ok303(t, v.post(t, v.oa, asForm257(v, "AS-OLD")), "옛 AS 요청")
	if v.n(`SELECT COUNT(*) FROM work_tasks WHERE source_type='as' AND source_id='AS-OLD'`) != 1 {
		t.Fatal("옛 AS 요청")
	}
}

// 브라우저: 5개 유형 폼 표시·동작·390px·잠금 안내.
func TestComposeBrowser257(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	v := setup257(t)
	if _, err := v.db.Exec(`INSERT INTO work_projects(project_id,name,status,org_id) VALUES ('WPL','잠금시험 사업','active','O01')`); err != nil {
		t.Fatal(err)
	}
	seedAS257(t, v, "AS-LOCK", "WPL")
	if _, err := v.db.Exec(`UPDATE as_receipts SET assigned_to=? WHERE as_id='AS-LOCK'`, v.oa.FullName); err != nil { // 등록 화면 AS 목록은 담당이 있는 접수만 보인다
		t.Fatal(err)
	}
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	v.e.Static("/static", staticDir)
	srv := httptest.NewServer(v.e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-257"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_257_compose_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"AUTH_COOKIE="+jwtCookieVerified(t, v.oa).Value, "SCREENSHOT_DIR="+shot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
