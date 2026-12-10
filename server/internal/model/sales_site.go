package model

import "fmt"

// 95-236: 영업 사업의 대상 사이트와 방문 진행.
// 95-258: 한 사업에 둘 수 있는 사이트 수에 상한을 두지 않는다.
// 방문 완료는 저장하지 않고 활동(방법=방문, site_customer_id=사이트)에서 매번 계산한다.
// 그래서 활동을 고치거나 지워도 진행 상태가 어긋나지 않는다.

// SalesSiteNameMissing 고객이 삭제돼 기관 정보를 찾을 수 없을 때의 표시(95-263).
const SalesSiteNameMissing = "(기관 정보 없음)"

// SalesSite 사업에 연결된 사이트 한 곳.
type SalesSite struct {
	CustomerID     string
	Name           string
	NameMissing    bool // 95-263: 고객 정보를 찾지 못했다(삭제된 고객). Name 은 안내 문구
	ParentName     string
	Region         string
	Excluded       bool
	ExcludedReason string
	Visited        bool
	VisitedAt      string // 첫 방문일
	LastVisitAt    string
	VisitCount     int
}

// StatusLabel 화면 표시용 상태.
func (s SalesSite) StatusLabel() string {
	switch {
	case s.Excluded:
		return "제외"
	case s.Visited:
		return "방문 완료"
	default:
		return "미방문"
	}
}

// SalesSiteProgress 사이트별 방문 진행 합계. 제외 사이트는 분모에서 뺀다.
type SalesSiteProgress struct {
	Total    int // 제외를 뺀 전체
	Done     int
	Excluded int
}

// Measurable 분모가 있어 진행률을 말할 수 있는가. 분모 0이면 「—」.
func (p SalesSiteProgress) Measurable() bool { return p.Total > 0 }

// Complete 제외를 뺀 모든 사이트를 방문했는가.
func (p SalesSiteProgress) Complete() bool { return p.Total > 0 && p.Done >= p.Total }

// Label 「n/m」, 측정할 수 없으면 「—」.
func (p SalesSiteProgress) Label() string {
	if !p.Measurable() {
		return "—"
	}
	return fmt.Sprintf("%d/%d", p.Done, p.Total)
}

// Progress 목록 합계를 만든다.
func SalesSitesProgress(sites []SalesSite) SalesSiteProgress {
	var p SalesSiteProgress
	for _, s := range sites {
		if s.Excluded {
			p.Excluded++
			continue
		}
		p.Total++
		if s.Visited {
			p.Done++
		}
	}
	return p
}
