package orgrule

import "testing"

func TestVisibleTable(t *testing.T) {
	cases := []struct {
		own, perf, viewer string
		want              bool
	}{
		{"O01", "", "O01", true},
		{"O01", "", "O02", false},
		{"O01", "O02", "O02", true}, // 소속 유지·타조직 수행 확정
		{"O01", "O02", "O03", false},
		{"", "", "O01", false}, // 빈 소속은 어떤 조직 기본값도 쓰지 않는다
		{"", "O02", "O01", false},
		{"O01", "", "", false},
		{"O01", "", All, true},
		{" O01 ", "", "O01", true},
	}
	for _, c := range cases {
		if got := Visible(c.own, c.perf, c.viewer); got != c.want {
			t.Errorf("Visible(%q,%q,%q)=%v want %v", c.own, c.perf, c.viewer, got, c.want)
		}
	}
}

func TestSQLFragments(t *testing.T) {
	if f, a := VisibleSQL("t", ""); f != ` AND 1=0` || a != nil {
		t.Errorf("빈 viewer: %q", f)
	}
	if f, a := VisibleSQL("t", All); f != "" || a != nil {
		t.Errorf("All: %q", f)
	}
	if f, a := VisibleSQL("t", "O02"); f != ` AND (t.org_id = ? OR t.perform_org_id = ?)` || len(a) != 2 {
		t.Errorf("frag %q %v", f, a)
	}
	if f, _ := OwnerSQL("", "O02"); f != ` AND org_id = ?` {
		t.Errorf("owner %q", f)
	}
}
