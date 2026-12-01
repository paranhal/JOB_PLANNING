package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"customer-support/internal/model"
)

// 95-235: 승인·취소 근태허가원 HWPX 보관 — 다운로드·권한·문서함·재생성·백필.

func newEnv235(t *testing.T) env234 {
	v := newEnv234(t)
	v.h.Leave.svc.DocDir = t.TempDir()
	return v
}

func (v env234) rawGet(t *testing.T, u *model.User, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(jwtCookieUserClaims(t, u))
	v.e.ServeHTTP(rec, req)
	return rec
}

func TestDownloadStoredVsLive235(t *testing.T) {
	v := newEnv235(t)
	id := v.approvedDoc(t, "2026-12-14")
	// 아직 보관 전 → 이전처럼 즉시 생성
	rec := v.rawGet(t, v.staff, "/leaves/"+id+"/hwpx")
	if rec.Code != http.StatusOK || rec.Header().Get("X-Leave-Doc") != "live" {
		t.Fatalf("보관 전 다운로드 %d %q", rec.Code, rec.Header().Get("X-Leave-Doc"))
	}
	// 보관 후 → 보관본
	v.h.Leave.svc.RunPendingDocs(10)
	rec = v.rawGet(t, v.staff, "/leaves/"+id+"/hwpx")
	if rec.Code != http.StatusOK || rec.Header().Get("X-Leave-Doc") != "stored" || !strings.HasPrefix(rec.Body.String(), "PK") {
		t.Fatalf("보관 후 다운로드 %d %q", rec.Code, rec.Header().Get("X-Leave-Doc"))
	}
	// 취소본은 취소 전에는 없다
	if rec := v.rawGet(t, v.staff, "/leaves/"+id+"/hwpx?kind=cancelled"); rec.Code != http.StatusNotFound {
		t.Fatalf("취소 전 취소본 %d", rec.Code)
	}
	v.post(t, v.head, "/leaves/"+id+"/admin-cancel", url.Values{"cancel_reason": {"관리자 직접 취소 사유"}, "confirm_past": {"1"}})
	v.h.Leave.svc.RunPendingDocs(10)
	rec = v.rawGet(t, v.staff, "/leaves/"+id+"/hwpx?kind=cancelled")
	if rec.Code != http.StatusOK || rec.Header().Get("X-Leave-Doc") != "stored" {
		t.Fatalf("취소본 다운로드 %d", rec.Code)
	}
	if rec := v.rawGet(t, v.staff, "/leaves/"+id+"/hwpx"); rec.Code != http.StatusOK || rec.Header().Get("X-Leave-Doc") != "stored" {
		t.Fatalf("취소 후에도 승인본이 남아 있어야 한다 %d", rec.Code)
	}
}

func TestDownloadPermissions235(t *testing.T) {
	v := newEnv235(t)
	id := v.approvedDoc(t, "2026-12-15")
	v.h.Leave.svc.RunPendingDocs(10)
	other := v.mkUser(t, "adm_o02b", model.RoleOrgAdmin, "O02")
	peer := v.mkUser(t, "peer235", model.RoleTech, "O01")
	vs := v.mkUser(t, "vs235", model.RoleVisionAdmin, "O01")
	for _, tc := range []struct {
		u    *model.User
		want int
	}{{v.staff, 200}, {v.head, 200}, {vs, 200}, {other, 403}, {peer, 403}} {
		if rec := v.rawGet(t, tc.u, "/leaves/"+id+"/hwpx"); rec.Code != tc.want {
			t.Fatalf("%s 다운로드 %d want %d", tc.u.Username, rec.Code, tc.want)
		}
	}
	var hr string
	_ = v.h.Leave.svc.DB.QueryRow(`SELECT org_id FROM orgs WHERE org_name LIKE '%경영지원%' ORDER BY org_id LIMIT 1`).Scan(&hr)
	if hr != "" {
		hrAdmin := v.mkUser(t, "adm_hr235", model.RoleOrgAdmin, hr)
		if rec := v.rawGet(t, hrAdmin, "/leaves/"+id+"/hwpx"); rec.Code != 200 {
			t.Fatalf("경영지원팀 관리자 %d", rec.Code)
		}
	}
}

