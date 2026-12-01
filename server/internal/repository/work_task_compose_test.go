package repository

import "testing"

// 95-257: 하부 작업 부하량 균등 배분(합 100).
func TestEqualLoads257(t *testing.T) {
	cases := map[int][]float64{
		1: {100},
		2: {50, 50},
		3: {33, 33, 34},
		4: {25, 25, 25, 25},
		7: {14, 14, 14, 14, 14, 14, 16},
	}
	for n, want := range cases {
		got := EqualLoads(n)
		sum := 0.0
		for i, v := range got {
			sum += v
			if v != want[i] {
				t.Fatalf("n=%d got %v want %v", n, got, want)
			}
		}
		if sum != 100 {
			t.Fatalf("n=%d 합계 %v", n, sum)
		}
	}
	if EqualLoads(0) != nil {
		t.Fatal("0개는 nil")
	}
}
