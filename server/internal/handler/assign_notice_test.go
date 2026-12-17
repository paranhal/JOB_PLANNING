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

	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

func newAssignNoticeServer(t *testing.T) (*echo.Echo, *sql.DB, *model.User) {
	t.Helper()
	enableViewAsForTest(t)
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "assign-notice.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	users := repository.NewUserRepo(db)
	if err := users.EnsureAdmin(HashPassword("admin")); err != nil {
		t.Fatal(err)
	}
	if err := users.Create(&model.User{
		Username: "choi", PasswordHash: HashPassword("pw"), FullName: "최혜영",
		Role: model.RoleTech, IsActive: true, OrgID: model.OrgIDLibrary, ProfileDone: true,
	}); err != nil {
		t.Fatal(err)
	}
	choi, err := users.GetByUsername("choi")
	if err != nil || choi == nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO customers (customer_id, org_name, official_name, is_active)
		VALUES ('C1','부여군립도서관','부여군립도서관',1)`); err != nil {
		t.Fatal(err)
	}

	e := echo.New()
	e.Renderer = NewRenderer()
	h := New(db)
	g := e.Group("")
	g.Use(h.Auth.AuthMiddleware)
	g.Use(h.Auth.InjectViewAs)
	g.Use(h.Auth.GuardViewAsWrite)
	g.Use(h.InjectAssignNotices)
	g.GET("/", h.Dashboard)
	g.GET("/work", h.Work.List)
	g.GET("/sales/dashboard", h.Sales.Dashboard)
	g.GET("/plan/unplanned", h.Work.UnplannedList)
	g.POST("/as", h.AS.Create)
	g.POST("/view-as", h.Auth.SetViewAs)
	g.POST("/view-as/clear", h.Auth.ClearViewAs)
	g.POST("/work/assign-notices/later", h.Work.AssignNoticeLater)
	g.POST("/work/assign-notices/add", h.Work.AssignNoticeAdd)
	g.POST("/work/assign-notices/transfer", h.Work.AssignNoticeTransfer)
	g.POST("/work/assign/one", h.Work.AssignOne)
	g.POST("/work/transfer/one", h.Work.TransferOne)
	g.POST("/work/hold/one", h.Work.HoldOne)
	g.POST("/work/notice/dismiss", h.Work.DismissOne)
	g.POST("/work/assign/create", h.Work.CreateAssign)
	g.GET("/workboard/register", h.Workboard.Register)
	g.POST("/workboard/tasks", h.Workboard.CreateTask)
	return e, db, choi
}

func jwtCookieUser(t *testing.T, u *model.User) *http.Cookie {
	t.Helper()
	secret := []byte("cs-system-jwt-secret-2026")
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"user_id": u.UserID, "username": u.Username, "role": u.Role,
		"name": u.FullName, "org_id": fixtureOrg(u.OrgID), "is_readonly": u.IsReadOnly,
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	s, err := token.SignedString(secret)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: "token", Value: s, Path: "/"}
}

func doGetWith(t *testing.T, e *echo.Echo, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil)
	// 새 업무 폼은 모달 fetch 다. 헤더 없는 직접 이동은 303 이라 기존 조각 검사는 모달과 같이 붙인다.
	if strings.Contains(path, "/workboard/new-work/form") {
		req.Header.Set("HX-Request", "true")
		req.Header.Set("Accept", "text/html")
	}
	for _, ck := range cookies {
		if ck != nil {
			req.AddCookie(ck)
		}
	}
	e.ServeHTTP(rec, req)
	return rec
}

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == name {
			return ck
		}
	}
	return nil
}

func insertUnseenNotice(t *testing.T, db *sql.DB, userID, sourceID, title string, at time.Time) {
	t.Helper()
	_, err := db.Exec(`
		INSERT INTO work_assign_notices (notice_id, user_id, source_type, source_id, assigned_by, assigned_at)
		VALUES (?,?,?,?,?,?)`,
		"WAN-"+sourceID, userID, "as", sourceID, "U-admin", at.Format("2006-01-02 15:04:05"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		INSERT INTO as_receipts (as_id, as_number, customer_id, receipt_datetime, symptom, status, assigned_to)
		VALUES (?,?,?,?,?,?,?)`,
		sourceID, sourceID, "C1", at.Format("2006-01-02 15:04:05"), title, "open", "최혜영")
	if err != nil {
		t.Fatal(err)
	}
}

