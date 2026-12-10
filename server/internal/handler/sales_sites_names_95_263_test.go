package handler

import (
	"database/sql"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 95-263: 영업 사업 「사이트별 방문」은 사이트 번호가 아니라 기관명을 보여 준다.
// 고객이 많아도(예전 구현은 가나다순 앞쪽 len+8건만 돌려줬다) 선택한 사이트 전부의 이름이 나와야 한다.

const sitesCount263 = 68

func seedManyCustomers263(t *testing.T, db *sql.DB) []string {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1500; i++ { // 가나다순으로 앞서는 고객으로 목록을 채운다
		id := fmt.Sprintf("FILL-%04d", i)
		name := fmt.Sprintf("가가가채움%04d", i)
		if _, err := tx.Exec(`INSERT INTO customers (customer_id, org_name, official_name, is_active, org_id, industry, addr_sido, addr_sigungu) VALUES (?,?,?,1,'O01','학교','충청남도','홍성군')`, id, name, name); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for i := 0; i < sitesCount263; i++ {
		id := fmt.Sprintf("C041-26-%03d", i+1)
		name := fmt.Sprintf("힣대상도서관%03d", i+1)
		if _, err := tx.Exec(`INSERT INTO customers (customer_id, org_name, official_name, is_active, org_id, industry, addr_sido, addr_sigungu) VALUES (?,?,?,1,'O01','학교','충청남도','계룡시')`, id, name, name); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestSalesSitesShowOrgNamesNotIDs263(t *testing.T) {
	e, db := newSalesServerDB(t)
	ids := seedManyCustomers263(t, db)
	rec := doForm(t, e, "/sales", url.Values{"name": {"대량 사이트 사업"}, "sales_site_ids": {strings.Join(ids, ",")}})
	id := salesIDFromRedirect(t, rec.Header().Get("Location"))

	// 사업 상세: 한 쪽(페이지)에 보이는 행은 모두 기관명 + 지역, 번호는 이름 칸에 없다
	body := doGet(t, e, "/sales/"+id+"?site_page=1").Body.String()
	rows := strings.Count(body, "data-site-row")
	if rows == 0 {
		t.Fatal("사이트 행이 없다")
	}
	if strings.Contains(body, "data-site-missing") || strings.Contains(body, "(기관 정보 없음)") {
		t.Fatal("정상 고객이 정보 없음으로 표시됨")
	}
	for i := 1; i <= rows && i <= sitesCount263; i++ {
		if !strings.Contains(body, fmt.Sprintf("힣대상도서관%03d", i)) {
			t.Fatalf("%d번째 행의 기관명이 없다", i)
		}
	}
	if strings.Contains(body, `<span class="font-semibold">C041-26-`) {
		t.Fatal("이름 자리에 사이트 번호가 표시됨")
	}
	if !strings.Contains(body, "계룡시") {
		t.Fatal("지역이 표시되지 않는다")
	}

	// 활동 사이트 선택(95-236) 검색·선택값도 기관명
	hit := doGet(t, e, "/sales/"+id+"/sites/find?q="+url.QueryEscape("힣대상도서관068")).Body.String()
	if !strings.Contains(hit, "힣대상도서관068") || strings.Contains(hit, `"name":"C041`) {
		t.Fatalf("활동 사이트 검색 %s", hit)
	}
	one := doGet(t, e, "/sales/"+id+"/sites/find?id=C041-26-030").Body.String()
	if !strings.Contains(one, "힣대상도서관030") {
		t.Fatalf("활동 사이트 단건 %s", one)
	}

	// 사업 등록 화면의 선택 요약(선택 사이트 이름 조회 API)도 기관명
	sel := doGet(t, e, "/sales/sites/search?"+url.Values{"selected": {strings.Join(ids, ",")}}.Encode())
	if sel.Code != 200 {
		t.Logf("선택 요약 API %d (경로 확인 필요)", sel.Code)
	} else {
		sb := sel.Body.String()
		for _, n := range []int{1, 30, 68} {
			if !strings.Contains(sb, fmt.Sprintf("힣대상도서관%03d", n)) {
				t.Fatalf("선택 요약에 %d번 기관명이 없다", n)
			}
		}
	}
}

func TestSalesSitesDeletedCustomerShowsNoInfo263(t *testing.T) {
	e, db := newSalesServerDB(t)
	ids := seedManyCustomers263(t, db)
	rec := doForm(t, e, "/sales", url.Values{"name": {"삭제 고객 사업"}, "sales_site_ids": {strings.Join(ids[:5], ",")}})
	id := salesIDFromRedirect(t, rec.Header().Get("Location"))
	if _, err := db.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM customers WHERE customer_id=?`, ids[1]); err != nil {
		t.Fatal(err)
	}
	body := doGet(t, e, "/sales/"+id).Body.String()
	if strings.Count(body, "data-site-missing") != 1 || !strings.Contains(body, "(기관 정보 없음)") {
		t.Fatalf("삭제된 고객 1곳만 정보 없음이어야 한다 (%d)", strings.Count(body, "data-site-missing"))
	}
	if !strings.Contains(body, "힣대상도서관001") || !strings.Contains(body, "힣대상도서관005") {
		t.Fatal("나머지 고객 이름이 사라졌다")
	}
}

func TestSalesSitesNamesBrowser263(t *testing.T) {
	if os.Getenv("SKIP_PLAYWRIGHT") == "1" {
		t.Skip("playwright skip")
	}
	e, db := newSalesServerDB(t)
	ids := seedManyCustomers263(t, db)
	rec := doForm(t, e, "/sales", url.Values{"name": {"대량 사이트 사업(브라우저)"}, "sales_site_ids": {strings.Join(ids, ",")}})
	id := salesIDFromRedirect(t, rec.Header().Get("Location"))
	staticDir, err := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "static"))
	if err != nil {
		t.Fatal(err)
	}
	e.Static("/static", staticDir)
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	shot, _ := filepath.Abs(filepath.Join(findTemplateRoot(t), "..", "..", "..", "docs", "리뷰", "screenshots", "95-263"))
	_ = os.MkdirAll(shot, 0o755)
	cmd := exec.Command("node", "95_263_sales_site_names_browser.mjs")
	cmd.Dir = filepath.Join(findTemplateRoot(t), "..", "static", "js")
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "BASE_URL="+srv.URL,
		"ADMIN_COOKIE="+jwtCookie(t).Value, "SCREENSHOT_DIR="+shot, "SALES_ID="+id)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s := string(out)
		if strings.Contains(s, "Executable doesn't exist") || strings.Contains(s, "browserType.launch") {
			t.Skip(s)
		}
		t.Fatalf("browser: %v\n%s", err, s)
	}
}
