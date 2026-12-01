package handler

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/appclock"
	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-258: 영업 사업 대상 사이트 — 고객 구분별 둘러보기·일괄 선택·100곳 제한 해제.

type browse258 struct {
	Total    int `json:"total"`
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
	Items    []struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		ParentName string `json:"parent_name"`
		Region     string `json:"region"`
		Industry   string `json:"industry"`
		Registered bool   `json:"registered"`
	} `json:"items"`
	Regions []struct {
		Sido    string `json:"sido"`
		Count   int    `json:"count"`
		Sigungu []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"sigungu"`
	} `json:"regions"`
	IDs []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"ids"`
}

func getBrowse258(t *testing.T, e *echo.Echo, q string) (int, browse258) {
	t.Helper()
	rec := doGet(t, e, "/sales/sites/browse?"+q)
	var out browse258
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("browse JSON: %v %s", err, rec.Body.String())
		}
	}
	return rec.Code, out
}

// seedCust258 (id, 이름, 업종, 시도, 시군구) 고객을 만든다.
func seedCust258(t *testing.T, db *sql.DB, rows [][5]string) {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if _, err := tx.Exec(`INSERT INTO customers (customer_id, org_name, official_name, is_active, org_id, industry, addr_sido, addr_sigungu)
			VALUES (?,?,?,1,'O01',?,?,?)`, r[0], r[1], r[1], r[2], r[3], r[4]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func bulkRows258(n int) [][5]string {
	out := make([][5]string, n)
	for i := range out {
		out[i] = [5]string{fmt.Sprintf("CB%05d", i), fmt.Sprintf("대량학교%05d", i), "학교", "충청남도", "홍성군"}
	}
	return out
}

func ids258(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("CB%05d", i)
	}
	return out
}

func idsOf(b browse258) map[string]bool {
	m := map[string]bool{}
	for _, it := range b.Items {
		m[it.ID] = true
	}
	return m
}

// ── 구분(업종) 필터 ──

func TestBrowseIndustryFilters258(t *testing.T) {
	e, db := newSalesServerDB(t)
	seedCust258(t, db, [][5]string{
		{"S1", "가학교", "학교", "충청남도", "홍성군"},
		{"S2", "나학교", "school", "충청남도", "예산군"},
		{"L1", "다도서관", "도서관", "충청남도", "홍성군"},
		{"LS", "라도서관학교", "도서관,학교", "세종특별자치시", ""},
		{"P1", "마공공", "공공기관", "충청남도", "홍성군"},
		{"P2", "바공공", "public", "서울특별시", "종로구"},
		{"V1", "사민간", "민간", "경기도", "수원시"},
		{"E1", "아업종없음", "", "", ""},
	})
	want := map[string][]string{
		"학교":   {"S1", "S2", "LS"},
		"도서관":  {"L1", "LS"},
		"공공기관": {"P1", "P2"},
		"민간":   {"V1", "E1"}, // 사업 사이트 후보와 같게 업종이 빈 고객도 민간 후보
	}
	for ind, ids := range want {
		code, b := getBrowse258(t, e, "industry="+url.QueryEscape(ind))
		if code != 200 || b.Total != len(ids) {
			t.Fatalf("%s: code=%d total=%d want %d", ind, code, b.Total, len(ids))
		}
		got := idsOf(b)
		for _, id := range ids {
			if !got[id] {
				t.Fatalf("%s 에 %s 가 없다: %v", ind, id, got)
			}
		}
	}
	// 구분이 없으면(전체) 검색어가 있어야 한다
	_, all := getBrowse258(t, e, "q="+url.QueryEscape("학교"))
	if all.Total < 3 {
		t.Fatalf("검색어만 %d", all.Total)
	}
	// 알 수 없는 구분은 거부
	if code, _ := getBrowse258(t, e, "industry="+url.QueryEscape("외계인")); code != http.StatusBadRequest {
		t.Fatalf("알 수 없는 구분 %d", code)
	}
}

func TestBrowseRegionsAndSearchCombos258(t *testing.T) {
	e, db := newSalesServerDB(t)
	seedCust258(t, db, [][5]string{
		{"A1", "홍성초", "학교", "충청남도", "홍성군"},
		{"A2", "홍성중", "학교", "충청남도", "홍성군"},
		{"A3", "예산초", "학교", "충청남도", "예산군"},
		{"A4", "세종초", "학교", "세종특별자치시", ""},
		{"A5", "지역없는학교", "학교", "", ""},
		{"B1", "홍성도서관", "도서관", "충청남도", "홍성군"},
	})
	_, b := getBrowse258(t, e, "industry="+url.QueryEscape("학교"))
	if b.Total != 5 {
		t.Fatalf("학교 5곳 %d", b.Total)
	}
	// 시도 목록은 구분 결과에 있는 것만, 건수 포함, 미지정은 맨 뒤
	if len(b.Regions) != 3 || b.Regions[0].Sido != "세종특별자치시" && b.Regions[0].Sido != "충청남도" || b.Regions[len(b.Regions)-1].Sido != repository.SidoNone {
		t.Fatalf("시도 목록 %+v", b.Regions)
	}
	cn := 0
	for _, r := range b.Regions {
		if r.Sido == "충청남도" {
			cn = r.Count
			if len(r.Sigungu) != 2 {
				t.Fatalf("충남 시군구 %+v", r.Sigungu)
			}
		}
	}
	if cn != 3 {
		t.Fatalf("학교 충남 %d", cn)
	}
	// 시도→시군구 연동
	_, s1 := getBrowse258(t, e, "industry="+url.QueryEscape("학교")+"&sido="+url.QueryEscape("충청남도"))
	_, s2 := getBrowse258(t, e, "industry="+url.QueryEscape("학교")+"&sido="+url.QueryEscape("충청남도")+"&sigungu="+url.QueryEscape("홍성군"))
	if s1.Total != 3 || s2.Total != 2 {
		t.Fatalf("시도 %d 시군구 %d", s1.Total, s2.Total)
	}
	_, none := getBrowse258(t, e, "industry="+url.QueryEscape("학교")+"&sido="+repository.SidoNone)
	if none.Total != 1 || none.Items[0].ID != "A5" {
		t.Fatalf("시도 미지정 %+v", none)
	}
	// 구분 없이 시도만으로도 목록이 나온다(검색어 없이)
	_, sidoOnly := getBrowse258(t, e, "sido="+url.QueryEscape("충청남도"))
	if sidoOnly.Total != 4 {
		t.Fatalf("시도만 %d", sidoOnly.Total)
	}
	// 구분 + 검색어 조합
	_, combo := getBrowse258(t, e, "industry="+url.QueryEscape("학교")+"&q="+url.QueryEscape("홍성"))
	if combo.Total != 2 {
		t.Fatalf("구분+검색어 %d", combo.Total)
	}
	// 구분·시도 없이 1글자 검색어는 목록을 내려주지 않는다
	_, short := getBrowse258(t, e, "q="+url.QueryEscape("홍"))
	if short.Total != 0 || len(short.Items) != 0 {
		t.Fatalf("1글자 검색 %d", short.Total)
	}
	// 정렬: 시도 → 시군구 → 이름 (지역 미지정은 뒤)
	_, ord := getBrowse258(t, e, "industry="+url.QueryEscape("학교"))
	got := []string{}
	for _, it := range ord.Items {
		got = append(got, it.ID)
	}
	if strings.Join(got, ",") != "A4,A3,A2,A1,A5" { // 세종 → 충남 예산 → 충남 홍성(중<초) → 지역 미지정
		t.Fatalf("정렬 %v", got)
	}
}

// ── 페이징 · ids_only ──

func TestBrowsePagingAndIDsOnly258(t *testing.T) {
	e, db := newSalesServerDB(t)
	seedCust258(t, db, bulkRows258(205))
	ind := "industry=" + url.QueryEscape("학교")
	_, p1 := getBrowse258(t, e, ind)
	if p1.Total != 205 || len(p1.Items) != 50 || p1.PageSize != 50 || p1.Page != 1 {
		t.Fatalf("1쪽 total=%d len=%d size=%d", p1.Total, len(p1.Items), p1.PageSize)
	}
	_, p5 := getBrowse258(t, e, ind+"&page=5")
	if len(p5.Items) != 5 {
		t.Fatalf("마지막 쪽 %d", len(p5.Items))
	}
	_, p6 := getBrowse258(t, e, ind+"&page=6")
	if p6.Total != 205 || len(p6.Items) != 0 {
		t.Fatalf("범위 밖 쪽 %d/%d", p6.Total, len(p6.Items))
	}
	_, big := getBrowse258(t, e, ind+"&page_size=999")
	if big.PageSize != 200 || len(big.Items) != 200 {
		t.Fatalf("page_size 상한 %d/%d", big.PageSize, len(big.Items))
	}
	// 쪽이 겹치지 않는다
	seen := map[string]bool{}
	for p := 1; p <= 5; p++ {
		_, b := getBrowse258(t, e, fmt.Sprintf("%s&page=%d", ind, p))
		for _, it := range b.Items {
			if seen[it.ID] {
				t.Fatalf("쪽 사이 중복 %s", it.ID)
			}
			seen[it.ID] = true
		}
	}
	if len(seen) != 205 {
		t.Fatalf("전체 쪽 합계 %d", len(seen))
	}
	// ids_only = 조회 건수, 이름 포함
	_, all := getBrowse258(t, e, ind+"&ids_only=1")
	if len(all.IDs) != 205 || all.IDs[0].Name == "" {
		t.Fatalf("ids_only %d", len(all.IDs))
	}
	// 이미 등록된 사이트 표시
	rec := doForm(t, e, "/sales", url.Values{"name": {"등록 표시"}, "sales_site_ids": {"CB00000,CB00001"}})
	sid := salesIDFromRedirect(t, rec.Header().Get("Location"))
	_, reg := getBrowse258(t, e, ind+"&exclude_sales_id="+sid)
	n := 0
	for _, it := range reg.Items {
		if it.Registered {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("등록됨 표시 %d", n)
	}
}

// ── 권한 · 위조 ──

func TestBrowsePermissionsAndForgery258(t *testing.T) {
	e, db := newSalesServerDB(t)
	seedCust258(t, db, bulkRows258(5))
	ro := &model.User{Username: "ro258", PasswordHash: HashPassword("pw"), FullName: "읽기전용", Role: model.RoleTech, IsActive: true, OrgID: "O01", ProfileDone: true, IsReadOnly: true}
	if err := repository.NewUserRepo(db).Create(ro); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/sales/sites/browse?industry="+url.QueryEscape("학교"), nil)
	req.AddCookie(jwtCookieVerified(t, ro))
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("읽기 전용 browse %d", rec.Code)
	}
	// 위조된·없는·비활성 고객 ID 는 사업에 담지 않는다
	if _, err := db.Exec(`UPDATE customers SET is_active=0 WHERE customer_id='CB00004'`); err != nil {
		t.Fatal(err)
	}
	r1 := doForm(t, e, "/sales", url.Values{"name": {"위조 시험"}, "sales_site_ids": {"CB00000,NO-SUCH-ID"}})
	sid := salesIDFromRedirect(t, r1.Header().Get("Location"))
	if !strings.Contains(r1.Header().Get("Location"), "site_warn") {
		t.Fatalf("없는 ID 안내 %s", r1.Header().Get("Location"))
	}
	r2 := doForm(t, e, "/sales/"+sid+"/sites", url.Values{"sales_site_ids": {"CB00001,CB00004"}}) // CB00004 비활성
	if !strings.Contains(r2.Header().Get("Location"), "site_warn") {
		t.Fatalf("비활성 ID 안내 %s", r2.Header().Get("Location"))
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM sales_project_sites WHERE sales_id=?`, sid).Scan(&n)
	if n != 0 {
		t.Fatalf("위조 요청으로 일부가 저장됐다 %d (전부 거부여야 한다)", n)
	}
}

// ── 100곳 초과 저장 · 시간 ──

func TestBulkAddOver100AndSkipDuplicates258(t *testing.T) {
	e, db := newSalesServerDB(t)
	seedCust258(t, db, bulkRows258(3000))
	count := func(sales string) int {
		var n int
		_ = db.QueryRow(`SELECT COUNT(*) FROM sales_project_sites WHERE sales_id=?`, sales).Scan(&n)
		return n
	}
	for _, n := range []int{150, 1000, 3000} {
		// 등록 폼(multipart)에 쉼표 필드 하나로 보낸다(반복 필드는 1,000개부터 해석 한도에 걸린다)
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("name", fmt.Sprintf("대량 사업 %d", n))
		_ = mw.WriteField("sales_site_ids", strings.Join(ids258(n), ","))
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "http://localhost/sales", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.AddCookie(jwtCookie(t))
		rec := httptest.NewRecorder()
		st := appclock.Now()
		e.ServeHTTP(rec, req)
		el := time.Since(st)
		loc := rec.Header().Get("Location")
		if rec.Code != http.StatusSeeOther || strings.Contains(loc, "site_warn") {
			t.Fatalf("%d곳 등록: %d %s", n, rec.Code, loc)
		}
		sid := salesIDFromRedirect(t, loc)
		if got := count(sid); got != n {
			t.Fatalf("%d곳 저장 건수 %d", n, got)
		}
		t.Logf("등록 폼 %d곳 저장 %v", n, el)
	}
	// 상세 「사이트 추가」: 이미 등록된 사이트는 건너뛰고 건수를 알려 준다
	rec := doForm(t, e, "/sales", url.Values{"name": {"추가 시험"}, "sales_site_ids": {strings.Join(ids258(1000), ",")}})
	sid := salesIDFromRedirect(t, rec.Header().Get("Location"))
	st := appclock.Now()
	r2 := doForm(t, e, "/sales/"+sid+"/sites", url.Values{"sales_site_ids": {strings.Join(ids258(3000), ",")}})
	el := time.Since(st)
	loc := r2.Header().Get("Location")
	if !strings.Contains(loc, "site_added=2000") || !strings.Contains(loc, "site_skipped=1000") || strings.Index(loc, "#") < strings.Index(loc, "site_skipped") {
		// 쿼리가 조각(#) 앞에 있어야 브라우저가 서버로 보낸다
		t.Fatalf("추가 안내 %s", loc)
	}
	if count(sid) != 3000 {
		t.Fatalf("3000곳 추가 뒤 건수 %d", count(sid))
	}
	t.Logf("상세 사이트 추가: 3000곳 중 2000곳 신규·1000곳 건너뜀 %v", el)
	if _, body := func() (int, string) {
		r := doGet(t, e, "/sales/"+sid+"?site_added=2000&site_skipped=1000")
		return r.Code, r.Body.String()
	}(); !strings.Contains(body, "사이트 2000곳을 추가했습니다") || !strings.Contains(body, "1000곳은 이미 등록되어") {
		t.Fatal("추가 결과 안내가 상세에 없다")
	}
	// 같은 요청을 다시 보내도 중복되지 않는다
	doForm(t, e, "/sales/"+sid+"/sites", url.Values{"sales_site_ids": {strings.Join(ids258(3000), ",")}})
	if count(sid) != 3000 {
		t.Fatalf("재전송 뒤 건수 %d", count(sid))
	}
	// 반복 필드와 쉼표 필드를 함께 보내도 합쳐서 한 번만 저장한다
	rec = doForm(t, e, "/sales", url.Values{"name": {"혼합"}, "sales_site_id": {"CB00000", "CB00001"}, "sales_site_ids": {"CB00001,CB00002"}})
	if got := count(salesIDFromRedirect(t, rec.Header().Get("Location"))); got != 3 {
		t.Fatalf("혼합 전송 %d", got)
	}
}

// ── 상세 카드: 쪽 나누기 · 필터 · 활동 폼 ──

func TestSalesDetailPagesBigSiteList258(t *testing.T) {
	e, db := newSalesServerDB(t)
	seedCust258(t, db, bulkRows258(130))
	rec := doForm(t, e, "/sales", url.Values{"name": {"큰 사업"}, "sales_site_ids": {strings.Join(ids258(130), ",")}})
	sid := salesIDFromRedirect(t, rec.Header().Get("Location"))
	body := doGet(t, e, "/sales/"+sid).Body.String()
	if strings.Count(body, "data-site-row") != 50 || !strings.Contains(body, "data-sites-pager") || !strings.Contains(body, "1 / 3 쪽") {
		t.Fatalf("1쪽 행=%d", strings.Count(body, "data-site-row"))
	}
	if progressOf236(t, body) != "0/130" {
		t.Fatalf("진행 %q", progressOf236(t, body))
	}
	if n := strings.Count(doGet(t, e, "/sales/"+sid+"?site_page=3").Body.String(), "data-site-row"); n != 30 {
		t.Fatalf("3쪽 행 %d", n)
	}
	if n := strings.Count(doGet(t, e, "/sales/"+sid+"?site_page=99").Body.String(), "data-site-row"); n != 30 {
		t.Fatalf("범위 밖 쪽은 마지막 쪽 %d", n)
	}
	// 검색·상태 필터
	if n := strings.Count(doGet(t, e, "/sales/"+sid+"?site_q="+url.QueryEscape("00007")).Body.String(), "data-site-row"); n != 1 {
		t.Fatalf("검색 %d", n)
	}
	doForm(t, e, "/sales/"+sid+"/activities", visitForm236("2026-08-10", "CB00003"))
	if n := strings.Count(doGet(t, e, "/sales/"+sid+"?site_status=visited").Body.String(), "data-site-row"); n != 1 {
		t.Fatalf("방문 완료 필터 %d", n)
	}
	// 100곳을 넘으면 활동 폼의 방문 사이트는 검색형이고, 사이트 검색 API 가 20건 이내로 답한다
	if !strings.Contains(body, `x-data="salesSiteFind(`) || strings.Contains(body, `<option value="CB00001">`) {
		t.Fatal("사이트 130곳인데 활동 폼이 option 목록이다")
	}
	rr := doGet(t, e, "/sales/"+sid+"/sites/find?q="+url.QueryEscape("대량학교0001"))
	var hits []map[string]interface{}
	if err := json.Unmarshal(rr.Body.Bytes(), &hits); err != nil || len(hits) == 0 || len(hits) > 20 {
		t.Fatalf("사이트 검색 %v %s", err, rr.Body.String())
	}
	rr = doGet(t, e, "/sales/"+sid+"/sites/find?id=CB00003")
	if !strings.Contains(rr.Body.String(), "대량학교00003") {
		t.Fatalf("id 조회 %s", rr.Body.String())
	}
	// 100곳 이하면 종전처럼 select
	small := doForm(t, e, "/sales", url.Values{"name": {"작은 사업"}, "sales_site_ids": {"CB00000,CB00001"}})
	sb := doGet(t, e, "/sales/"+salesIDFromRedirect(t, small.Header().Get("Location"))).Body.String()
	if strings.Contains(sb, `x-data="salesSiteFind(`) || !strings.Contains(sb, `<option value="CB00001">`) {
		i := strings.Index(sb, "data-activity-site")
		t.Fatalf("사이트가 적으면 select 여야 한다 (activity-site idx=%d) %q", i, sb[max(0, i):min(len(sb), i+700)])
	}
}

// ── 3,000곳 사업: 상세·목록·집계 시간, 마이그레이션 132 인덱스 ──

func TestBigSalesProjectPerformanceAndIndex258(t *testing.T) {
	e, db := newSalesServerDB(t)
	seedCust258(t, db, bulkRows258(3000))
	var idx int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='ix_sa_site'`).Scan(&idx); err != nil || idx != 1 {
		t.Fatalf("ix_sa_site 인덱스 %d err=%v", idx, err)
	}
	rec := doForm(t, e, "/sales", url.Values{"name": {"3천곳"}, "sales_site_ids": {strings.Join(ids258(3000), ",")}})
	sid := salesIDFromRedirect(t, rec.Header().Get("Location"))
	st0 := appclock.Now()
	beforeBody := doGet(t, e, "/sales/"+sid).Body.String()
	t.Logf("상세 렌더(활동 없음) 3000곳 %v, HTML %d바이트, 행 %d", time.Since(st0), len(beforeBody), strings.Count(beforeBody, "data-site-row"))
	if len(beforeBody) > 400_000 || strings.Count(beforeBody, "data-site-row") != 50 {
		t.Fatalf("상세가 한 쪽만 그리지 않는다 bytes=%d rows=%d", len(beforeBody), strings.Count(beforeBody, "data-site-row"))
	}
	tx, _ := db.Begin()
	for i := 0; i < 1000; i++ {
		_, _ = tx.Exec(`INSERT INTO sales_activities(activity_id,sales_id,activity_date,activity_type,activity_method,title,site_customer_id) VALUES (?,?,'2026-12-01','other','visit','방문',?)`, fmt.Sprintf("SA-P%d", i), sid, fmt.Sprintf("CB%05d", i))
	}
	_ = tx.Commit()
	rows, err := db.Query(`EXPLAIN QUERY PLAN SELECT COUNT(*) FROM sales_activities a WHERE a.sales_id=? AND a.site_customer_id=? AND a.activity_method='visit'`, sid, "CB00001")
	if err != nil {
		t.Fatal(err)
	}
	plan := ""
	for rows.Next() {
		var a, b, c int
		var d string
		_ = rows.Scan(&a, &b, &c, &d)
		plan += d + ";"
	}
	rows.Close()
	if !strings.Contains(plan, "ix_sa_site") {
		t.Fatalf("집계 쿼리가 인덱스를 쓰지 않는다: %s", plan)
	}
	repo := repository.NewSalesRepo(db)
	st := appclock.Now()
	pm := repo.SalesSiteProgressMap([]string{sid})
	el := time.Since(st)
	t.Logf("SalesSiteProgressMap 3000곳·방문 1000건 %v → %+v", el, pm[sid])
	if pm[sid].Total != 3000 || pm[sid].Done != 1000 {
		t.Fatalf("진행 %+v", pm[sid])
	}
	if el > 300*time.Millisecond {
		t.Fatalf("집계가 느리다 %v", el)
	}
	st = appclock.Now()
	body := doGet(t, e, "/sales/"+sid).Body.String()
	t.Logf("상세 렌더 3000곳+방문 활동 1000건 %v, HTML %d바이트, 사이트 행 %d", time.Since(st), len(body), strings.Count(body, "data-site-row"))
	if strings.Count(body, "data-site-row") != 50 {
		t.Fatalf("사이트 행 %d", strings.Count(body, "data-site-row"))
	}
	st = appclock.Now()
	doGet(t, e, "/sales?display=list")
	t.Logf("목록 렌더 %v", time.Since(st))
}

// ── 회귀: 사이트 없는 등록 · 옛 반복 필드 · 기존 검색 API ──

func TestBulkRegression258(t *testing.T) {
	e, db := newSalesServerDB(t)
	seedCust258(t, db, bulkRows258(3))
	rec := doForm(t, e, "/sales", url.Values{"name": {"사이트 없이"}})
	if rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "site_") {
		t.Fatalf("사이트 없는 등록 %d %s", rec.Code, rec.Header().Get("Location"))
	}
	// 기존 이름 검색 API 유지
	if rr := doGet(t, e, "/sales/sites/search?q="+url.QueryEscape("대량학교")); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "대량학교00000") {
		t.Fatalf("기존 /sales/sites/search %d", rr.Code)
	}
	// 화면 문구에서 100곳 제한이 사라졌다
	if b := doGet(t, e, "/sales/new").Body.String(); strings.Contains(b, "최대 100곳") {
		t.Fatal("등록 화면에 100곳 문구가 남았다")
	}
	sid := salesIDFromRedirect(t, doForm(t, e, "/sales", url.Values{"name": {"문구"}, "sales_site_ids": {"CB00000"}}).Header().Get("Location"))
	if b := doGet(t, e, "/sales/"+sid).Body.String(); strings.Contains(b, "최대 100곳") {
		t.Fatal("상세 화면에 100곳 문구가 남았다")
	}
}

// ── 브라우저: 필터 · 결과 · 대량 선택 요약 (1280 / 390) ──

func TestBulkPickerBrowser258(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, db := newSalesServerDB(t)
	rows := bulkRows258(260)
	for i := 0; i < 40; i++ {
		rows = append(rows, [5]string{fmt.Sprintf("CL%05d", i), fmt.Sprintf("대량도서관%05d", i), "도서관", "충청남도", "예산군"})
	}
	for i := 0; i < 30; i++ { // 등록 뒤 「사이트 추가」 시험용(아직 사업에 없는 공공기관)
		rows = append(rows, [5]string{fmt.Sprintf("CP%05d", i), fmt.Sprintf("대량공공%05d", i), "공공기관", "세종특별자치시", ""})
	}
	seedCust258(t, db, rows)
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-258"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_258_bulk_picker_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL, "AUTH_COOKIE="+jwtCookie(t).Value, "SCREENSHOT_DIR="+shot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
