package repository

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"customer-support/internal/model"
)

// 95-263: 선택한 ID만 정확히 조회하는 경로(LookupByIDs / OnlyIDs).
// 고객이 수만 건이어도 요청한 ID 전부가 이름과 함께 돌아와야 한다.

const bigCustomerCount263 = 20000

// setupBigLookup263 고객 2만 건(가나다순으로 앞서는 「가」 이름 다수)과 선택 대상 고객을 만든다.
// 선택 대상 이름은 「힣」으로 시작해 가나다순 맨 뒤에 놓인다 — 예전 구현(IncludeIDs+Limit)이 놓치던 위치다.
func setupBigLookup263(t *testing.T, targets int) (*sql.DB, *CustomerRepo, []string) {
	t.Helper()
	db, err := InitDB(filepath.Join(t.TempDir(), "ids263.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	ins, err := tx.Prepare(`INSERT INTO customers (customer_id, org_name, official_name, is_active, org_id, has_parent, party_kind, addr_sido, addr_sigungu)
		VALUES (?,?,?,?,'O01',0,?,'충청남도','홍성군')`)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < bigCustomerCount263; i++ {
		name := fmt.Sprintf("가나다기관%05d", i)
		if _, err := ins.Exec(fmt.Sprintf("BIG-%05d", i), name, name, 1, "customer"); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for i := 0; i < targets; i++ {
		id := fmt.Sprintf("SEL-%05d", i)
		name := fmt.Sprintf("힣대상기관%05d", i)
		active, kind := 1, "customer"
		switch i % 5 { // 비활성·가고객·협력사·공급사도 섞는다
		case 1:
			active = 0
		case 3:
			kind = "partner"
		case 4:
			kind = "vendor"
		}
		if _, err := ins.Exec(id, name, name, active, kind); err != nil {
			t.Fatal(err)
		}
		if i%5 == 2 {
			if _, err := tx.Exec(`UPDATE customers SET is_provisional=1 WHERE customer_id=?`, id); err != nil {
				t.Fatal(err)
			}
		}
		ids = append(ids, id)
	}
	ins.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return db, NewCustomerRepo(db), ids
}

func TestLookupByIDsReturnsEverySelectedID263(t *testing.T) {
	_, repo, all := setupBigLookup263(t, 3000)
	for _, n := range []int{1, 3, 68, 499, 500, 501, 600, 3000} {
		ids := all[:n]
		got, err := repo.LookupByIDs(ids)
		if err != nil {
			t.Fatalf("n=%d: %v", n, err)
		}
		if len(got) != n {
			t.Fatalf("n=%d: %d건만 돌아왔다", n, len(got))
		}
		for i, id := range ids {
			o, ok := got[id]
			if !ok || o.Name != fmt.Sprintf("힣대상기관%05d", i) {
				t.Fatalf("n=%d: %s 이름 누락 %+v", n, id, o)
			}
		}
	}
}

func TestLookupByIDsIncludesInactiveProvisionalAndPartyKinds263(t *testing.T) {
	_, repo, all := setupBigLookup263(t, 10)
	got, err := repo.LookupByIDs(all)
	if err != nil {
		t.Fatal(err)
	}
	if !got["SEL-00001"].Inactive {
		t.Fatalf("비활성 고객이 빠졌거나 표시가 없다 %+v", got["SEL-00001"])
	}
	if !got["SEL-00002"].Provisional {
		t.Fatalf("가고객이 빠졌다 %+v", got["SEL-00002"])
	}
	if got["SEL-00003"].PartyKind != "partner" || got["SEL-00004"].PartyKind != "vendor" {
		t.Fatalf("partner/vendor 가 빠졌다 %+v %+v", got["SEL-00003"], got["SEL-00004"])
	}
}

func TestLookupByIDsMissingIDsAreSkippedWithoutError263(t *testing.T) {
	_, repo, all := setupBigLookup263(t, 5)
	ids := append([]string{"NOPE-1", " ", "NOPE-2"}, all...)
	ids = append(ids, all[0]) // 중복
	got, err := repo.LookupByIDs(ids)
	if err != nil {
		t.Fatalf("없는 ID 때문에 오류: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("있는 5곳만 돌아와야 한다: %d", len(got))
	}
	if _, ok := got["NOPE-1"]; ok {
		t.Fatal("없는 ID가 결과에 있다")
	}
	empty, err := repo.LookupByIDs(nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("빈 입력: %v %v", empty, err)
	}
}

// Lookup 의 IncludeIDs 의미(활성 전체 + 선택 ID)는 바뀌지 않는다.
func TestLookupIncludeIDsMeaningUnchanged263(t *testing.T) {
	_, repo, _ := setupBigLookup263(t, 10)
	opts, total, err := repo.Lookup(CustomerQuery{Scope: ScopeSite, IncludeIDs: []string{"SEL-00001"}, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if total < bigCustomerCount263 || len(opts) != 5 {
		t.Fatalf("IncludeIDs 는 활성 전체에 선택 ID를 덧붙인다: total=%d len=%d", total, len(opts))
	}
	opts, _, _ = repo.Lookup(CustomerQuery{Scope: ScopeSite, IncludeIDs: []string{"SEL-00001"}, Q: "힣대상기관00001"})
	found := false
	for _, o := range opts {
		if o.ID == "SEL-00001" && o.Inactive {
			found = true
		}
	}
	if !found {
		t.Fatalf("비활성 선택값이 콤보에 보이지 않는다 %+v", opts)
	}
}

func setupSalesWithSites263(t *testing.T, targets int) (*SalesRepo, string, []string) {
	t.Helper()
	db, crepo, ids := setupBigLookup263(t, targets)
	_ = crepo
	// 영업 사업에 담을 수 있는 대상은 활성 customer 만 — 협력사·비활성은 직접 INSERT 로 넣는다(옛 데이터 상황).
	sales := NewSalesRepo(db)
	p := &model.SalesProject{OrgID: model.OrgIDLibrary, Name: "대량 사이트 사업", IsTentativeName: true}
	if err := sales.Create(p); err != nil {
		t.Fatal(err)
	}
	tx, _ := db.Begin()
	for i, id := range ids {
		if _, err := tx.Exec(`INSERT INTO sales_project_sites (sales_id, customer_id, sort_order, created_at) VALUES (?,?,?,'2026-12-10 09:00:00')`,
			p.SalesID, id, i+1); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return sales, p.SalesID, ids
}

func TestListSalesSitesShowsOrgNameFor68And3000263(t *testing.T) {
	for _, n := range []int{68, 3000} {
		sales, id, ids := setupSalesWithSites263(t, n)
		list, err := sales.ListSalesSites(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != n {
			t.Fatalf("n=%d: 목록 %d건", n, len(list))
		}
		for i, s := range list {
			want := fmt.Sprintf("힣대상기관%05d", i)
			if s.Name != want {
				t.Fatalf("n=%d: %s 이름이 %q (기대 %q)", n, ids[i], s.Name, want)
			}
			if s.NameMissing {
				t.Fatalf("n=%d: %s 가 정보 없음으로 표시됨", n, ids[i])
			}
		}
	}
}

func TestListSalesSitesDeletedCustomerShowsNoInfoLabel263(t *testing.T) {
	sales, id, ids := setupSalesWithSites263(t, 6)
	if _, err := sales.db.Exec(`DELETE FROM customers WHERE customer_id=?`, ids[2]); err != nil {
		t.Fatal(err)
	}
	list, err := sales.ListSalesSites(id)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range list {
		if i == 2 {
			if !s.NameMissing || !strings.Contains(s.Name, "기관 정보 없음") || s.Name == ids[2] {
				t.Fatalf("삭제된 고객 표시 %+v", s)
			}
			continue
		}
		if s.NameMissing || strings.Contains(s.Name, "기관 정보 없음") || s.Name == s.CustomerID {
			t.Fatalf("정상 고객이 번호/없음으로 표시됨 %+v", s)
		}
	}
}

// 업무 등록·상세의 선택 사이트 칩(SearchWorkTaskCustomers)도 선택한 전부의 이름을 돌려준다.
func TestSearchWorkTaskCustomersSelectedAllNamed263(t *testing.T) {
	db, _, all := setupBigLookup263(t, 68)
	wb := NewWBRepo(db)
	got, err := wb.SearchWorkTaskCustomers("", "", all, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 68 {
		t.Fatalf("선택 사이트 68곳 중 %d곳만 돌아왔다", len(got))
	}
	for i, s := range got {
		if s.SiteName != fmt.Sprintf("힣대상기관%05d", i) {
			t.Fatalf("%d번째 이름 %q", i, s.SiteName)
		}
	}
}
