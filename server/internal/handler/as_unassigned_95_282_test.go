package handler

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/auditlog"
	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-282: 미배정 AS 카드는 한 곳(CollectUnassigned)에서만, 완료·종료는 미배정이 아니다, 담당자 없이 끝나지 않게 보정한다.

func newUnassignedAS282(t *testing.T, repo *repository.ASRepo, symptom string) *model.ASReceipt {
	t.Helper()
	as := &model.ASReceipt{CustomerID: "cust_a", ReceiptChannel: "phone", Requester: "홍길동", Symptom: symptom,
		Urgency: "normal", Priority: "normal", ReceiptDatetime: time.Now()}
	if err := repo.Create(as); err != nil {
		t.Fatal(err)
	}
	return as
}

func asCards282(cards []model.WBCard, asID string) int {
	n := 0
	for _, c := range cards {
		if c.RefID == asID {
			n++
		}
	}
	return n
}

func Test95_282_PaletteOneUnassignedCardAndClosedExcluded(t *testing.T) {
	_, h, repo, _, _ := newASActionFixture(t)
	as := newUnassignedAS282(t, repo, "미배정 한 건")
	for _, all := range []bool{false, true} {
		asC, _, _, _, unassigned, err := h.Workboard.registerPalette(repository.OrgAll, all)
		if err != nil {
			t.Fatal(err)
		}
		if n := asCards282(unassigned, as.ASID); n != 1 {
			t.Fatalf("palette all=%v 미배정 카드 %d장(1장이어야 한다)", all, n)
		}
		if asCards282(asC, as.ASID) != 0 {
			t.Fatalf("미배정 AS 가 일반 AS 카드에도 있다")
		}
	}
	// 완료 처리(담당자 없음): palette=all 이어도 미배정 카드·카운트에서 빠진다.
	as.Status = "completed"
	if err := repo.Update(as); err != nil {
		t.Fatal(err)
	}
	for _, all := range []bool{false, true} {
		_, _, _, _, unassigned, err := h.Workboard.registerPalette(repository.OrgAll, all)
		if err != nil {
			t.Fatal(err)
		}
		if n := asCards282(unassigned, as.ASID); n != 0 {
			t.Fatalf("완료 건이 미배정 카드로 남음 all=%v n=%d", all, n)
		}
	}
	items, err := h.Workboard.workBoard.CollectUnassigned(repository.OrgAll)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.RefID == as.ASID {
			t.Fatal("CollectUnassigned 에 완료 건이 있다")
		}
	}
}

func Test95_282_PaletteUsedSourceExcludedAndCountsMatch(t *testing.T) {
	_, h, repo, _, _ := newASActionFixture(t)
	a := newUnassignedAS282(t, repo, "배치 안 한 건")
	b := newUnassignedAS282(t, repo, "이미 일정에 올린 건")
	if _, err := h.AS.db.Exec(`INSERT INTO work_tasks(task_id,title,work_type,work_date,status,assignee,source_type,source_id)
		VALUES ('T282','[AS] b','as','2026-12-20','waiting','양기헌','as',?)`, b.ASID); err != nil {
		t.Fatal(err)
	}
	_, _, _, _, unassigned, err := h.Workboard.registerPalette(repository.OrgAll, false)
	if err != nil {
		t.Fatal(err)
	}
	if asCards282(unassigned, a.ASID) != 1 || asCards282(unassigned, b.ASID) != 0 {
		t.Fatalf("usedSource 제외 a=%d b=%d", asCards282(unassigned, a.ASID), asCards282(unassigned, b.ASID))
	}
	// 같은 기준: 팔레트(배치된 건 제외) 건수 = 미계획 업무함·대시보드가 쓰는 CollectUnassigned(배치된 건 제외 후) 건수.
	items, err := h.Workboard.workBoard.CollectUnassigned(repository.OrgAll)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, it := range items {
		ids[it.Prefix+":"+it.RefID] = true
	}
	if len(ids) != len(items) {
		t.Fatalf("CollectUnassigned 중복 %d/%d", len(ids), len(items))
	}
	if len(unassigned) != len(items)-1 { // 배치된 b 한 건만 팔레트에서 빠진다
		t.Fatalf("건수 불일치 팔레트=%d 수집=%d", len(unassigned), len(items))
	}
}

