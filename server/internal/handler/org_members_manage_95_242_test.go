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
)

// 95-242: 비젼관리자 조직원 추가·삭제(조직 선택, 체크 삭제 → 조직 미등록, 전체 사용자에서 추가).
func Test95_242_VisionMembersAddRemove(t *testing.T) {
	e, users, _, _ := v68App(t)
	vs := &model.User{Username: "vs242", PasswordHash: HashPassword("password10"), FullName: "비젼242", Role: model.RoleVisionAdmin, IsActive: true, ProfileDone: true}
	oa := &model.User{Username: "oa242", PasswordHash: HashPassword("password10"), FullName: "조직장242", Role: model.RoleOrgAdmin, IsActive: true, OrgID: "O01", ProfileDone: true}
	a := &model.User{Username: "a242", PasswordHash: HashPassword("password10"), FullName: "가조직원", Role: model.RoleTech, IsActive: true, OrgID: "O01", ProfileDone: true}
	b := &model.User{Username: "b242", PasswordHash: HashPassword("password10"), FullName: "나조직원", Role: model.RoleSupport, IsActive: true, OrgID: "O01", ProfileDone: true}
	c2 := &model.User{Username: "c242", PasswordHash: HashPassword("password10"), FullName: "다타조직", Role: model.RoleTech, IsActive: true, OrgID: "O02", ProfileDone: true}
	free := &model.User{Username: "f242", PasswordHash: HashPassword("password10"), FullName: "라미등록", Role: model.RoleTech, IsActive: true, OrgID: "", ProfileDone: true}
	for _, u := range []*model.User{vs, oa, a, b, c2, free} {
		if err := users.Create(u); err != nil {
			t.Fatal(err)
		}
	}
	vsCK, oaCK := visionCookie(t, vs), jwtOrgCookie(t, oa)
	post := func(path string, ck *http.Cookie, v url.Values) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		rq := httptest.NewRequest(http.MethodPost, path, strings.NewReader(v.Encode()))
		rq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		rq.AddCookie(ck)
		e.ServeHTTP(rr, rq)
		return rr
	}
	orgOf := func(id string) string {
		u, _ := users.GetByID(id)
		return strings.TrimSpace(u.OrgID)
	}

	// 화면: 조직 드롭다운, 조직원 체크박스, 추가·삭제 버튼, 조직 미등록 구역
	page := doGetWith(t, e, "/admin/my-org/members?org=O01", vsCK)
	body := page.Body.String()
	for _, want := range []string{"data-vision-members", "data-vm-org", "data-vm-remove", "data-vm-add-open", "data-vm-unreg", "가조직원", "나조직원", "라미등록"} {
		if page.Code != http.StatusOK || !strings.Contains(body, want) {
			t.Fatalf("화면에 %q 가 없다 (code %d)", want, page.Code)
		}
	}
	// 조직관리자는 이 기능을 쓸 수 없다(403)
	if rr := post("/admin/my-org/members/remove", oaCK, url.Values{"org_id": {"O01"}, "user_id": {a.UserID}}); rr.Code != http.StatusForbidden {
		t.Fatalf("조직관리자의 삭제 %d", rr.Code)
	}
	if orgOf(a.UserID) != "O01" {
		t.Fatal("조직관리자가 삭제했다")
	}
	// 삭제: 조직 미등록으로 이동, 조직관리자는 삭제되지 않음
	rr := post("/admin/my-org/members/remove", vsCK, url.Values{"org_id": {"O01"}, "user_id": {a.UserID, oa.UserID}})
	if rr.Code != http.StatusSeeOther || strings.Contains(rr.Header().Get("Location"), "err=") {
		t.Fatalf("삭제 %d %s", rr.Code, rr.Header().Get("Location"))
	}
	if orgOf(a.UserID) != model.OrgIDUnassigned {
		t.Fatalf("삭제된 조직원은 「조직 미등록」 표식이어야 한다(빈 값은 도서관으로 간주됨): %q", orgOf(a.UserID))
	}
	if model.OrgIDUnassigned == model.OrgIDLibrary || strings.TrimSpace(model.OrgIDUnassigned) == "" {
		t.Fatal("미등록 표식이 도서관·빈 값과 겹친다")
	}
	if orgOf(oa.UserID) != "O01" {
		t.Fatal("조직관리자는 삭제할 수 없다")
	}
	if !strings.Contains(doGetWith(t, e, "/admin/my-org/members?org=O01", vsCK).Body.String(), "조직 미등록 사용자") {
		t.Fatal("미등록 구역이 없다")
	}
	// 다른 조직 조직원은 이 조직의 삭제 대상이 아니다
	if post("/admin/my-org/members/remove", vsCK, url.Values{"org_id": {"O01"}, "user_id": {c2.UserID}}); orgOf(c2.UserID) != "O02" {
		t.Fatal("다른 조직 사용자가 삭제됐다")
	}
	// 추가: 미등록·타 조직 사용자를 이 조직에 넣는다(조직관리자는 제외)
	rr = post("/admin/my-org/members/add", vsCK, url.Values{"org_id": {"O01"}, "user_id": {a.UserID, free.UserID, c2.UserID, oa.UserID}})
	if rr.Code != http.StatusSeeOther || strings.Contains(rr.Header().Get("Location"), "err=") {
		t.Fatalf("추가 %d %s", rr.Code, rr.Header().Get("Location"))
	}
	for _, id := range []string{a.UserID, free.UserID, c2.UserID} {
		if orgOf(id) != "O01" {
			t.Fatalf("추가 안 됨 %s %q", id, orgOf(id))
		}
	}
	// 체크 없이 누르면 안내, 없는 조직은 404
	if rr := post("/admin/my-org/members/add", vsCK, url.Values{"org_id": {"O01"}}); !strings.Contains(rr.Header().Get("Location"), "err=") {
		t.Fatal("체크 없는 추가가 통과했다")
	}
	if rr := post("/admin/my-org/members/add", vsCK, url.Values{"org_id": {"NOPE"}, "user_id": {b.UserID}}); rr.Code != http.StatusNotFound {
		t.Fatalf("없는 조직 %d", rr.Code)
	}
}

