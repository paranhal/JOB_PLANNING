package model

import "strings"

// 95-294: 점검 단위는 (고객, 사업)이다. 같은 사이트라도 사업이 다르면 따로 관리한다.

// UnitKey 점검 단위 키. 사업이 없으면 고객 ID 그대로(기존 동작).
func UnitKey(customerID, projectID string) string {
	if projectID = strings.TrimSpace(projectID); projectID == "" {
		return customerID
	}
	return customerID + "@" + projectID
}

func (c MaintenanceSiteConfig) UnitKey() string { return UnitKey(c.CustomerID, c.ProjectID) }
func (s UnassignedMonthSlot) UnitKey() string   { return UnitKey(s.CustomerID, s.ProjectID) }

// SplitUnit 화면이 보낸 점검 단위 키("고객" 또는 "고객@사업")를 나눈다.
func SplitUnit(key string) (customerID, projectID string) {
	key = strings.TrimSpace(key)
	if i := strings.Index(key, "@"); i >= 0 {
		return key[:i], key[i+1:]
	}
	return key, ""
}

// SameProject 둘 중 하나가 사업 미지정이거나 같은 사업이면 같은 점검 단위로 본다.
func SameProject(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	return a == "" || b == "" || a == b
}

// UnitResolver 방문·월 등록(고객, 사업, 점검대상)이 어느 점검 단위에 속하는지 정한다.
// 고객에 단위가 하나면 사업이 비었거나 달라도 그 단위로 본다.
func UnitResolver(cfgs []MaintenanceSiteConfig) func(customerID, projectID, product string) string {
	byCust := map[string][]MaintenanceSiteConfig{}
	for _, c := range cfgs {
		byCust[c.CustomerID] = append(byCust[c.CustomerID], c)
	}
	return func(customerID, projectID, product string) string {
		list := byCust[customerID]
		switch len(list) {
		case 0:
			return customerID
		case 1:
			return list[0].UnitKey()
		}
		for _, c := range list {
			if c.ProjectID == strings.TrimSpace(projectID) {
				return c.UnitKey()
			}
		}
		for _, c := range list {
			want := VisitProductSlotKeyFor(product, c.Products)
			for _, s := range SiteProductSlots(c) {
				if s.SlotKey == want {
					return c.UnitKey()
				}
			}
		}
		return list[0].UnitKey()
	}
}
