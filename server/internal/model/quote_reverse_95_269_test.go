package model

import "testing"

// 95-269: 목표 총액(VAT 포함) 역산은 VAT 미포함·포함 모두 합계가 목표와 같아야 한다.
func TestReverseQuoteLinesHitsTarget269(t *testing.T) {
	mk := func(prices ...int) []SalesQuoteLine {
		var ls []SalesQuoteLine
		for _, p := range prices {
			ls = append(ls, SalesQuoteLine{Name: "x", Qty: 1, UnitPrice: p})
		}
		return ls
	}
	cases := []struct {
		name   string
		lines  []SalesQuoteLine
		target int
		vat    string
	}{
		{"Q-013 미포함", mk(693000, 82170), 861300, QuoteVATExcluded},
		{"미포함 단일 0원 줄", mk(0), 250000, QuoteVATExcluded},
		{"미포함 세 줄", mk(100000, 250000, 33000), 1000000, QuoteVATExcluded},
		{"포함 두 줄", mk(693000, 82170), 861300, QuoteVATIncluded},
		{"포함 단일 0원 줄", mk(0), 250000, QuoteVATIncluded},
	}
	for _, c := range cases {
		out := ReverseQuoteLines(c.lines, c.target, c.vat, QuoteRoundNone)
		got := ComputeQuoteTotals(out, c.vat, QuoteRoundNone).Total
		if got != c.target {
			t.Fatalf("%s: 합계 %d ≠ 목표 %d", c.name, got, c.target)
		}
	}
	// 마지막 줄 수량이 2 이상이면 정수 단가 한 칸이 합계 약 2.2원이라 ±3원 이내까지 맞춘다
	out := ReverseQuoteLines([]SalesQuoteLine{{Name: "a", Qty: 1, UnitPrice: 50000}, {Name: "b", Qty: 2, UnitPrice: 40000}}, 550000, QuoteVATExcluded, QuoteRoundNone)
	if got := ComputeQuoteTotals(out, QuoteVATExcluded, QuoteRoundNone).Total; got < 549997 || got > 550003 {
		t.Fatalf("수량 2 줄: %d", got)
	}
}