func Test95_282_UnassignedStatusSetIsOne(t *testing.T) {
	for _, s := range []string{"received", "assigned", "in_progress", "transfer"} {
		if !model.IsASUnassignedStatus(s) {
			t.Fatalf("%s", s)
		}
	}
	for _, s := range []string{"completed", "closed", "cancelled", "hold", "partial_complete"} {
		if model.IsASUnassignedStatus(s) {
			t.Fatalf("%s 는 미배정 상태가 아니다", s)
		}
	}
	if !strings.Contains(model.ASUnassignedStatusSQL(), "'transfer'") {
		t.Fatal("SQL 상수")
	}
}

func addTech282(t *testing.T, h *Handler, username, name, org string) *model.User {
	t.Helper()
	u := &model.User{Username: username, PasswordHash: HashPassword("password10"), FullName: name,
		Role: model.RoleTech, IsActive: true, OrgID: org, ProfileDone: true}
	if err := h.Auth.userRepo.Create(u); err != nil {
		t.Fatal(err)
	}
	return u
}

func clearAssignee282(t *testing.T, h *Handler, asID string) {
	t.Helper()
	if _, err := h.AS.db.Exec(`UPDATE as_receipts SET assigned_to='', assigned_user_id='' WHERE as_id=?`, asID); err != nil {
		t.Fatal(err)
	}
}

func postAction282(t *testing.T, e *echo.Echo, u *model.User, asID string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	fillCauseCatsFromLegacyType(form)
	form.Set("action_short_ok", "1")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://localhost/as/"+asID+"/update", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(jwtCookieUser(t, u))
	e.ServeHTTP(rec, req)
	return rec
}

func Test95_282_CloseFillsAssigneeFromWorkerAndWarnsOutsideOrg(t *testing.T) {
	e, h, repo, _, asID := newASActionFixture(t)
	tech := addTech282(t, h, "in282", "조직안282", model.OrgIDLibrary)
	out := addTech282(t, h, "out282", "조직밖282", "O02")
	done := func(worker string) url.Values {
		return url.Values{"work_place": {"field"}, "process_type": {"visit"}, "visit_date": {"2026-08-10"}, "cause_cat1": {"rfid"}, "cause_cat2": {"rfid.hw"},
			"cause_cat3": {"rfid.hw.part_check"}, "cause_detail": {"안테나 불량"}, "action_taken": {"안테나 점검"}, "result_code": {model.ResultDone}, "worker": {worker}}
	}
	// 1) 조치 작업자(조직 안)로 채운다.
	clearAssignee282(t, h, asID)
	rec := postAction282(t, e, tech, asID, done("조직안282"))
	got, _ := repo.GetByID(repository.OrgAll, asID)
	if rec.Code != http.StatusSeeOther || got.Status != "completed" || got.AssignedTo != "조직안282" {
		t.Fatalf("조치 작업자로 보정 안 됨 %d %s status=%s assignee=%q", rec.Code, rec.Header().Get("Location"), got.Status, got.AssignedTo)
	}
	// 2) 작업자가 없으면 저장 사용자.
	_, _, repo2, _, asID2 := newASActionFixture(t)
	_ = repo2
	e2, h2, repo3, _, asID3 := newASActionFixture(t)
	tech2 := addTech282(t, h2, "in282b", "조직안282b", model.OrgIDLibrary)
	clearAssignee282(t, h2, asID3)
	rec = postAction282(t, e2, tech2, asID3, done(""))
	got, _ = repo3.GetByID(repository.OrgAll, asID3)
	if rec.Code != http.StatusSeeOther || got.Status != "completed" || got.AssignedUserID != tech2.UserID {
		t.Fatalf("저장 사용자로 보정 안 됨 %d %s %+v", rec.Code, rec.Header().Get("Location"), got)
	}
	_ = asID2
	// 3) 조직 밖 작업자·조직 밖 저장 사용자면 채우지 않는다(완료는 그대로, 담당자는 비어 있음).
	e4, h4, repo4, _, asID4 := newASActionFixture(t)
	outUser := addTech282(t, h4, "out282b", "조직밖282b", "O02")
	clearAssignee282(t, h4, asID4)
	rec = postAction282(t, e4, outUser, asID4, done("조직밖282"))
	got, _ = repo4.GetByID(repository.OrgAll, asID4)
	if got != nil && got.Status == "completed" && strings.TrimSpace(got.AssignedTo) != "" {
		t.Fatalf("조직 밖인데 담당자가 채워짐 %+v", got)
	}
	_ = out
}

