package repository

import (
	"sort"
	"strings"

	"customer-support/internal/model"
)

// 95-258: 사이트(고객) 둘러보기 — 구분(업종)·시도·시군구·검색어로 걸러 페이지 단위로 돌려준다.
// 업종 묶음·SQL 은 CustomerQuery.Industry(IndustryContainsSQL)를 그대로 쓰고 새 분류를 만들지 않는다.

const (
	BrowseDefaultPageSize = 50
	BrowseMaxPageSize     = 200
)

// SiteBrowseQuery 둘러보기 조건. Industry 는 「공공기관·학교·도서관·민간」 같은 묶음 키이고 비우면 전체다.
// 「민간」은 사업 사이트 후보와 같게 업종이 빈 고객도 포함한다(IndustryOrEmpty).
type SiteBrowseQuery struct {
	Industry       string
	Sido, Sigungu  string
	Q              string
	Page, PageSize int
	ExcludeSalesID string // 이 영업 사업에 이미 등록된 사이트를 표시한다
	ProjectID      string // 업무 등록·상세: 이 사업에 등록된 사이트만
	IDsOnly        bool   // 조건에 맞는 전체의 ID(와 최소 필드)만
}

// SiteBrowseItem 결과 한 줄.
type SiteBrowseItem struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ParentName string `json:"parent_name,omitempty"`
	Region     string `json:"region,omitempty"`
	Industry   string `json:"industry,omitempty"`
	Registered bool   `json:"registered,omitempty"`
}

// SiteBrowseSigungu·Region 시도 → 시군구 목록(결과가 있는 것만).
type SiteBrowseSigungu struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}
type SiteBrowseRegion struct {
	Sido    string              `json:"sido"`
	Count   int                 `json:"count"`
	Sigungu []SiteBrowseSigungu `json:"sigungu"`
}

// SiteBrowseResult 응답.
type SiteBrowseResult struct {
	Total    int                `json:"total"`
	Page     int                `json:"page"`
	PageSize int                `json:"page_size"`
	Items    []SiteBrowseItem   `json:"items"`
	Regions  []SiteBrowseRegion `json:"regions"`
	IDs      []SiteBrowseItem   `json:"ids,omitempty"`
}

func (q SiteBrowseQuery) customerQuery(withRegion, withText bool) CustomerQuery {
	cq := CustomerQuery{Scope: ScopeSite, Industry: strings.TrimSpace(q.Industry), ProjectID: strings.TrimSpace(q.ProjectID)}
	if cq.Industry == model.IndustryKey("민간") {
		cq.IndustryOrEmpty = true
	}
	if withRegion {
		cq.Sido, cq.Sigungu = q.Sido, q.Sigungu
	}
	if withText {
		cq.Q = q.Q
	}
	return cq
}