func TestStoredDocNotUnderStaticUploads235(t *testing.T) {
	v := newEnv234(t)
	dir := filepath.ToSlash(v.h.Leave.svc.DocDir)
	if strings.Contains(dir, "uploads") {
		t.Fatalf("보관 폴더가 정적 공개 경로(uploads) 아래에 있다: %s", dir)
	}
	if !strings.HasSuffix(dir, "leave_docs") {
		t.Fatalf("보관 폴더 %s", dir)
	}
}

func TestApprovedBoxScopesAndFilters235(t *testing.T) {
	v := newEnv235(t)
	id := v.approvedDoc(t, "2026-12-16")
	v.h.Leave.svc.RunPendingDocs(10)
	other := v.mkUser(t, "adm_o02c", model.RoleOrgAdmin, "O02")
	peer := v.mkUser(t, "peer235b", model.RoleTech, "O01")
	vs := v.mkUser(t, "vs235b", model.RoleVisionAdmin, "O01")
	rowsOf := func(u *model.User, q string) int {
		code, body := v.get(t, u, "/leaves/approved"+q)
		if code != 200 {
			t.Fatalf("%s 문서함 %d", u.Username, code)
		}
		return strings.Count(body, "data-doc-row")
	}
	if n := rowsOf(v.staff, ""); n != 1 {
		t.Fatalf("본인 %d", n)
	}
	if n := rowsOf(v.head, ""); n != 1 {
		t.Fatalf("조직관리자 %d", n)
	}
	if n := rowsOf(vs, ""); n != 1 {
		t.Fatalf("vsadmin %d", n)
	}
	if n := rowsOf(other, ""); n != 0 {
		t.Fatalf("타 조직 관리자 %d", n)
	}
	if n := rowsOf(peer, ""); n != 0 {
		t.Fatalf("같은 조직 일반 직원은 남의 문서를 못 본다 %d", n)
	}
	if n := rowsOf(v.staff, "?kind=cancelled"); n != 0 {
		t.Fatalf("종류 필터 %d", n)
	}
	if n := rowsOf(v.staff, "?q="+url.QueryEscape("LR-없는문서")); n != 0 {
		t.Fatalf("검색 필터 %d", n)
	}
	if n := rowsOf(v.staff, "?from=2027-01-01"); n != 0 {
		t.Fatalf("기간 필터 %d", n)
	}
	if n := rowsOf(v.staff, "?status=ok&from=2026-12-01&to=2026-12-31"); n != 1 {
		t.Fatalf("상태·기간 필터 %d", n)
	}
	_, body := v.get(t, v.staff, "/leaves/approved")
	if !strings.Contains(body, "/leaves/"+id+"/hwpx?kind=approved") {
		t.Fatal("받기 링크가 없다")
	}
	// 내 휴가 화면에서 문서함으로 이동할 수 있다
	if _, body := v.get(t, v.staff, "/leaves"); !strings.Contains(body, "data-approved-box-link") {
		t.Fatal("내 휴가에 문서함 링크가 없다")
	}
}

