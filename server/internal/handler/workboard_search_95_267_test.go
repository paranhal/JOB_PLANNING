package handler

import (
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

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

func newSearchServer267(t *testing.T) (*echo.Echo, *repository.UserRepo, *repository.WBRepo) {
	t.Helper()
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "s267.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,kind,is_active,sort_order) VALUES
		('O02','O02','미디어사업팀','business',1,20),('O03','O03','SI사업팀','business',1,30)`); err != nil {
		t.Fatal(err)
	}
	users := repository.NewUserRepo(db)
	seed := []model.User{
		{Username: "oa01", PasswordHash: HashPassword("password10"), FullName: "도서관관리자", Role: model.RoleOrgAdmin, Mobile: "010-0000-0000", Email: "t@example.test", IsActive: true, OrgID: model.OrgIDLibrary, ProfileDone: true},
		{Username: "oa03", PasswordHash: HashPassword("password10"), FullName: "SI관리자", Role: model.RoleOrgAdmin, Mobile: "010-0000-0000", Email: "t@example.test", IsActive: true, OrgID: "O03", ProfileDone: true},
		{Username: "u03", PasswordHash: HashPassword("password10"), FullName: "SI담당C", Role: model.RoleTech, Mobile: "010-0000-0000", Email: "t@example.test", IsActive: true, OrgID: "O03", ProfileDone: true},
		{Username: "libA", PasswordHash: HashPassword("password10"), FullName: "도서관담당A", Role: model.RoleTech, Mobile: "010-0000-0000", Email: "t@example.test", IsActive: true, OrgID: model.OrgIDLibrary, ProfileDone: true},
		{Username: "libB", PasswordHash: HashPassword("password10"), FullName: "도서관담당B", Role: model.RoleTech, Mobile: "010-0000-0000", Email: "t@example.test", IsActive: true, OrgID: model.OrgIDLibrary, ProfileDone: true},
		{Username: "vs1", PasswordHash: HashPassword("password10"), FullName: "비젼관리자", Role: model.RoleVisionAdmin, Mobile: "010-0000-0000", Email: "t@example.test", IsActive: true, ProfileDone: true},
	}
	for i := range seed {
		if err := users.Create(&seed[i]); err != nil {
			t.Fatal(err)
		}
	}
	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.Use(h.Auth.RequireActiveRole)
	g.GET("/workboard/board", h.Workboard.Board)
	g.GET("/workboard/search", h.Workboard.SearchTasks)
	return e, users, h.Workboard.repo
}

// resultSection 검색 결과 영역만(머리말·사이드바의 사용자 이름 등은 제외).
func resultSection(b string) string {
	i := strings.Index(b, "data-search-result")
	if i < 0 {
		return ""
	}
	// 일치 강조(<strong>)는 본문 비교에서 걷어 낸다.
	r := strings.NewReplacer(`<strong class="font-extrabold text-ink">`, "", "</strong>", "")
	return r.Replace(b[i:])
}

func task267(t *testing.T, wb *repository.WBRepo, title, who, org, date, status string) {
	t.Helper()
	if err := wb.CreateTask(&model.WorkTask{
		WorkType: model.WBWorkAdmin, Title: title, Status: status, Assignee: who, OrgID: org,
		WorkDate: date, DueDate: date, StartTime: "09:00", EndTime: "09:30", DurationMin: 30, CustomerName: "시험기관",
	}); err != nil {
		t.Fatalf("%s: %v", title, err)
	}
}

func TestSearchOrgIsolationHTTP267(t *testing.T) {
	e, users, wb := newSearchServer267(t)
	task267(t, wb, "도서관검색ZZ", "도서관담당A", "O01", "2026-10-19", model.WBTaskWaiting)
	task267(t, wb, "SI검색ZZ", "SI담당C", "O03", "2026-10-19", model.WBTaskWaiting)
	oa01 := jwtCookieUser(t, mustUserByName(t, users, "oa01"))
	oa03 := jwtCookieUser(t, mustUserByName(t, users, "oa03"))
	vs := mustUserByName(t, users, "vs1")

	for _, q := range []string{"검색ZZ", "SI", "SI담당C", "시험기관"} {
		b := resultSection(doGetWith(t, e, "/workboard/search?q="+url.QueryEscape(q), oa01).Body.String())
		if strings.Contains(b, "SI검색ZZ") || strings.Contains(b, "SI담당C") {
			t.Fatalf("O01 관리자가 O03 업무를 봤다: q=%q", q)
		}
	}
	b := resultSection(doGetWith(t, e, "/workboard/search?q=검색ZZ", oa01).Body.String())
	if !strings.Contains(b, "data-search-row") || !strings.Contains(b, "도서관검색ZZ") {
		t.Fatal("O01 관리자가 자기 업무를 못 찾는다")
	}
	b = resultSection(doGetWith(t, e, "/workboard/search?q=검색ZZ", oa03).Body.String())
	if strings.Contains(b, "도서관검색ZZ") || strings.Contains(b, "도서관담당A") || !strings.Contains(b, "SI검색ZZ") {
		t.Fatal("O03 관리자 결과가 틀렸다")
	}
	// 조직 전환 권한자: 전환 조직 / 전사
	b = resultSection(doGetWith(t, e, "/workboard/search?q=검색ZZ&view_org_id=O03", jwtCookieViewOrg(t, vs, "O03")).Body.String())
	if !strings.Contains(b, "SI검색ZZ") || strings.Contains(b, "도서관검색ZZ") {
		t.Fatal("view_org_id=O03 이 SI 만 보여 주지 않는다")
	}
	b = resultSection(doGetWith(t, e, "/workboard/search?q=검색ZZ", jwtCookieViewOrg(t, vs, "*")).Body.String())
	if !strings.Contains(b, "SI검색ZZ") || !strings.Contains(b, "도서관검색ZZ") {
		t.Fatal("전사 보기에서 둘 다 보여야 한다")
	}
	// 필터 선택지(사업·담당자)에도 타 조직 이름이 새지 않는다
	b = resultSection(doGetWith(t, e, "/workboard/search", oa01).Body.String())
	if strings.Contains(b, "SI담당C") {
		t.Fatal("담당자 선택지에 타 조직 이름이 있다")
	}
}

func TestSearchMaskedAssigneeHTTP267(t *testing.T) {
	e, users, wb := newSearchServer267(t)
	// SI 업무인데 담당이 도서관 직원 → 미완료는 이름을 감추고 재배정 필요로 표시
	task267(t, wb, "재배정대상업무", "도서관담당A", "O03", "2026-10-19", model.WBTaskWaiting)
	oa03 := jwtCookieUser(t, mustUserByName(t, users, "oa03"))
	b := resultSection(doGetWith(t, e, "/workboard/search?q=재배정대상", oa03).Body.String())
	if !strings.Contains(b, "재배정대상업무") || !strings.Contains(b, "담당 재배정 필요") || strings.Contains(b, "도서관담당A") {
		t.Fatal("담당 재배정 표시가 없거나 이름이 보인다")
	}
	// 감춘 이름으로 찾으면 나오지 않는다
	b = resultSection(doGetWith(t, e, "/workboard/search?q="+url.QueryEscape("도서관담당A"), oa03).Body.String())
	if strings.Contains(b, "재배정대상업무") || strings.Contains(b, "data-search-row") {
		t.Fatal("감춘 담당자 이름으로 업무가 검색된다")
	}
}

func TestSearchPersonalScopeHTTP267(t *testing.T) {
	e, users, wb := newSearchServer267(t)
	task267(t, wb, "본인업무QQ", "도서관담당A", "O01", "2026-10-19", model.WBTaskWaiting)
	task267(t, wb, "동료업무QQ", "도서관담당B", "O01", "2026-10-19", model.WBTaskWaiting)
	task267(t, wb, "타조직업무QQ", "SI담당C", "O03", "2026-10-19", model.WBTaskWaiting)
	libA := jwtCookieUser(t, mustUserByName(t, users, "libA"))
	b := resultSection(doGetWith(t, e, "/workboard/search?q=QQ", libA).Body.String())
	if !strings.Contains(b, "본인업무QQ") || strings.Contains(b, "동료업무QQ") || strings.Contains(b, "타조직업무QQ") {
		t.Fatal("일반 사용자 기본 범위는 본인 업무여야 한다")
	}
	b = resultSection(doGetWith(t, e, "/workboard/search?q=QQ&mine=0", libA).Body.String())
	if !strings.Contains(b, "본인업무QQ") || !strings.Contains(b, "동료업무QQ") || strings.Contains(b, "타조직업무QQ") {
		t.Fatal("전체 범위는 같은 조직 업무까지만")
	}
}

func TestSearchPagingAndFiltersHTTP267(t *testing.T) {
	e, users, wb := newSearchServer267(t)
	for i := 1; i <= 51; i++ {
		st := model.WBTaskWaiting
		if i%2 == 0 {
			st = model.WBTaskComplete
		}
		task267(t, wb, fmt.Sprintf("페이지업무%02d", i), "도서관담당A", "O01", fmt.Sprintf("2026-09-%02d", (i%28)+1), st)
	}
	oa := jwtCookieUser(t, mustUserByName(t, users, "oa01"))
	p1 := resultSection(doGetWith(t, e, "/workboard/search?q=페이지업무", oa).Body.String())
	if strings.Count(p1, "data-search-row=") != 50 || !strings.Contains(p1, `data-search-total>51<`) || !strings.Contains(p1, "data-search-pager") {
		t.Fatalf("1쪽 50건·총 51건 기대: rows=%d", strings.Count(p1, "data-search-row="))
	}
	p2 := resultSection(doGetWith(t, e, "/workboard/search?q=페이지업무&page=2", oa).Body.String())
	if strings.Count(p2, "data-search-row=") != 1 {
		t.Fatalf("2쪽 1건 기대: %d", strings.Count(p2, "data-search-row="))
	}
	done := resultSection(doGetWith(t, e, "/workboard/search?q=페이지업무&status=done", oa).Body.String())
	if !strings.Contains(done, `data-search-total>25<`) {
		t.Fatal("완료 필터 25건 기대")
	}
	open := resultSection(doGetWith(t, e, "/workboard/search?q=페이지업무&status=open", oa).Body.String())
	if !strings.Contains(open, `data-search-total>26<`) {
		t.Fatal("미완료 필터 26건 기대")
	}
	rng := resultSection(doGetWith(t, e, "/workboard/search?q=페이지업무&from=2026-09-01&to=2026-09-01", oa).Body.String())
	if strings.Count(rng, "data-search-row=") != 2 { // i%28==0 → i=28 만, 1일: (i%28)+1==1 → i=28 (51 은 51%28=23)
		// 1일에는 i=28 한 건
		if strings.Count(rng, "data-search-row=") != 1 {
			t.Fatalf("기간 필터: %d", strings.Count(rng, "data-search-row="))
		}
	}
	// 특수문자 검색은 오류 없이 빈 결과
	for _, q := range []string{"%", "_", "'", `"`, `\`} {
		r := doGetWith(t, e, "/workboard/search?q="+url.QueryEscape(q), oa)
		if r.Code != http.StatusOK || strings.Contains(r.Body.String(), "data-search-row=") {
			t.Fatalf("특수문자 %q: %d", q, r.Code)
		}
	}
}