// BrowseSites 조건에 맞는 사이트를 시도→시군구→이름 순으로 돌려준다.
func (r *CustomerRepo) BrowseSites(q SiteBrowseQuery) (*SiteBrowseResult, error) {
	out := &SiteBrowseResult{Items: []SiteBrowseItem{}, Regions: []SiteBrowseRegion{}}
	if r == nil || r.db == nil {
		return out, nil
	}
	if q.PageSize <= 0 {
		q.PageSize = BrowseDefaultPageSize
	}
	if q.PageSize > BrowseMaxPageSize {
		q.PageSize = BrowseMaxPageSize
	}
	if q.Page < 1 {
		q.Page = 1
	}
	out.Page, out.PageSize = q.Page, q.PageSize

	where, args := r.lookupWhere(q.customerQuery(true, true))
	if err := r.db.QueryRow(`SELECT COUNT(*) `+customerLookupFrom+where, args...).Scan(&out.Total); err != nil {
		return nil, err
	}
	sel := `SELECT c.customer_id, c.org_name, COALESCE(p.org_name,''),
		COALESCE(NULLIF(TRIM(cfg.region),''), NULLIF(TRIM(c.addr_sigungu),''), COALESCE(c.addr_sido,'')),
		COALESCE(c.industry,'')` + customerLookupFrom + where + `
		ORDER BY CASE WHEN TRIM(COALESCE(c.addr_sido,''))='' THEN 1 ELSE 0 END, TRIM(COALESCE(c.addr_sido,'')),
		         TRIM(COALESCE(c.addr_sigungu,'')), c.org_name COLLATE NOCASE, c.customer_id`
	qargs := append([]interface{}{}, args...)
	if !q.IDsOnly {
		sel += ` LIMIT ? OFFSET ?`
		qargs = append(qargs, q.PageSize, (q.Page-1)*q.PageSize)
	}
	rows, err := r.db.Query(sel, qargs...)
	if err != nil {
		return nil, err
	}
	var list []SiteBrowseItem
	for rows.Next() {
		var it SiteBrowseItem
		var ind string
		if err := rows.Scan(&it.ID, &it.Name, &it.ParentName, &it.Region, &ind); err != nil {
			rows.Close()
			return nil, err
		}
		it.Industry = industryLabel(ind)
		list = append(list, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if q.ExcludeSalesID != "" && len(list) > 0 {
		reg, err := r.registeredSalesSites(q.ExcludeSalesID, list)
		if err != nil {
			return nil, err
		}
		for i := range list {
			list[i].Registered = reg[list[i].ID]
		}
	}
	if q.IDsOnly {
		out.IDs = list
	} else {
		out.Items = list
	}
	if list == nil {
		out.Items = []SiteBrowseItem{}
	}

	// 시도·시군구 목록은 구분(업종)만 반영한다. 검색어·시도 선택을 바꿔도 목록이 흔들리지 않는다.
	rw, rargs := r.lookupWhere(q.customerQuery(false, false))
	rrows, err := r.db.Query(`SELECT TRIM(COALESCE(c.addr_sido,'')), TRIM(COALESCE(c.addr_sigungu,'')), COUNT(*) `+customerLookupFrom+rw+` GROUP BY 1,2`, rargs...)
	if err != nil {
		return nil, err
	}
	defer rrows.Close()
	bySido := map[string]*SiteBrowseRegion{}
	for rrows.Next() {
		var sido, sig string
		var n int
		if err := rrows.Scan(&sido, &sig, &n); err != nil {
			return nil, err
		}
		key := sido
		if key == "" {
			key = SidoNone
		}
		if sig == "" {
			sig = SidoNone
		}
		reg := bySido[key]
		if reg == nil {
			reg = &SiteBrowseRegion{Sido: key}
			bySido[key] = reg
		}
		reg.Count += n
		reg.Sigungu = append(reg.Sigungu, SiteBrowseSigungu{Name: sig, Count: n})
	}
	for _, reg := range bySido {
		sort.Slice(reg.Sigungu, func(i, j int) bool {
			a, b := reg.Sigungu[i].Name, reg.Sigungu[j].Name
			if (a == SidoNone) != (b == SidoNone) {
				return b == SidoNone
			}
			return a < b
		})
		out.Regions = append(out.Regions, *reg)
	}
	sort.Slice(out.Regions, func(i, j int) bool {
		a, b := out.Regions[i], out.Regions[j]
		if (a.Sido == SidoNone) != (b.Sido == SidoNone) {
			return b.Sido == SidoNone
		}
		return a.Sido < b.Sido
	})
	return out, rrows.Err()
}

func industryLabel(raw string) string {
	l := model.ParseIndustries(raw)
	if len(l) == 0 {
		return model.IndustryUnspecified
	}
	return strings.Join(l, "·")
}

func (r *CustomerRepo) registeredSalesSites(salesID string, items []SiteBrowseItem) (map[string]bool, error) {
	out := map[string]bool{}
	for start := 0; start < len(items); start += 500 {
		end := start + 500
		if end > len(items) {
			end = len(items)
		}
		args := []interface{}{salesID}
		for _, it := range items[start:end] {
			args = append(args, it.ID)
		}
		rows, err := r.db.Query(`SELECT customer_id FROM sales_project_sites WHERE sales_id=? AND customer_id IN (`+lookupPlaceholders(end-start)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				out[id] = true
			}
		}
		rows.Close()
	}
	return out, nil
}