func TestAssignNoticeModalAndBadge(t *testing.T) {
	e, db, choi := newAssignNoticeServer(t)
	old := time.Now().AddDate(0, 0, -3)
	insertUnseenNotice(t, db, choi.UserID, "R2609-012", "예약대출기 오류", old)
	insertUnseenNotice(t, db, choi.UserID, "R2609-015", "로그인 오류", old)

	ck := jwtCookieUser(t, choi)
	first := doGetWith(t, e, "/work", ck)
	if first.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", first.Code, first.Body.String())
	}
	body := first.Body.String()
	if !strings.Contains(body, "새로 배정된 업무 2건") {
		t.Fatal("로그인 직후 모달이 없다")
	}
	if !strings.Contains(body, "R2609-012") || !strings.Contains(body, "부여군립도서관") {
		t.Fatal("3일 전 배정이 모달에 없다")
	}
	if !strings.Contains(body, "bg-danger") || !strings.Contains(body, ">2</span>") {
		t.Fatal("사이드바 안 본 건수 뱃지가 없다")
	}
	if !strings.Contains(body, `aria-label="닫기"`) || !strings.Contains(body, ">닫기</button>") {
		t.Fatal("닫기 버튼이 없다")
	}
	if cookieNamed(first, assignNoticeShownCookie) != nil {
		t.Fatal("표시만으로 오늘 봤음 쿠키가 생겼다")
	}
	var seen int
	if err := db.QueryRow(`SELECT COUNT(*) FROM work_assign_notices WHERE user_id=? AND seen_at IS NOT NULL`, choi.UserID).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	if seen != 0 {
		t.Fatal("조회가 seen_at 을 채웠다")
	}

	second := doGetWith(t, e, "/work", ck)
	if second.Code != http.StatusOK {
		t.Fatalf("second status=%d", second.Code)
	}
	if !strings.Contains(second.Body.String(), "새로 배정된 업무") {
		t.Fatal("닫기 전에 모달이 사라졌다")
	}

	later := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://localhost/work/assign-notices/later", nil)
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(ck)
	e.ServeHTTP(later, req)
	if later.Code != http.StatusSeeOther {
		t.Fatalf("later status=%d", later.Code)
	}
	laterCk := cookieNamed(later, assignNoticeShownCookie)
	if laterCk == nil {
		t.Fatal("나중에 후에도 오늘 봤음 쿠키가 없다")
	}
	third := doGetWith(t, e, "/work", ck, laterCk)
	if strings.Contains(third.Body.String(), "새로 배정된 업무") {
		t.Fatal("나중에 이후에도 모달이 떴다")
	}
	if !strings.Contains(third.Body.String(), "bg-danger") {
		t.Fatal("나중에 눌러도 뱃지가 사라졌다")
	}
}