func Test95_282_ReopenAndFollowupDefaultToSavingUser(t *testing.T) {
	e, h, repo, _, _ := newReceiptPhotoFixture(t)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.POST("/as/:id/reopen", h.AS.Reopen)
	tech := addTech282(t, h, "tech282", "기술282", model.OrgIDLibrary)
	src := newUnassignedAS282(t, repo, "재접수 원본")
	src.Status = "completed"
	if err := repo.Update(src); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"reopen_reason": {"재발"}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://localhost/as/"+src.ASID+"/reopen", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(jwtCookieUser(t, tech))
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("reopen %d %s", rec.Code, rec.Body.String())
	}
	child := asIDFromHref(rec.Header().Get("Location"))
	got, err := repo.GetByID(repository.OrgAll, child)
	if err != nil || got == nil {
		t.Fatalf("재접수 조회 %v", err)
	}
	if got.AssignedUserID != tech.UserID || got.AssignedTo == "" || !got.IsReopen {
		t.Fatalf("재접수 기본 담당자 %+v", got)
	}
}

func Test95_282_TechCreateDefaultsToSelfAndLogsUnassigned(t *testing.T) {
	logDB := filepath.Join(t.TempDir(), "access.db")
	if err := auditlog.Init(logDB); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(auditlog.Close)
	e, h, repo, _, _ := newReceiptPhotoFixture(t)
	tech := addTech282(t, h, "tech282b", "기술282b", model.OrgIDLibrary)
	post := func(u *model.User, assignee string) string {
		form := url.Values{"customer_id": {"cust_a"}, "symptom": {"기본 담당자 " + assignee}, "received_by": {"x"},
			"receipt_datetime": {time.Now().Format("2006-01-02T15:04")}, "assigned_to": {assignee}}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "http://localhost/as", strings.NewReader(form.Encode()))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
		req.AddCookie(jwtCookieUser(t, u))
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("create %d %s", rec.Code, rec.Body.String())
		}
		return asIDFromHref(rec.Header().Get("Location"))
	}
	id := post(tech, "")
	got, _ := repo.GetByID(repository.OrgAll, id)
	if got == nil || got.AssignedUserID != tech.UserID {
		t.Fatalf("기술 역할 기본 담당자 %+v", got)
	}
	// 조직관리자는 기존대로 선택 필수 — 담당자 없이는 접수되지 않는다.
	form := url.Values{"customer_id": {"cust_a"}, "symptom": {"관리자 빈"}, "receipt_datetime": {time.Now().Format("2006-01-02T15:04")}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://localhost/as", strings.NewReader(form.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(jwtCookie(t))
	e.ServeHTTP(rec, req)
	if rec.Code == http.StatusSeeOther && strings.HasPrefix(rec.Header().Get("Location"), "/as/R") {
		t.Fatal("관리자 접수가 담당자 없이 저장됐다")
	}
	// 감사 로그: 담당자 없이 생성된 경로를 기록한다.
	h2 := &ASHandler{}
	_ = h2
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
	logUnassignedCreated(c, unassignedPathReopen, &model.ASReceipt{ASID: "AS-X", ASNumber: "R2612-999"})
	db, err := sql.Open("sqlite", logDB)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var detail string
	if err := db.QueryRow(`SELECT detail FROM access_logs WHERE detail LIKE '미배정 생성%' ORDER BY rowid DESC LIMIT 1`).Scan(&detail); err != nil {
		t.Fatalf("로그 없음: %v", err)
	}
	if !strings.Contains(detail, "경로=재접수") || !strings.Contains(detail, "R2612-999") {
		t.Fatalf("로그 내용 %q", detail)
	}
}