func TestRegenerateFailedDocPermissions235(t *testing.T) {
	v := newEnv235(t)
	blocker := filepath.Join(t.TempDir(), "blocker")
	_ = os.WriteFile(blocker, []byte("x"), 0o600)
	good := v.h.Leave.svc.DocDir
	v.h.Leave.svc.DocDir = blocker
	id := v.approvedDoc(t, "2026-12-17")
	for i := 0; i < 3; i++ {
		v.h.Leave.svc.RunPendingDocs(10)
	}
	if d, _ := v.h.Leave.svc.Doc(id, "approved"); d == nil || d.Status != "failed" {
		t.Fatalf("실패 상태 %+v", d)
	}
	_, body := v.get(t, v.head, "/leaves/approved")
	if !strings.Contains(body, "data-doc-regen") || !strings.Contains(body, "실패") {
		t.Fatal("실패 건에 다시 만들기 버튼이 없다")
	}
	if _, body := v.get(t, v.staff, "/leaves/approved"); strings.Contains(body, "data-doc-regen") {
		t.Fatal("일반 직원에게 다시 만들기 버튼이 보인다")
	}
	form := url.Values{"kind": {"approved"}}
	if rec := v.post(t, v.staff, "/leaves/"+id+"/docs/regenerate", form); rec.Code != http.StatusForbidden {
		t.Fatalf("직원 재생성 %d", rec.Code)
	}
	other := v.mkUser(t, "adm_o02d", model.RoleOrgAdmin, "O02")
	if rec := v.post(t, other, "/leaves/"+id+"/docs/regenerate", form); rec.Code != http.StatusForbidden {
		t.Fatalf("타 조직 재생성 %d", rec.Code)
	}
	v.h.Leave.svc.DocDir = good
	if rec := v.post(t, v.head, "/leaves/"+id+"/docs/regenerate", form); rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("재생성 %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if d, _ := v.h.Leave.svc.Doc(id, "approved"); d.Status != "ok" {
		t.Fatalf("재생성 후 %+v", d)
	}
}

func TestBackfillPreviewThenApply235(t *testing.T) {
	v := newEnv235(t)
	id := v.approvedDoc(t, "2026-12-18")
	// 기능 도입 전 문서처럼 보관 기록이 없는 상태로 만든다
	_, _ = v.h.Leave.svc.DB.Exec(`DELETE FROM leave_documents`)
	vs := v.mkUser(t, "vs235c", model.RoleVisionAdmin, "O01")
	if rec := v.rawGet(t, v.head, "/leaves/approved/backfill"); rec.Code != http.StatusForbidden {
		t.Fatalf("조직관리자 백필 미리보기 %d", rec.Code)
	}
	if rec := v.post(t, v.head, "/leaves/approved/backfill", url.Values{"confirm": {"1"}}); rec.Code != http.StatusForbidden {
		t.Fatalf("조직관리자 백필 적용 %d", rec.Code)
	}
	code, body := v.get(t, vs, "/leaves/approved/backfill")
	if code != 200 || !strings.Contains(body, `data-backfill-count>1<`) || !strings.Contains(body, "현재 서명") {
		t.Fatalf("미리보기 %d", code)
	}
	// 미리보기만으로는 아무것도 만들어지지 않는다
	var n int
	_ = v.h.Leave.svc.DB.QueryRow(`SELECT COUNT(*) FROM leave_documents`).Scan(&n)
	if n != 0 {
		t.Fatalf("미리보기가 데이터를 만들었다 %d", n)
	}
	// 확인 체크 없이는 적용되지 않는다
	if rec := v.post(t, vs, "/leaves/approved/backfill", url.Values{}); !strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("확인 없이 적용 %s", rec.Header().Get("Location"))
	}
	if rec := v.post(t, vs, "/leaves/approved/backfill", url.Values{"confirm": {"1"}}); rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("적용 %d %s", rec.Code, rec.Header().Get("Location"))
	}
	v.h.Leave.svc.RunPendingDocs(10)
	if d, _ := v.h.Leave.svc.Doc(id, "approved"); d == nil || d.Status != "ok" {
		t.Fatalf("백필 결과 %+v", d)
	}
	// 두 번 적용해도 중복되지 않는다
	v.post(t, vs, "/leaves/approved/backfill", url.Values{"confirm": {"1"}})
	_ = v.h.Leave.svc.DB.QueryRow(`SELECT COUNT(*) FROM leave_documents`).Scan(&n)
	if n != 1 {
		t.Fatalf("중복 등록 %d", n)
	}
}