// 조직에서 삭제된 사용자는 어느 조직의 업무도 볼 수 없다(빈 소속이 「도서관」으로 간주되는 것을 피한다).
func Test95_242_UnassignedUserSeesNoOrgTask(t *testing.T) {
	e, _, me, _, repo := seedPersonalBoard(t, "sqlite", filepath.Join(t.TempDir(), "p242.db"))
	ck := jwtCookieUser(t, me)
	const day = "2026-11-05"
	rec := doFormWith(t, e, "/workboard/tasks", url.Values{
		"work_type": {"support"}, "title": {"조직업무"}, "due_date": {day}, "work_date": {day},
		"start_time": {"09:00"}, "end_time": {"09:30"}, "assignee": {me.FullName}, "project_match_pending": {"1"},
	}, ck)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("업무 등록 %d", rec.Code)
	}
	tasks, _ := repo.ListTasks()
	var id string
	for _, tk := range tasks {
		if tk.Title == "조직업무" {
			id = tk.TaskID
		}
	}
	if id == "" {
		t.Fatal("업무가 없다")
	}
	if doGetWith(t, e, "/workboard/tasks/"+id, ck).Code != http.StatusOK {
		t.Fatal("소속 사용자는 볼 수 있어야 한다")
	}
	out := jwtCookieOrg(t, model.RoleTech, model.OrgIDUnassigned)
	if rr := doGetWith(t, e, "/workboard/tasks/"+id, out); rr.Code != http.StatusNotFound {
		t.Fatalf("조직 미등록 사용자가 조직 업무를 열었다 %d", rr.Code)
	}
}
