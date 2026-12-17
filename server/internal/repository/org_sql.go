package repository

import (
	"errors"
	"fmt"
	"strings"

	"customer-support/internal/model"
	"customer-support/internal/orgrule"
)

// OrgAll 비젼관리자만 넘긴다. 빈 문자열은 전 조직이 아니라 오류다 (§52.4).
const OrgAll = orgrule.All

var (
	ErrEmptyOrgID       = errors.New("org_id 가 비었습니다")
	ErrProjectForbidden = errors.New("이 사업을 변경할 수 없습니다")
)

func RequireOrgID(orgID string) error {
	if strings.TrimSpace(orgID) == "" {
		return ErrEmptyOrgID
	}
	return nil
}

// testInsertOrg 테스트 전용 기본 소속(95-284 §4.3). 운영 코드는 SetTestInsertOrg 를 부르지 않는다(정적 테스트가 지킨다).
// 비어 있는 것이 운영 동작이다: 소속 없는 저장은 항상 ErrEmptyOrgID.
var testInsertOrg string

// SetTestInsertOrg *_test.go 의 TestMain 에서만 호출한다. 빈 값이면 해제한다.
func SetTestInsertOrg(id string) { testInsertOrg = strings.TrimSpace(id) }

func RequireInsertOrg(orgID string) (string, error) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" && testInsertOrg != "" {
		return testInsertOrg, nil
	}
	if orgID == "" || orgID == OrgAll {
		return "", ErrEmptyOrgID
	}
	return orgID, nil
}

func VisibleInOrg(rowOrg, orgID string) bool {
	rowOrg = strings.TrimSpace(rowOrg)
	if err := RequireOrgID(orgID); err != nil {
		return false
	}
	if orgID == OrgAll {
		return true
	}
	return rowOrg == orgID
}

// AppendOrgSQL 빈 org_id 는 오류. OrgAll 은 추가 조건 없음(비젼관리자). 소속만 보는 표용(orgrule.OwnerSQL).
func AppendOrgSQL(alias, orgID string) (string, []interface{}, error) {
	if err := RequireOrgID(orgID); err != nil {
		return "", nil, err
	}
	frag, args := orgrule.OwnerSQL(alias, orgID)
	return frag, args, nil
}

func mustOrgSQL(alias, orgID string) (string, []interface{}) {
	frag, args, err := AppendOrgSQL(alias, orgID)
	if err != nil {
		return ` AND 1=0`, nil
	}
	return frag, args
}

func appendOrg(q string, args []interface{}, alias, orgID string) (string, []interface{}) {
	frag, a := mustOrgSQL(alias, orgID)
	return q + frag, append(args, a...)
}

// projectVisibleSQL 사업 등록 관리 조회. 소속 조직이거나 86 공개(is_shared, share_to 빈 값=전 팀·아니면 대상 팀).
func projectVisibleSQL(alias, orgID string) (string, []interface{}, error) {
	if err := RequireOrgID(orgID); err != nil {
		return "", nil, err
	}
	if orgID == OrgAll {
		return "", nil, nil
	}
	p := strings.TrimSpace(alias)
	if p == "" {
		p = "work_projects"
	}
	frag := fmt.Sprintf(` AND (
		TRIM(COALESCE(%[1]s.org_id,'')) = ?
		OR EXISTS (SELECT 1 FROM work_project_orgs r WHERE r.project_id=%[1]s.project_id AND r.org_id=?)
		OR (COALESCE(%[1]s.is_shared,0)=1 AND (TRIM(COALESCE(%[1]s.share_to,''))='' OR %[1]s.share_to=?))
	)`, p)
	return frag, []interface{}{orgID, orgID, orgID}, nil
}

func projectHomeOrg(orgID string) string {
	return strings.TrimSpace(orgID) // 95-284 §4.3: 빈 값을 도서관으로 바꾸지 않는다
}

func ProjectWritableInOrg(rowOrg, orgID string) bool {
	return model.ProjectAccess(model.WorkProject{OrgID: projectHomeOrg(rowOrg)}, orgID) == model.ProjectAccessOwner
}

func appendProjectVisible(q string, args []interface{}, alias, orgID string) (string, []interface{}) {
	frag, a, err := projectVisibleSQL(alias, orgID)
	if err != nil {
		return q + ` AND 1=0`, args
	}
	return q + frag, append(args, a...)
}

func orgIDOrAll(orgID string) string {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return OrgAll
	}
	return orgID
}

// reportOrgID 주간 보고서 경로. 빈 값은 전체로 바꾸지 않는다(95-24). OrgAll 은 호출 측에서 막는다.
func reportOrgID(orgID string) (string, error) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return "", ErrEmptyOrgID
	}
	return orgID, nil
}

// mntVisitOrgSQL 점검 방문의 소속 = 점검계획 org_id, 확정된 수행 조직 = 방문 perform_org_id (방문 표에는 org_id 가 없다).
func mntVisitOrgSQL(orgID string) (string, []interface{}) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return ` AND 1=0`, nil
	}
	if orgID == OrgAll {
		return "", nil
	}
	return ` AND (EXISTS (SELECT 1 FROM maintenance_plans mp WHERE mp.plan_id=v.plan_id AND mp.org_id = ?) OR v.perform_org_id = ?)`, []interface{}{orgID, orgID}
}

// workTaskVisibleOrgSQL 일일업무 조직 판정(95-284 §4.1): 소속(org_id) 또는 확정된 수행 조직(perform_org_id)뿐이다.
// 담당자·작성자 소속으로 소속을 추정하지 않는다. OrgAll이면 조건 없음.
func workTaskVisibleOrgSQL(alias, orgID string) (string, []interface{}) {
	a := "t"
	if strings.TrimSpace(alias) != "" {
		a = alias
	}
	return orgrule.VisibleSQL(a, orgID)
}

// AppendVisibleOrgSQL 소속·수행 조직 컬럼이 있는 표(as_receipts·work_tasks 등)의 건 보임 조건(orgrule.VisibleSQL).
func AppendVisibleOrgSQL(alias, orgID string) (string, []interface{}, error) {
	if err := RequireOrgID(orgID); err != nil {
		return "", nil, err
	}
	frag, args := orgrule.VisibleSQL(alias, orgID)
	return frag, args, nil
}

func appendVisibleOrg(q string, args []interface{}, alias, orgID string) (string, []interface{}) {
	frag, a, err := AppendVisibleOrgSQL(alias, orgID)
	if err != nil {
		return q + ` AND 1=0`, args
	}
	return q + frag, append(args, a...)
}
