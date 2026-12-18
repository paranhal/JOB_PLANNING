package repository

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 95-284 §4.1 정적 테스트: 조직 비교·소속 쓰기·도서관 폴백은 orgrule(과 repository/org_sql.go 래퍼)로 모은다.
// 아래 baseline 은 4.1 시점의 파일별 기존 건수다. 새 파일·늘어난 건수는 실패한다(줄어들면 baseline 을 낮춘다).
// 4.2~4.4 에서 이관하며 값을 줄여 가고, 최종 목표는 모두 0 이다.

var orgStaticPats = map[string]*regexp.Regexp{
	"cmp": regexp.MustCompile(`\borg_id\s*(=|IN|in)\s*\(?\s*\?`),
	"set": regexp.MustCompile(`(?i)\bSET\s+[^` + "`" + `"]*\borg_id\s*=`),
	"lib": regexp.MustCompile(`\bOrgIDLibrary\b|"O01"`),
}

// orgStaticExempt 규칙을 정의하는 파일 자체. org_decision_95_284.go 는 소속·수행 조직을 쓰는 유일한 결정 함수(§4.2)다.
var orgStaticExempt = map[string]bool{"repository/org_sql.go": true, "repository/org_decision_95_284.go": true, "repository/org_resolve_95_284.go": true}

var orgStaticBaseline = map[string]map[string]int{
	"cmp": map[string]int{
		"handler/leave_docs.go":                     2,
		"handler/leave_import.go":                   1,
		"handler/meeting_board.go":                  1,
		"repository/account_lifecycle.go":           2,
		"repository/as_affected_assets.go":          3,
		"repository/as_cause_cat1_custom.go":        2,
		"repository/as_cause_category_org.go":       3,
		"repository/as_kb.go":                       1,
		"repository/as_keyword.go":                  1,
		"repository/as_link_single.go":              1,
		"repository/as_parts_used.go":               1,
		"repository/as_project_link.go":             1,
		"repository/as_repo.go":                     1,
		"repository/as_unlinked.go":                 1,
		"repository/assignee_org_rule.go":           2,
		"repository/company_weekly.go":              1,
		"repository/company_weekly_activity_tag.go": 3,
		"repository/company_weekly_close.go":        1,
		"repository/company_weekly_reports.go":      2,
		"repository/contract_import.go":             6,
		"repository/coop_repo.go":                   1,
		"repository/customer_lookup.go":             1,
		"repository/customer_provisional.go":        1,
		"repository/data_reset.go":                  1,
		"repository/inspection_product.go":          2,
		"repository/item_template.go":               2,
		"repository/lead_snapshot.go":               2,
		"repository/login_help.go":                  1,
		"repository/milestone.go":                   6,
		"repository/mnt_region.go":                  2,
		"repository/org_admin_login.go":             1,
		"repository/org_export.go":                  34,
		"repository/org_repo.go":                    2,
		"repository/org_sql.go":                     2,
		"repository/project_equip_cat_import.go":    2,
		"repository/project_equip_repo.go":          4,
		"repository/project_orgs.go":                5,
		"repository/project_phase_merge.go":         1,
		"repository/project_sites_progress_ops.go":  2,
		"repository/sales_visibility.go":            1,
		"repository/school_master_import.go":        3,
		"repository/user_repo.go":                   4,
		"repository/wb_mnt_sync.go":                 1,
		"repository/wb_repo.go":                     2,
		"repository/weekly_report_rows.go":          1,
		"repository/weekly_report_rows_crud.go":     6,
		"repository/work_assignment_repo.go":        1,
		"repository/work_board_coop.go":             1,
		"repository/work_group_repo.go":             2,
		"repository/work_task_action.go":            6,
		"repository/work_task_progress.go":          1,
		"repository/work_task_project_link.go":      5,
		"repository/work_task_sites.go":             1,
		"service/approval/engine.go":                3,
		"service/approval/head.go":                  9,
		"service/approval/leave_approver.go":        1,
		"service/approval/policy.go":                3,
		"service/leaveapp/service.go":               3,
		"service/leaveledger/service.go":            1,
		"service/leaveledger/view.go":               3,
	},
	"set": map[string]int{
		"repository/account_lifecycle.go":           1,
		"repository/as_project_link.go":             1,
		"repository/company_weekly_activity_tag.go": 2,
		"repository/company_weekly_close.go":        1,
		"repository/company_weekly_reports.go":      1,
		"repository/item_template.go":               1,
		"repository/milestone.go":                   2,
		"repository/org_admin_login.go":             1,
		"repository/org_export.go":                  10,
		"repository/org_migrate.go":                 2,
		"repository/org_repo.go":                    1,
		"repository/org_unassigned.go":              2,
		"repository/project_equip_cat_import.go":    1,
		"repository/project_equip_repo.go":          2,
		"repository/project_orgs.go":                3,
		"repository/project_phase_merge.go":         2,
		"repository/user_repo.go":                   3,
		"repository/wb_mnt_sync.go":                 2,
		"repository/wb_repo.go":                     1,
		"repository/weekly_report_rows_crud.go":     2,
		"repository/work_task_action.go":            1,
		"repository/work_task_org_fix.go":           2,
		"repository/work_task_project_link.go":      1,
		"service/approval/head.go":                  4,
		"service/approval/policy.go":                1,
		"service/leaveledger/service.go":            4,
	},
	"lib": map[string]int{
		"handler/auth.go":                       1,
		"handler/coop.go":                       1,
		"handler/customer.go":                   1,
		"handler/inspection_product.go":         4,
		"handler/login_help.go":                 1,
		"handler/mnt_site_bulk.go":              1,
		"handler/mnt_site_region.go":            1,
		"handler/nav_exec.go":                   1,
		"handler/org.go":                        4,
		"handler/org_members.go":                1,
		"handler/project.go":                    4,
		"handler/project_equip.go":              3,
		"handler/project_filter.go":             1,
		"handler/sales_group_children.go":       1,
		"handler/stats_milestones.go":           1,
		"handler/work_group.go":                 1,
		"repository/as_admin_move.go":           1,
		"repository/as_repo.go":                 1,
		"repository/assignee_org_rule.go":       2,
		"repository/contract_import.go":         2,
		"repository/customer_provisional.go":    1,
		"repository/customer_repo.go":           1,
		"repository/inspection_product.go":      2,
		"repository/maintenance_repo.go":        2,
		"repository/mnt_site_region.go":         1,
		"repository/org_migrate.go":             1,
		"repository/org_sql.go":                 2,
		"repository/project_seed.go":            1,
		"repository/quick_quote.go":             2,
		"repository/sales_quotes.go":            1,
		"repository/user_repo.go":               2,
		"repository/wb_repo.go":                 1,
		"repository/weekly_report_rows_crud.go": 1,
		"repository/work_group_repo.go":         1,
	},
}

