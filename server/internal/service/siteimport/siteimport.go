// Package siteimport 사업별 점검 사이트 가져오기(95-294). 원본(전년 사업·사업 미지정·직접 추가·엑셀)을
// 같은 후보 형태로 만들고, 고른 것만 repository.ApplySiteImport 로 적용한다.
package siteimport

import (
	"sort"
	"strconv"
	"strings"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// Unassigned 「사업 미지정」 원본 묶음.
const Unassigned = "none"

// Source 원본 사업 하나의 요약(1단계).
type Source struct {
	ID, Name  string
	Visits    int
	Customers int
	Sites     int // project_sites
}

// Candidate 가져올 수 있는 사이트 한 줄(2단계).
type Candidate struct {
	Key           string // "s|<원본사업>|<고객>"
	SourceProject string
	CustomerID    string
	SiteID        string // 원본 project_sites id (계약 보기)
	Name, Region  string
	Products      []string
	Cycle         string
	PrevAssignee  string
	Status        string
	Checked       bool
	Disabled      bool
}

// Sources 전년(year) 방문의 사업 묶음과, 방문은 없어도 사이트가 있는 그 해 사업.
func Sources(repo *repository.MaintenanceRepo, orgID string, year int) ([]Source, error) {
	visits, err := yearVisits(repo, orgID, year)
	if err != nil {
		return nil, err
	}
	by := map[string]*Source{}
	custs := map[string]map[string]bool{}
	add := func(id, name string) *Source {
		if by[id] == nil {
			by[id] = &Source{ID: id, Name: name}
			custs[id] = map[string]bool{}
		}
		return by[id]
	}
	for _, p := range repo.ProjectsOfYear(orgID, year) {
		if p.Sites > 0 {
			add(p.ID, p.Name).Sites = p.Sites
		}
	}
	for _, v := range visits {
		id, name := v.ProjectID, ""
		if id == "" {
			id, name = Unassigned, "사업 미지정"
		}
		s := add(id, name)
		if s.Name == "" {
			s.Name = repo.ProjectName(id)
		}
		s.Visits++
		custs[id][v.CustomerID] = true
	}
	var out []Source
	for id, s := range by {
		s.Customers = len(custs[id])
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].ID == Unassigned) != (out[j].ID == Unassigned) {
			return out[j].ID == Unassigned
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// SuggestName 다음 해 사업 이름 제안.
func SuggestName(name string, fromYear int) string {
	from, to := strconv.Itoa(fromYear), strconv.Itoa(fromYear+1)
	if strings.Contains(name, from) {
		return strings.ReplaceAll(name, from, to)
	}
	return to + "년 " + name
}

func yearVisits(repo *repository.MaintenanceRepo, orgID string, year int) ([]model.MaintenanceVisit, error) {
	plan, err := repo.GetPlanByYearInOrg(orgID, year)
	if err != nil || plan == nil {
		return nil, err
	}
	return repo.ListVisits(plan.PlanID)
}

// Preview 고른 원본의 후보. dest 는 원본 → 대상 사업 ID(새 사업이면 빈 값).
func Preview(repo *repository.MaintenanceRepo, orgID string, year int, sources []string, dest map[string]string) ([]Candidate, error) {
	visits, err := yearVisits(repo, orgID, year)
	if err != nil {
		return nil, err
	}
	all, err := repo.ListSiteConfigs()
	if err != nil {
		return nil, err
	}
	cfgs := map[string]model.MaintenanceSiteConfig{}
	for _, c := range repository.FilterSiteConfigsByOrg(all, orgID) {
		cfgs[c.CustomerID] = c
	}
	custs := repo.CustomerBriefs(orgID)
	var out []Candidate
	for _, src := range sources {
		type agg struct {
			products map[string]bool
			assignee string
			last     string
		}
		seen := map[string]*agg{}
		dominant := map[string]int{}
		for _, v := range visits {
			id := v.ProjectID
			if id == "" {
				id = Unassigned
			}
			if id != src {
				continue
			}
			a := seen[v.CustomerID]
			if a == nil {
				a = &agg{products: map[string]bool{}}
				seen[v.CustomerID] = a
			}
			if p := strings.TrimSpace(v.ProductType); p != "" {
				a.products[p] = true
				dominant[p]++
			}
			if v.Assignee != "" && v.VisitDate >= a.last {
				a.assignee, a.last = v.Assignee, v.VisitDate
			}
		}
		sites := map[string]string{} // 고객 → project_sites id
		if src != Unassigned {
			for cid, sid := range repo.ActiveProjectSites(orgID, src) {
				sites[cid] = sid
			}
		}
		ids := map[string]bool{}
		for cid := range seen {
			ids[cid] = true
		}
		for cid := range sites {
			ids[cid] = true
		}
		var existing map[string]map[string]bool
		if d := dest[src]; d != "" {
			existing = repo.RegisteredProducts(d)
		}
		for cid := range ids {
			cu, ok := custs[cid]
			if !ok {
				continue // 다른 조직 고객
			}
			cfg, hasCfg := cfgs[cid]
			c := Candidate{Key: "s|" + src + "|" + cid, SourceProject: src, CustomerID: cid, SiteID: sites[cid],
				Name: cu.Name, Region: firstText(cfg.Region, cu.Region), Cycle: firstText(cfg.InspectionCycle, "monthly"), Status: "점검 이력 있음", Checked: src != Unassigned}
			if a := seen[cid]; a != nil {
				c.PrevAssignee = a.assignee
				for p := range a.products {
					c.Products = append(c.Products, p)
				}
			} else {
				c.Status, c.Checked = "방문 이력 없음", false
				c.Products = siteOnlyProducts(cfg, hasCfg, dominant)
			}
			sort.Strings(c.Products)
			if !cu.Active {
				c.Status, c.Checked = "비활성 고객", false
			}
			if have := existing[cid]; have != nil && covers(have, c.Products) {
				c.Status, c.Checked, c.Disabled = "이미 있음", false, true
			}
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SourceProject != out[j].SourceProject {
			return out[i].SourceProject < out[j].SourceProject
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].CustomerID < out[j].CustomerID
	})
	return out, nil
}

// siteOnlyProducts 방문 이력이 없는 사이트의 점검대상: 사이트 설정 중 그 사업에서 점검하던 것,
// 없으면 그 사업에서 가장 많이 점검한 것.
func siteOnlyProducts(cfg model.MaintenanceSiteConfig, hasCfg bool, dominant map[string]int) []string {
	var out []string
	if hasCfg {
		for _, s := range model.SiteProductSlots(cfg) {
			if s.ProductType != "" && (len(dominant) == 0 || dominant[s.ProductType] > 0) {
				out = append(out, s.ProductType)
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	best, n := "", 0
	for p, c := range dominant {
		if c > n || (c == n && p < best) {
			best, n = p, c
		}
	}
	if best != "" {
		out = append(out, best)
	}
	return out
}

func covers(have map[string]bool, want []string) bool {
	if len(want) == 0 {
		return have[""]
	}
	for _, p := range want {
		if !have[p] {
			return false
		}
	}
	return true
}

func firstText(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}
