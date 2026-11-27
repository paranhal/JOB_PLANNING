package model

import "strings"

// Org 조직 (§52.2)
type Org struct {
	OrgID     string
	OrgNo     string
	OrgName   string
	ShortName string
	Kind      string
	IsActive  bool
	SortOrder int
	Note      string
	CreatedAt string
	CreatedBy string
}

const (
	OrgIDLibrary   = "O01"
	OrgNoLibrary   = "O01"
	OrgNameLibrary = "도서관사업팀"

	// LegacyCauseOrgID 기존 as_cause_categories(도서관사업팀)를 쓰는 조직. 95-97
	LegacyCauseOrgID = OrgIDLibrary

	// OrgIDUnassigned 95-242: 조직에서 삭제(퇴출)된 사용자의 소속 값. 빈 값은 예전에 「도서관」으로 간주되어 도서관 데이터가 보일 수 있어 따로 둔다.
	// 이 값은 어떤 조직 데이터와도 맞지 않아 아무 조직의 업무도 보이지 않는다.
	OrgIDUnassigned = "ORG-NONE"
	OrgKindBusiness = "business"
	OrgKindSupport  = "support"
)

func NormalizeOrgKind(kind string) string {
	if strings.TrimSpace(kind) == OrgKindSupport {
		return OrgKindSupport
	}
	return OrgKindBusiness
}

func (o Org) NavLabel() string {
	if s := strings.TrimSpace(o.ShortName); s != "" {
		return s
	}
	return strings.TrimSpace(o.OrgName)
}

// IsUnassignedOrg 조직에 등록되지 않은 사용자(빈 값 또는 퇴출 표식).
func IsUnassignedOrg(orgID string) bool {
	id := strings.TrimSpace(orgID)
	return id == "" || id == OrgIDUnassigned
}
