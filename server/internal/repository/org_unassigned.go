package repository

import (
	"database/sql"
	"fmt"
)

type OrgEmptyCount struct {
	Table string
	Count int
}

func ListEmptyOrgRows(db *sql.DB) ([]OrgEmptyCount, error) {
	if db == nil {
		return nil, fmt.Errorf("db")
	}
	out := make([]OrgEmptyCount, 0, len(orgRootTables)+1)
	for _, t := range orgRootTables {
		if !tableHasColumn(db, t, "org_id") {
			continue
		}
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + t + ` WHERE org_id IS NULL OR TRIM(org_id)=''`).Scan(&n); err != nil {
			return out, err
		}
		out = append(out, OrgEmptyCount{Table: t, Count: n})
	}
	if tableHasColumn(db, "users", "org_id") {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM users
			WHERE role <> 'vision_admin' AND (org_id IS NULL OR TRIM(org_id)='')`).Scan(&n); err != nil {
			return out, err
		}
		out = append(out, OrgEmptyCount{Table: "users", Count: n})
	}
	return out, nil
}

// ErrOrgDefaultRetired 95-284 §4.3: 빈 소속을 한꺼번에 O01 로 지정하던 기능은 폐지됐다.
var ErrOrgDefaultRetired = fmt.Errorf("빈 소속을 도서관으로 일괄 지정하는 기능은 폐지됐습니다. 선택 대기 목록에서 건별로 정하세요")

// AssignEmptyOrgToO01 폐지됨(95-284). 호출해도 아무것도 바꾸지 않고 오류만 돌려준다.
func AssignEmptyOrgToO01(db *sql.DB) error { return ErrOrgDefaultRetired }
