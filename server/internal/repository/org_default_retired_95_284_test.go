package repository

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"customer-support/internal/model"
)

// 95-284 §4.3: 빈 소속에 도서관(O01)을 기본값으로 쓰는 경로가 없다.
func TestNoLibraryDefaultOnEmptyOrg(t *testing.T) {
	withoutTestInsertOrg(t)
	db, err := InitDB(filepath.Join(t.TempDir(), "nolib.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	if UserInOrg("", model.OrgIDLibrary) {
		t.Error("소속 빈 사용자가 도서관 소속으로 판정됨")
	}
	if got := assigneeOrgCond(model.OrgIDLibrary); strings.Contains(got, "TRIM(COALESCE(org_id,''))=''") {
		t.Errorf("assigneeOrgCond 에 빈 조직 허용이 남음: %s", got)
	}
	if got := projectHomeOrg(""); got != "" {
		t.Errorf("projectHomeOrg(\"\")=%q", got)
	}
	if err := AssignEmptyOrgToO01(db); err == nil {
		t.Error("빈 소속 일괄 O01 지정이 아직 동작함")
	}
	if _, err := RequireInsertOrg(""); err == nil {
		t.Error("RequireInsertOrg 가 빈 값을 허용")
	}
	if err := NewASRepo(db).Create(&model.ASReceipt{CustomerID: "x"}); err == nil {
		t.Error("AS 접수가 빈 소속으로 저장됨")
	}
	if err := NewCustomerRepo(db).Create(&model.Customer{OrgName: "무소속", OfficialName: "무소속"}); err == nil {
		t.Error("고객이 빈 소속으로 저장됨")
	}
	if err := NewWBRepo(db).CreateTask(&model.WorkTask{WorkType: model.WBWorkAdmin, Title: "무소속업무", DueDate: "2026-12-17"}); err == nil {
		t.Error("업무가 빈 소속으로 저장됨")
	}
	if _, _, err := NewCustomerRepo(db).ResolveProvisional("", "임시기관", "", "", ""); err == nil {
		t.Error("미확정 기관이 빈 소속으로 저장됨")
	}
}

// SetTestInsertOrg(테스트 전용 기본 소속)는 *_test.go 밖에서 호출하지 않는다.
func TestTestInsertOrgOnlyCalledFromTests(t *testing.T) {
	for _, root := range []string{".", "../handler", "../service", "../../cmd"} {
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			b, _ := os.ReadFile(p)
			if strings.Contains(string(b), "SetTestInsertOrg(") && !strings.HasSuffix(filepath.ToSlash(p), "org_sql.go") {
				t.Errorf("%s: 운영 코드가 SetTestInsertOrg 를 호출함", p)
			}
			return nil
		})
	}
}