// 95-284 §4.4: 동기화(wb_*sync*) 파일은 기존 행의 org_id 를 쓰지 않는다 — set 은 4.4 에서 0 이 된다.
func TestOrgRuleStaticRatchet(t *testing.T) {
	counts := map[string]map[string]int{"cmp": {}, "set": {}, "lib": {}}
	for _, root := range []string{".", "../handler", "../service"} {
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			rel := filepath.ToSlash(filepath.Clean(filepath.Join("repository", p)))
			if strings.HasPrefix(p, "..") {
				rel = filepath.ToSlash(strings.TrimPrefix(filepath.Clean(p), "../"))
			}
			if orgStaticExempt[rel] {
				return nil
			}
			b, rerr := os.ReadFile(p)
			if rerr != nil {
				return nil
			}
			for k, re := range orgStaticPats {
				if n := len(re.FindAll(b, -1)); n > 0 {
					counts[k][rel] = n
				}
			}
			return nil
		})
	}
	for k, base := range orgStaticBaseline {
		for f, n := range counts[k] {
			if n > base[f] {
				t.Errorf("[%s] %s: %d건 (baseline %d) — orgrule 을 쓰거나 규칙 파일로 옮기세요", k, f, n, base[f])
			}
		}
		for f, n := range base {
			if counts[k][f] < n {
				t.Logf("[%s] %s: %d -> %d (baseline 을 낮출 수 있음)", k, f, n, counts[k][f])
			}
		}
	}
}