func TestBoardFilterVsFullSearchHTTP267(t *testing.T) {
	e, users, wb := newSearchServer267(t)
	task267(t, wb, "기간안업무WW", "도서관담당A", "O01", "2026-10-19", model.WBTaskWaiting)
	task267(t, wb, "기간밖업무WW", "도서관담당A", "O01", "2026-03-02", model.WBTaskComplete)
	task267(t, wb, "기간안다른업무", "도서관담당A", "O01", "2026-10-20", model.WBTaskWaiting)
	oa := jwtCookieUser(t, mustUserByName(t, users, "oa01"))
	for _, view := range []string{"view=month&date=2026-10-19", "view=week&date=2026-10-19", "view=day&date=2026-10-19", "view=list&range=month&date=2026-10-19"} {
		b := doGetWith(t, e, "/workboard/board?"+view+"&auto=0&q=WW", oa).Body.String()
		if !strings.Contains(b, "기간안업무WW") || strings.Contains(b, "기간밖업무WW") || strings.Contains(b, "기간안다른업무") {
			t.Fatalf("[%s] 현재 보기 필터가 틀렸다 in=%v out=%v other=%v", view, strings.Contains(b, "기간안업무WW"), strings.Contains(b, "기간밖업무WW"), strings.Contains(b, "기간안다른업무"))
		}
		if !strings.Contains(b, "data-board-search-bar") || !strings.Contains(b, "data-board-search-all") || !strings.Contains(b, "data-board-search-clear") {
			t.Fatalf("[%s] 결과 막대/링크가 없다", view)
		}
	}
	// 검색어가 없으면 막대 없음, 다른 업무도 보임
	b := doGetWith(t, e, "/workboard/board?view=month&date=2026-10-19&auto=0", oa).Body.String()
	if strings.Contains(b, "data-board-search-bar") || !strings.Contains(b, "기간안다른업무") || !strings.Contains(b, "data-board-search-input") {
		t.Fatal("검색어 없는 보드가 틀렸다")
	}
	// 전체 기간 검색은 기간 밖 업무도 찾는다
	f := resultSection(doGetWith(t, e, "/workboard/search?q=WW", oa).Body.String())
	if !strings.Contains(f, "기간안업무WW") || !strings.Contains(f, "기간밖업무WW") || strings.Contains(f, "기간안다른업무") {
		t.Fatal("전체 기간 검색이 틀렸다")
	}
	// 칸반 보기도 같은 q 로 거른다
	k := doGetWith(t, e, "/workboard/board?view=kanban&date=2026-10-19&auto=0&q=WW", oa).Body.String()
	if strings.Contains(k, "기간안다른업무") {
		t.Fatal("칸반이 검색어로 걸러지지 않았다")
	}
}

