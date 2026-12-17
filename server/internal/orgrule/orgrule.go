// Package orgrule 95-284 §4.1: 「이 건을 어느 조직이 보는가」의 유일한 규칙.
//
//	건은 소속(org_id) 조직이 본다. 소속과 수행 조직이 다른 건은 선택 화면에서 「소속 유지·타조직 수행」으로
//	확정(perform_org_id 기록)된 경우에만 수행 조직도 본다. 담당자의 조직·이름·작성자로 소속을 추정하지 않는다.
//	빈 소속은 어떤 조직의 기본값으로도 바꾸지 않는다(어느 조직에도 보이지 않는다 → 선택 대기 목록 대상).
//
// 조직 비교 SQL 은 이 패키지(와 repository/org_sql.go 의 얇은 래퍼)에서만 쓴다. 정적 테스트가 이를 지킨다.
package orgrule

import (
	"fmt"
	"strings"
)

// All 비젼관리자만 넘기는 전체 조회 값. 빈 문자열은 전체가 아니라 거부다.
const All = "*"

// PerformCol 소속과 다른 조직이 수행하기로 확정된 건의 수행 조직 컬럼 이름.
const PerformCol = "perform_org_id"

func trim(s string) string { return strings.TrimSpace(s) }

// Require viewer 가 비면 거부.
func Require(viewer string) bool { return trim(viewer) != "" }

// Visible 소속 own, 확정된 수행 조직 perform 인 건을 viewer 조직이 볼 수 있는가.
func Visible(own, perform, viewer string) bool {
	own, perform, viewer = trim(own), trim(perform), trim(viewer)
	if viewer == "" {
		return false
	}
	if viewer == All {
		return true
	}
	if own != "" && own == viewer {
		return true
	}
	return perform != "" && perform == viewer
}

// OwnerSQL 소속만 보는 표(고객·사업 등 수행 조직 개념이 없는 표)의 조건. 빈 viewer 는 항상 거짓.
func OwnerSQL(alias, viewer string) (string, []interface{}) {
	viewer = trim(viewer)
	if viewer == "" {
		return ` AND 1=0`, nil
	}
	if viewer == All {
		return "", nil
	}
	return fmt.Sprintf(` AND %s = ?`, col(alias, "org_id")), []interface{}{viewer}
}

// VisibleSQL 소속 또는 확정된 수행 조직인 건. alias 는 소속·수행 컬럼이 있는 표의 별칭.
func VisibleSQL(alias, viewer string) (string, []interface{}) {
	viewer = trim(viewer)
	if viewer == "" {
		return ` AND 1=0`, nil
	}
	if viewer == All {
		return "", nil
	}
	return fmt.Sprintf(` AND (%s = ? OR %s = ?)`, col(alias, "org_id"), col(alias, PerformCol)), []interface{}{viewer, viewer}
}

// VisibleViaSQL 소속·수행 컬럼이 서로 다른 별칭(예: 점검 방문은 계획 mp.org_id, 방문 v.perform_org_id)에 있는 경우.
func VisibleViaSQL(ownerCol, performCol, viewer string) (string, []interface{}) {
	viewer = trim(viewer)
	if viewer == "" {
		return ` AND 1=0`, nil
	}
	if viewer == All {
		return "", nil
	}
	return fmt.Sprintf(` AND (%s = ? OR %s = ?)`, ownerCol, performCol), []interface{}{viewer, viewer}
}

func col(alias, name string) string {
	if a := trim(alias); a != "" {
		return a + "." + name
	}
	return name
}