func Test95_282_ClosedUnassignedListAndExcel(t *testing.T) {
	e, h, repo, _, _ := newReceiptPhotoFixture(t)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.GET("/as/closed-unassigned", h.AS.ClosedUnassigned)
	as := newUnassignedAS282(t, repo, "완료인데 빈 담당")
	as.Status = "completed"
	if err := repo.Update(as); err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil)
		req.AddCookie(jwtCookie(t))
		e.ServeHTTP(rec, req)
		return rec
	}
	rec := get("/as/closed-unassigned")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), as.ASNumber) || !strings.Contains(rec.Body.String(), "읽기 전용") {
		t.Fatalf("목록 %d", rec.Code)
	}
	x := get("/as/closed-unassigned?format=xlsx")
	if x.Code != http.StatusOK || !strings.Contains(x.Header().Get("Content-Disposition"), ".xlsx") || x.Body.Len() < 200 {
		t.Fatalf("엑셀 %d %s", x.Code, x.Header().Get("Content-Disposition"))
	}
	var n int
	_ = h.AS.db.QueryRow(`SELECT COUNT(*) FROM as_receipts WHERE as_id=? AND COALESCE(assigned_to,'')=''`, as.ASID).Scan(&n)
	if n != 1 {
		t.Fatal("목록 조회가 데이터를 고쳤다")
	}
}

// hold·partial·transfer 는 접수가 끝나지 않으므로 담당자를 보정하지 않는다(미배정 카드로 배정을 유도).
func Test95_282_NoFillWhenNotClosed(t *testing.T) {
	e, h, _, _, _ := newASActionFixture(t)
	tech := addTech282(t, h, "pol282", "정책282", model.OrgIDLibrary)
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
	c.Set("user_id", tech.UserID)
	c.Set("user_name", tech.FullName)
	for _, st := range []string{"hold", "partial_complete", "transfer", "in_progress", "received", "cancelled"} {
		as := &model.ASReceipt{ASNumber: "R-" + st, Status: st, OrgID: model.OrgIDLibrary}
		if h.AS.fillAssigneeOnClose(c, as, "") || strings.TrimSpace(as.AssignedTo) != "" {
			t.Fatalf("%s 는 보정하면 안 된다", st)
		}
	}
	for _, st := range []string{"completed", "closed"} {
		as := &model.ASReceipt{ASNumber: "R-" + st, Status: st, OrgID: model.OrgIDLibrary}
		if !h.AS.fillAssigneeOnClose(c, as, "") || as.AssignedUserID != tech.UserID {
			t.Fatalf("%s 는 저장 사용자로 보정해야 한다", st)
		}
	}
	// 이미 담당자가 있으면 건드리지 않는다.
	as := &model.ASReceipt{Status: "completed", AssignedTo: "기존", OrgID: model.OrgIDLibrary}
	if h.AS.fillAssigneeOnClose(c, as, "다른사람") || as.AssignedTo != "기존" {
		t.Fatal("기존 담당자를 덮었다")
	}
}

// 국방대학교 시나리오: 열린 미배정 접수(115 형)는 일일 업무 등록 화면에 한 장만, 완료된 접수(116 형)는 palette=all 이어도 미배정에 없다.
func Test95_282_RegisterScreenShowsOneUnassignedCard(t *testing.T) {
	e, db, _, _, oa := new172(t)
	seed172AS(t, db, "A282OPEN", "")
	seed172AS(t, db, "A282DONE", "")
	if _, err := db.Exec(`UPDATE as_receipts SET status='completed', complete_datetime=datetime('now') WHERE as_id='A282DONE'`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"/workboard/register", "/workboard/register?palette=all"} {
		body := doGetWith(t, e, q, jwtCookieUser(t, oa)).Body.String()
		if n := strings.Count(body, "R-A282OPEN"); n < 1 {
			t.Fatalf("%s: 열린 미배정 카드가 없다", q)
		}
		// 같은 접수가 여러 팔레트에 두 번 나오지 않는다(미계획업무 카드 1장).
		sec := body[strings.Index(body, "미계획업무"):]
		if strings.Count(sec[:min(len(sec), 60000)], `data-ref-id="A282OPEN"`) > 1 {
			t.Fatalf("%s: 미배정 카드가 두 장 이상", q)
		}
		if strings.Contains(body[strings.Index(body, "미계획업무"):], "R-A282DONE") && strings.Contains(q, "palette=all") {
			// 완료 건은 담당자 있는 AS 팔레트(흐리게)에는 나올 수 있으나 미배정 카드는 아니다.
			unAssigned := regexpUnassignedBlock(body)
			if strings.Contains(unAssigned, "R-A282DONE") {
				t.Fatalf("%s: 완료 건이 미배정 카드로 남음", q)
			}
		}
	}
}

func regexpUnassignedBlock(body string) string {
	i := strings.Index(body, "미계획업무")
	if i < 0 {
		return ""
	}
	return body[i:]
}