func TestAssignNoticeSelfSkippedAndOtherCreated(t *testing.T) {
	e, db, choi := newAssignNoticeServer(t)
	rec := doForm(t, e, "/as", url.Values{
		"customer_id":      {"C1"},
		"symptom":          {"자기배정"},
		"received_by":      {"관리자"},
		"assigned_to":      {"관리자"},
		"receipt_datetime": {time.Now().Format("2006-01-02T15:04")},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("self create status=%d loc=%s", rec.Code, rec.Header().Get("Location"))
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM work_assign_notices`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("자기 배정 알림 n=%d", n)
	}

	rec = doForm(t, e, "/as", url.Values{
		"customer_id":      {"C1"},
		"symptom":          {"예약대출기 오류"},
		"received_by":      {"관리자"},
		"assigned_to":      {"최혜영"},
		"receipt_datetime": {time.Now().Format("2006-01-02T15:04")},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("assign create status=%d loc=%s", rec.Code, rec.Header().Get("Location"))
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM work_assign_notices WHERE user_id=? AND seen_at IS NULL`, choi.UserID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("다른 사람 배정 알림 n=%d", n)
	}

	page := doGetWith(t, e, "/work", jwtCookieUser(t, choi))
	if !strings.Contains(page.Body.String(), "새로 배정된 업무 1건") {
		t.Fatal("배정받은 로그인에 모달이 없다")
	}
}

func TestAssignNoticeHidesCompletedAndCancelledTasks(t *testing.T) {
	e, db, choi := newAssignNoticeServer(t)
	day := time.Now().Format("2006-01-02")
	now := time.Now().Format("2006-01-02 15:04:05")
	if _, err := db.Exec(`INSERT INTO work_tasks (task_id, work_type, title, work_date, due_date, status, assignee, assignee_user_id)
		VALUES ('T-open','admin','열린일',?,?, 'waiting','최혜영',?)`, day, day, choi.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO work_tasks (task_id, work_type, title, work_date, due_date, status, assignee, assignee_user_id)
		VALUES ('T-done','admin','끝난일',?,?, 'complete','최혜영',?)`, day, day, choi.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO work_assign_notices (notice_id, user_id, source_type, source_id, assigned_by, assigned_at)
		VALUES ('WAN-open',?, 'task','T-open','U-admin',?),
		       ('WAN-done',?, 'task','T-done','U-admin',?)`,
		choi.UserID, now, choi.UserID, now); err != nil {
		t.Fatal(err)
	}

	page := doGetWith(t, e, "/work", jwtCookieUser(t, choi))
	if page.Code != http.StatusOK {
		t.Fatalf("status=%d", page.Code)
	}
	body := page.Body.String()
	if !strings.Contains(body, "새로 배정된 업무 1건") {
		t.Fatalf("열린 건만 떠야 한다: %s", body)
	}
	if strings.Contains(body, "끝난일") {
		t.Fatal("완료된 업무가 팝업에 있다")
	}
	if !strings.Contains(body, "열린일") {
		t.Fatal("안 끝난 업무가 팝업에 없다")
	}

	wb := repository.NewWBRepo(db)
	open, err := wb.GetTask("T-open")
	if err != nil || open == nil {
		t.Fatal(err)
	}
	open.Status = model.WBTaskComplete
	open.CompleteNote = "처리 완료"
	if err := wb.UpdateTask(open); err != nil {
		t.Fatal(err)
	}
	var seen string
	if err := db.QueryRow(`SELECT COALESCE(seen_at,'') FROM work_assign_notices WHERE notice_id='WAN-open'`).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(seen) == "" {
		t.Fatal("완료 후 안 읽은 알림이 읽음 처리되지 않았다")
	}

	page2 := doGetWith(t, e, "/work", jwtCookieUser(t, choi))
	if strings.Contains(page2.Body.String(), "새로 배정된 업무") {
		t.Fatal("완료 후 팝업이 남았다")
	}
}

func TestViewAsBannerWriteForbiddenAndLog(t *testing.T) {
	e, db, choi := newAssignNoticeServer(t)
	admin, err := repository.NewUserRepo(db).GetByUsername("admin")
	if err != nil || admin == nil {
		t.Fatal(err)
	}
	set := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://localhost/view-as", strings.NewReader(url.Values{
		"user_id": {choi.UserID}, "return": {"/work"},
	}.Encode()))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	req.AddCookie(jwtCookieUser(t, admin))
	e.ServeHTTP(set, req)
	if set.Code != http.StatusSeeOther {
		t.Fatalf("set status=%d", set.Code)
	}
	ck := cookieNamed(set, viewAsCookie)
	if ck == nil || ck.Value != choi.UserID {
		t.Fatal("view_as 쿠키가 없다")
	}
	page := doGetWith(t, e, "/work", jwtCookieUser(t, admin), ck)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "시점으로 보고 있습니다") {
		t.Fatalf("띠 없음 status=%d", page.Code)
	}
	if !strings.Contains(page.Body.String(), "돌아가기") {
		t.Fatal("돌아가기가 없다")
	}
	write := httptest.NewRecorder()
	wreq := httptest.NewRequest(http.MethodPost, "http://localhost/as", strings.NewReader(url.Values{
		"customer_id": {"C1"}, "symptom": {"막힘"},
	}.Encode()))
	wreq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	wreq.AddCookie(jwtCookieUser(t, admin))
	wreq.AddCookie(ck)
	e.ServeHTTP(write, wreq)
	if write.Code != http.StatusForbidden {
		t.Fatalf("쓰기 status=%d", write.Code)
	}
	var reason string
	if err := db.QueryRow(`SELECT reason FROM data_change_logs WHERE reason LIKE '시점 보기%' ORDER BY occurred_at DESC LIMIT 1`).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	clr := httptest.NewRecorder()
	creq := httptest.NewRequest(http.MethodPost, "http://localhost/view-as/clear", strings.NewReader(url.Values{"return": {"/"}}.Encode()))
	creq.Header.Set(echo.HeaderContentType, echo.MIMEApplicationForm)
	creq.AddCookie(jwtCookieUser(t, admin))
	creq.AddCookie(ck)
	e.ServeHTTP(clr, creq)
	if clr.Code != http.StatusSeeOther {
		t.Fatalf("clear status=%d", clr.Code)
	}
}

func TestSidebarBadgeCountsOnlyOwnUnseenNotices(t *testing.T) {
	e, db, choi := newAssignNoticeServer(t)
	day := time.Now().Format("2006-01-02")
	if _, err := db.Exec(`INSERT INTO work_tasks (task_id, work_type, title, work_date, due_date, status, assignee)
		VALUES ('T-nobody','admin','담당없음',?,?, 'waiting','')`, day, day); err != nil {
		t.Fatal(err)
	}
	admin, err := repository.NewUserRepo(db).GetByUsername("admin")
	if err != nil || admin == nil {
		t.Fatal(err)
	}
	page := doGetWith(t, e, "/work", jwtCookieUser(t, admin))
	if page.Code != http.StatusOK {
		t.Fatalf("status=%d", page.Code)
	}
	if strings.Contains(page.Body.String(), `bg-danger`) {
		t.Fatal("미배정 조직 건이 오늘 내 업무 뱃지에 올라갔다")
	}

	insertUnseenNotice(t, db, choi.UserID, "R2610-own", "본인 AS", time.Now())
	mine := doGetWith(t, e, "/work", jwtCookieUser(t, choi))
	if !strings.Contains(mine.Body.String(), "bg-danger") || !strings.Contains(mine.Body.String(), ">1</span>") {
		t.Fatal("본인 안 본 배정 뱃지가 없다")
	}
	admin2 := doGetWith(t, e, "/work", jwtCookieUser(t, admin))
	if strings.Contains(admin2.Body.String(), `bg-danger`) {
		t.Fatal("다른 사람 배정이 관리자 뱃지에 있다")
	}
}
