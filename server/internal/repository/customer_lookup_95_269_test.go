package repository

import (
	"fmt"
	"path/filepath"
	"testing"
)

// 95-269: include 로 선택값을 복원할 때 limit 이 작아도 그 고객이 응답에 들어간다(점검 수정 모달 고객명 소실).
func TestLookupIncludeFirst269(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "lk269.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for i := 0; i < 30; i++ {
		if _, err := db.Exec(`INSERT INTO customers(customer_id,org_name,official_name,is_active,org_id) VALUES(?,?,?,1,'O01')`,
			fmt.Sprintf("C%03d", i), fmt.Sprintf("가%02d기관", i), "x"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO customers(customer_id,org_name,official_name,is_active,org_id) VALUES('C-LAST','힣마지막기관','x',1,'O01')`); err != nil {
		t.Fatal(err)
	}
	r := NewCustomerRepo(db)
	opts, _, err := r.Lookup(CustomerQuery{Scope: ScopeSite, IncludeIDs: []string{"C-LAST"}, Limit: 8})
	if err != nil {
		t.Fatal(err)
	}
	if len(opts) != 8 || opts[0].ID != "C-LAST" {
		t.Fatalf("선택 고객이 맨 앞에 있어야 한다: %d건, 첫째=%v", len(opts), opts[0].ID)
	}
	// 검색어가 있을 때도 동일
	opts, _, _ = r.Lookup(CustomerQuery{Scope: ScopeSite, Q: "기관", IncludeIDs: []string{"C-LAST"}, Limit: 8})
	if len(opts) == 0 || opts[0].ID != "C-LAST" {
		t.Fatal("검색어가 있어도 선택 고객이 앞에 와야 한다")
	}
	// include 가 없으면 종전 이름순
	opts, _, _ = r.Lookup(CustomerQuery{Scope: ScopeSite, Limit: 8})
	if opts[0].ID != "C000" {
		t.Fatalf("include 없으면 이름순: %s", opts[0].ID)
	}
}
