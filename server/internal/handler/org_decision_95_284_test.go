package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

func newOrgDecisionServer(t *testing.T) (*echo.Echo, *repository.UserRepo, *repository.OrgDecisionRepo, func(q string) string) {
	t.Helper()
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "orgdec-h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	_, _ = db.Exec(`PRAGMA foreign_keys=OFF`)
	_, _ = db.Exec(`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,kind,is_active,sort_order) VALUES ('O02','O02','미디어사업팀','business',1,20),('O03','O03','SI사업팀','business',1,30)`)
	users := repository.NewUserRepo(db)
	for _, u := range []model.User{
		{Username: "oa01", PasswordHash: HashPassword("password10"), FullName: "도서관관리자", Role: model.RoleOrgAdmin, IsActive: true, OrgID: model.OrgIDLibrary, ProfileDone: true},
		{Username: "oa02", PasswordHash: HashPassword("password10"), FullName: "미디어관리자", Role: model.RoleOrgAdmin, IsActive: true, OrgID: "O02", ProfileDone: true},
		{Username: "libA", PasswordHash: HashPassword("password10"), FullName: "도서관담당A", Role: model.RoleTech, IsActive: true, OrgID: model.OrgIDLibrary, ProfileDone: true},
		{Username: "medB", PasswordHash: HashPassword("password10"), FullName: "미디어담당B", Role: model.RoleTech, IsActive: true, OrgID: "O02", ProfileDone: true},
		{Username: "vs1", PasswordHash: HashPassword("password10"), FullName: "비젼관리자", Role: model.RoleVisionAdmin, IsActive: true, ProfileDone: true},
	} {
		u := u
		if err := users.Create(&u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO as_receipts(as_id,as_number,customer_id,org_id,assigned_to,assigned_user_id) VALUES ('A1','N-A1','c','O01','도서관담당A','')`); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.Use(h.Auth.RequireActiveRole)
	g.GET("/org-decision", h.Auth.OrgDecisionForm)
	g.POST("/org-decision", h.Auth.OrgDecisionApply)
	g.GET("/admin/org-resolve", h.Auth.OrgResolveList)
	g.POST("/admin/org-resolve", h.Auth.OrgResolveApply)
	state := func(q string) string {
		var s string
		_ = db.QueryRow(q).Scan(&s)
		return s
	}
	return e, users, repository.NewOrgDecisionRepo(db), state
}

// 권한: 소속 조직의 조직관리자·비젼관리자만 선택 화면을 본다. 수행 조직·타 조직·담당자는 404.
func TestOrgDecisionFormPermissions(t *testing.T) {
	e, users, _, _ := newOrgDecisionServer(t)
	med := mustUserByName(t, users, "medB")
	for _, tc := range []struct {
		user string
		want int
	}{
		{"oa01", http.StatusOK}, {"vs1", http.StatusOK},
		{"oa02", http.StatusNotFound}, {"libA", http.StatusNotFound}, {"medB", http.StatusNotFound},
	} {
		u := mustUserByName(t, users, tc.user)
		rec := doGetWith(t, e, orgDecisionHref("as", "A1", med.UserID), jwtCookieUser(t, u))
		if rec.Code != tc.want {
			t.Errorf("%s: %d want %d %s", tc.user, rec.Code, tc.want, rec.Body.String())
		}
	}
	rec := doGetWith(t, e, orgDecisionHref("as", "NOPE", ""), jwtCookieUser(t, mustUserByName(t, users, "oa01")))
	if rec.Code != http.StatusNotFound {
		t.Errorf("없는 건 %d", rec.Code)
	}
}

// 선택 전(사유 부족·권한 없음)에는 저장되지 않고, 선택하면 저장된다.
func TestOrgDecisionPost(t *testing.T) {
	e, users, _, state := newOrgDecisionServer(t)
	med := mustUserByName(t, users, "medB")
	post := func(user, choice, reason string) *httptest.ResponseRecorder {
		f := url.Values{"kind": {"as"}, "id": {"A1"}, "to": {med.UserID}, "choice": {choice}, "reason": {reason}}
		req := httptest.NewRequest(http.MethodPost, "/org-decision", strings.NewReader(f.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(jwtCookieUser(t, mustUserByName(t, users, user)))
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("oa01", "keep", "짧음"); rec.Code != http.StatusSeeOther || state(`SELECT perform_org_id FROM as_receipts WHERE as_id='A1'`) != "" {
		t.Errorf("사유 부족인데 저장됨 %d", rec.Code)
	}
	if rec := post("oa02", "keep", "타 조직 관리자"); rec.Code != http.StatusNotFound || state(`SELECT perform_org_id FROM as_receipts WHERE as_id='A1'`) != "" {
		t.Errorf("타 조직 관리자가 저장함 %d", rec.Code)
	}
	if rec := post("oa01", "keep", "미디어팀이 수행"); rec.Code != http.StatusSeeOther {
		t.Fatalf("keep %d", rec.Code)
	}
	if got := state(`SELECT perform_org_id FROM as_receipts WHERE as_id='A1'`); got != "O02" {
		t.Errorf("perform_org_id=%q", got)
	}
	if got := state(`SELECT org_id FROM as_receipts WHERE as_id='A1'`); got != "O01" {
		t.Errorf("소속이 바뀜 %q", got)
	}
}

// 담당자 변경 경로의 검사: 다른 조직의 실제 직원이면 선택 화면 안내(409), 모르는 이름은 기존 400, 같은 조직은 통과.
func TestCheckAssigneeOrDecideTable(t *testing.T) {
	_, users, _, _ := newOrgDecisionServer(t)
	med := mustUserByName(t, users, "medB")
	lib := mustUserByName(t, users, "libA")
	for _, tc := range []struct {
		name, kind, id, assignee, uid string
		wantCode                      int
		wantURL                       bool
	}{
		{"같은 조직", "as", "A1", "도서관담당A", lib.UserID, 0, false},
		{"타 조직 직원(AS)", "as", "A1", "미디어담당B", med.UserID, http.StatusConflict, true},
		{"타 조직 직원(업무)", "task", "T1", "미디어담당B", "", http.StatusConflict, true},
		{"타 조직 직원(점검)", "visit", "V1", "미디어담당B", "", http.StatusConflict, true},
		{"모르는 이름", "as", "A1", "없는사람", "", http.StatusBadRequest, false},
		{"종류 모름(기존 경로)", "", "", "미디어담당B", "", http.StatusBadRequest, false},
	} {
		err := checkAssigneeOrDecide(users, tc.kind, tc.id, model.OrgIDLibrary, tc.assignee, tc.uid, "")
		if tc.wantCode == 0 {
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		he, ok := err.(*echo.HTTPError)
		if !ok || he.Code != tc.wantCode {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if has := strings.Contains(he.Message.(string), "/org-decision?"); has != tc.wantURL {
			t.Errorf("%s: 안내 주소 포함=%v", tc.name, has)
		}
	}
}

// 선택 대기 목록: 비젼관리자·조직관리자만, 읽기·일반 직원은 404. 조직관리자는 자기 조직 건만 처리한다.
func TestOrgResolveListPermissions(t *testing.T) {
	e, users, _, _ := newOrgDecisionServer(t)
	for _, tc := range []struct {
		user string
		want int
	}{{"vs1", 200}, {"oa01", 200}, {"oa02", 200}, {"libA", 404}, {"medB", 404}} {
		rec := doGetWith(t, e, "/admin/org-resolve", jwtCookieUser(t, mustUserByName(t, users, tc.user)))
		if rec.Code != tc.want {
			t.Errorf("%s: %d want %d", tc.user, rec.Code, tc.want)
		}
	}
	f := url.Values{"id": {"1"}, "action": {"dismissed"}, "reason": {"짧"}}
	req := httptest.NewRequest(http.MethodPost, "/admin/org-resolve", strings.NewReader(f.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(jwtCookieUser(t, mustUserByName(t, users, "libA")))
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("일반 직원 POST %d", rec.Code)
	}
}

// 칸반 이동과 프로젝트 업무 조치의 담당자 검사도 타 조직 직원이면 선택 화면 안내(409)로 막는다.
func TestKanbanAndProjectWorkAssigneeDecision(t *testing.T) {
	_, users, _, _ := newOrgDecisionServer(t)
	ops := handlerKanbanOps{h: &WorkboardHandler{userRepo: users}}
	for _, tc := range []struct {
		key  string
		want int
		url  bool
	}{
		{"as:A1", http.StatusConflict, true},
		{"task:T1", http.StatusConflict, true},
		{"mnt:V1", http.StatusBadRequest, false},
	} {
		err := ops.CheckAssignee(tc.key, model.OrgIDLibrary, "미디어담당B", "")
		he, ok := err.(*echo.HTTPError)
		if !ok || he.Code != tc.want || strings.Contains(he.Message.(string), "/org-decision?") != tc.url {
			t.Errorf("%s: %v", tc.key, err)
		}
	}
	if err := ops.CheckAssignee("as:A1", model.OrgIDLibrary, "도서관담당A", ""); err != nil {
		t.Errorf("같은 조직: %v", err)
	}
	// 프로젝트 업무 조치: 409 는 그대로, 그 밖의 담당자 오류는 화면 오류 코드(assignee)
	if err := pwAssigneeErr(errAssigneeOtherOrgDecision("task", "T1", "u")); err == nil || err.(*echo.HTTPError).Code != http.StatusConflict {
		t.Errorf("409 보존: %v", err)
	}
	if e, ok := pwAssigneeErr(echo.NewHTTPError(http.StatusBadRequest, "x")).(*pwActionErr); !ok || e.code != "assignee" {
		t.Errorf("assignee 코드: %v", e)
	}
}