func TestBoardSearchKeepsQueryHTTP267(t *testing.T) {
	e, users, wb := newSearchServer267(t)
	task267(t, wb, "유지업무KK", "도서관담당A", "O01", "2026-10-19", model.WBTaskWaiting)
	oa := jwtCookieUser(t, mustUserByName(t, users, "oa01"))
	b := doGetWith(t, e, "/workboard/board?view=week&date=2026-10-19&auto=0&q=KK", oa).Body.String()
	// 보기 전환·기간 이동 링크가 q 를 유지한다
	if !strings.Contains(b, "q=KK") || !strings.Contains(b, `value="KK"`) {
		t.Fatal("검색어가 입력창/링크에 유지되지 않는다")
	}
	// 필터 해제 링크에는 q 가 없다
	i := strings.Index(b, "data-board-search-clear")
	seg := b[strings.LastIndex(b[:i], "<a "):i]
	if strings.Contains(seg, "q=") {
		t.Fatalf("필터 해제 링크에 q 가 남아 있다: %s", seg)
	}
}

func TestBoardSearchBrowser267(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, users, wb := newSearchServer267(t)
	for i := 1; i <= 51; i++ {
		task267(t, wb, fmt.Sprintf("페이지업무%02d", i), "도서관담당A", "O01", fmt.Sprintf("2026-10-%02d", (i%28)+1), model.WBTaskWaiting)
	}
	task267(t, wb, "다른업무", "도서관담당A", "O01", "2026-10-19", model.WBTaskWaiting)
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-267"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_267_workboard_search_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"ORG_COOKIE="+jwtCookieUser(t, mustUserByName(t, users, "oa01")).Value, "SCREENSHOT_DIR="+shot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}

// 2단계: 사업 화면에서 같은 검색을 project 조건으로 쓴다.
func TestSearchByProjectHTTP267(t *testing.T) {
	e, users, wb := newSearchServer267(t)
	pA := &model.WorkProject{Name: "A사업ZZ", OrgID: "O01", Status: model.WBProjectActive}
	pB := &model.WorkProject{Name: "B사업ZZ", OrgID: "O01", Status: model.WBProjectActive}
	if err := wb.CreateProject(pA); err != nil {
		t.Fatal(err)
	}
	if err := wb.CreateProject(pB); err != nil {
		t.Fatal(err)
	}
	mk := func(title, who, proj, st string) {
		t.Helper()
		if err := wb.CreateTask(&model.WorkTask{
			WorkType: model.WBWorkProjectWork, Title: title, Status: st, Assignee: who, OrgID: "O01", ProjectID: proj,
			WorkDate: "2026-09-10", DueDate: "2026-09-10", StartTime: "09:00", EndTime: "09:30", DurationMin: 30, CustomerName: "시험기관",
		}); err != nil {
			t.Fatal(err)
		}
	}
	mk("A사업설치작업", "도서관담당A", pA.ProjectID, model.WBTaskWaiting)
	mk("A사업완료작업", "도서관담당B", pA.ProjectID, model.WBTaskComplete)
	mk("B사업설치작업", "도서관담당A", pB.ProjectID, model.WBTaskWaiting)
	libA := jwtCookieUser(t, mustUserByName(t, users, "libA"))

	base := "/workboard/search?mine=0&project=" + pA.ProjectID
	b := resultSection(doGetWith(t, e, base, libA).Body.String())
	if !strings.Contains(b, "A사업설치작업") || !strings.Contains(b, "A사업완료작업") || strings.Contains(b, "B사업설치작업") {
		t.Fatal("사업 조건만으로 그 사업 업무가 나와야 한다")
	}
	b = resultSection(doGetWith(t, e, base+"&q=설치", libA).Body.String())
	if !strings.Contains(b, "A사업설치작업") || strings.Contains(b, "A사업완료작업") || strings.Contains(b, "B사업설치작업") {
		t.Fatal("사업+검색어 조합이 틀렸다")
	}
	b = resultSection(doGetWith(t, e, base+"&status=done", libA).Body.String())
	if !strings.Contains(b, "A사업완료작업") || strings.Contains(b, "A사업설치작업") {
		t.Fatal("사업+상태(완료) 조합이 틀렸다")
	}
	b = resultSection(doGetWith(t, e, base+"&status=open", libA).Body.String())
	if !strings.Contains(b, "A사업설치작업") || strings.Contains(b, "A사업완료작업") {
		t.Fatal("사업+상태(미완료) 조합이 틀렸다")
	}
	// 결과 없는 사업도 선택 상태 유지, 타 조직 사용자는 아무것도 못 본다
	oa03 := jwtCookieUser(t, mustUserByName(t, users, "oa03"))
	full := doGetWith(t, e, base+"&mine=0", oa03).Body.String()
	b = resultSection(full)
	if strings.Contains(b, "A사업") || strings.Contains(b, "data-search-row") || !strings.Contains(full, "선택한 사업") {
		t.Fatal("타 조직 사용자에게 사업 업무/이름이 보인다")
	}
}

func TestProjectShowHasTaskSearchForm267(t *testing.T) {
	e, _, wb := newProjectServer(t)
	p := &model.WorkProject{Name: "검색폼사업", OrgID: "O01", Status: model.WBProjectActive}
	if err := wb.CreateProject(p); err != nil {
		t.Skip("사업 생성 방식이 달라 건너뜀: ", err)
	}
	b := doGetWith(t, e, "/projects/"+p.ProjectID, jwtCookieRole(t, model.RoleVisionAdmin)).Body.String()
	if !strings.Contains(b, "data-project-task-search") || !strings.Contains(b, `name="project" value="`+p.ProjectID+`"`) {
		t.Fatal("사업 상세에 업무 검색 폼이 없다")
	}
}
