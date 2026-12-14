package repository

import (
	"path/filepath"
	"testing"

	"customer-support/internal/model"
)

// 3단계: 영업 파이프라인 검색이 담당자·사이트까지 찾는다.
func TestSalesListFilterSearchOwnerSite267(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "ss.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	srepo := NewSalesRepo(db)
	ex := func(q string, a ...interface{}) {
		t.Helper()
		if _, err := db.Exec(q, a...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	ex(`INSERT INTO users(user_id,username,password_hash,full_name,role,is_active,org_id) VALUES('U-K','k1','x','김영업','tech',1,'O01')`)
	ex(`INSERT INTO customers(customer_id,org_name,official_name,is_active,org_id) VALUES('C-S1','제민초등학교','제민초등학교',1,'O01'),('C-S2','제외초등학교','제외초등학교',1,'O01')`)
	a := &model.SalesProject{OrgID: model.OrgIDLibrary, Name: "가사업", ProspectName: "고객A"}
	b := &model.SalesProject{OrgID: model.OrgIDLibrary, Name: "나사업", ProspectName: "고객B"}
	c := &model.SalesProject{OrgID: model.OrgIDLibrary, Name: "다사업", ProspectName: "고객C"}
	for _, p := range []*model.SalesProject{a, b, c} {
		if err := srepo.Create(p); err != nil {
			t.Fatal(err)
		}
	}
	ex(`UPDATE sales_projects SET sales_owner='박담당' WHERE sales_id=?`, a.SalesID)
	ex(`INSERT INTO sales_project_owners(sales_id,user_id,is_primary,created_at) VALUES(?,?,0,'2026-01-01')`, b.SalesID, "U-K")
	ex(`INSERT INTO sales_project_sites(id,sales_id,customer_id,sort_order,excluded) VALUES('S1',?,?,0,0),('S2',?,?,0,1)`, c.SalesID, "C-S1", c.SalesID, "C-S2")

	run := func(org, q string) map[string]bool {
		t.Helper()
		items, err := srepo.ListFilter(SalesListFilter{Search: q, OrgID: org})
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]bool{}
		for _, it := range items {
			m[it.Name] = true
		}
		return m
	}
	cases := []struct {
		q    string
		want []string
	}{
		{"박담당", []string{"가사업"}}, // 담당(sales_owner)
		{"김영업", []string{"나사업"}}, // 공동 담당 사용자
		{"제민초", []string{"다사업"}}, // 사이트
		{"제외초", nil},             // 제외된 사이트는 찾지 않음
		{"가사업", []string{"가사업"}}, // 기존: 사업명
		{"고객B", []string{"나사업"}}, // 기존: 고객
		{"없는검색어", nil},
	}
	for _, cs := range cases {
		got := run(OrgAll, cs.q)
		if len(got) != len(cs.want) {
			t.Fatalf("%q → %v, want %v", cs.q, got, cs.want)
		}
		for _, w := range cs.want {
			if !got[w] {
				t.Fatalf("%q → %v, want %v", cs.q, got, cs.want)
			}
		}
	}
	// 조직 격리: 다른 조직 범위에서는 찾지 않는다
	if got := run("O03", "박담당"); len(got) != 0 {
		t.Fatalf("O03 이 O01 영업을 찾았다: %v", got)
	}
}
