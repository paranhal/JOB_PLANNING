package repository

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"customer-support/internal/model"
)

// 95-267: 업무 검색. 화면 필터(현재 기간)와 전체 기간 검색이 같은 일치 규칙(MatchTaskTerms)과
// 같은 조직 판정(workTaskVisibleOrgSQL)을 쓴다. 새 조직 SQL 을 만들지 않는다.

// TaskSearchScanMax 한 번에 읽는 후보 상한. 넘으면 최근 일자순으로 잘린다.
const TaskSearchScanMax = 5000

// TaskSearchFilter 전체 기간 검색 조건. 상태·담당자·지연 판정과 개인/팀 범위는 핸들러가 보드와 같은 함수로 적용한다.
type TaskSearchFilter struct {
	OrgID     string
	Terms     []string
	WorkType  string // "" | as | maintenance | project_work | admin | sales | other
	ProjectID string
	From, To  string // YYYY-MM-DD, 빈 값은 제한 없음
	Limit     int    // 0 이면 TaskSearchScanMax
}

// TaskSearchHay 한 업무의 검색 대상 문자열 묶음. 일치 판정은 이것만 본다(순수 함수 테스트용).
type TaskSearchHay struct {
	TaskID      string
	Title       string
	Description string
	Customer    string
	Sites       string
	Project     string
	Assignees   []string
	ASNumber    string
}

var searchWTNoHyphen = regexp.MustCompile(`^wt(\d+)$`)

// ParseSearchTerms 공백으로 나눈 단어. 소문자·앞뒤 공백 제거, 중복 제거. 빈 입력은 nil(= 전체).
func ParseSearchTerms(q string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.Fields(q) {
		w = strings.ToLower(strings.TrimSpace(w))
		if m := searchWTNoHyphen.FindStringSubmatch(w); m != nil {
			w = "wt-" + m[1]
		}
		if w == "" || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return out
}

func isChoRune(r rune) bool { return r >= 'ㄱ' && r <= 'ㅎ' }

// IsChoTerm 초성만으로 된 검색어(예: ㄱㄴㅊ).
func IsChoTerm(t string) bool {
	if t == "" {
		return false
	}
	for _, r := range t {
		if !isChoRune(r) {
			return false
		}
	}
	return true
}

var choTable = []rune("ㄱㄲㄴㄷㄸㄹㅁㅂㅃㅅㅆㅇㅈㅉㅊㅋㅌㅍㅎ")

// ChoSung 한글 음절의 초성만 이어 붙인다(한글이 아닌 글자는 건너뛴다).
func ChoSung(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0xAC00 && r <= 0xD7A3 {
			b.WriteRune(choTable[int(r-0xAC00)/588])
		}
	}
	return b.String()
}

// MatchTaskTerms 모든 단어가 일치해야 true(AND). 빈 단어 목록은 전체 일치.
// 초성 단어는 기관명·사이트명에만 적용한다.
func MatchTaskTerms(h TaskSearchHay, terms []string) bool {
	if len(terms) == 0 {
		return true
	}
	fields := []string{h.TaskID, h.Title, h.Description, h.Customer, h.Sites, h.Project, h.ASNumber}
	fields = append(fields, h.Assignees...)
	lower := make([]string, 0, len(fields))
	for _, f := range fields {
		lower = append(lower, strings.ToLower(f))
	}
	for _, t := range terms {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" {
			continue
		}
		ok := false
		for _, f := range lower {
			if strings.Contains(f, t) {
				ok = true
				break
			}
		}
		if !ok && IsChoTerm(t) {
			ok = strings.Contains(ChoSung(h.Customer), t) || strings.Contains(ChoSung(h.Sites), t)
		}
		if !ok {
			return false
		}
	}
	return true
}

func searchLike(t string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(t) + "%"
}

// taskSearchWhere 단어마다 (필드 OR …) 를 만들어 AND 로 잇는다. 초성 단어는 SQL 로 줄일 수 없어 건너뛴다
// (최종 판정은 MatchTaskTerms). SQL 은 항상 MatchTaskTerms 의 상위 집합이다.
func taskSearchWhere(terms []string) (string, []interface{}) {
	var sb strings.Builder
	var args []interface{}
	for _, t := range terms {
		if IsChoTerm(t) {
			continue
		}
		like := searchLike(t)
		sb.WriteString(` AND (
			LOWER(t.task_id) LIKE ? ESCAPE '\' OR LOWER(t.title) LIKE ? ESCAPE '\' OR LOWER(COALESCE(t.description,'')) LIKE ? ESCAPE '\'
			OR LOWER(COALESCE(c.org_name,'')) LIKE ? ESCAPE '\' OR LOWER(COALESCE(t.customer_name,'')) LIKE ? ESCAPE '\'
			OR LOWER(COALESCE(p.name,'')) LIKE ? ESCAPE '\' OR LOWER(COALESCE(t.assignee,'')) LIKE ? ESCAPE '\'
			OR EXISTS (SELECT 1 FROM work_task_members m WHERE m.task_id=t.task_id AND LOWER(m.assignee) LIKE ? ESCAPE '\')
			OR EXISTS (SELECT 1 FROM work_task_sites s JOIN customers sc ON sc.customer_id=s.customer_id
			           LEFT JOIN customers sp ON sp.customer_id=sc.parent_customer_id
			           WHERE s.task_id=t.task_id AND (LOWER(sc.org_name) LIKE ? ESCAPE '\' OR LOWER(COALESCE(sp.org_name,'')) LIKE ? ESCAPE '\'))
			OR EXISTS (SELECT 1 FROM as_receipts a WHERE t.source_type IN ('as','as_work') AND a.as_id=t.source_id AND LOWER(COALESCE(a.as_number,'')) LIKE ? ESCAPE '\')
		)`)
		for i := 0; i < 11; i++ {
			args = append(args, like)
		}
	}
	return sb.String(), args
}

func taskSearchTypeSQL(kind string) string {
	switch strings.TrimSpace(kind) {
	case "as":
		return ` AND t.work_type='as'`
	case "maintenance":
		return ` AND t.work_type='maintenance'`
	case "project_work":
		return ` AND t.work_type='project_work'`
	case "admin":
		return ` AND t.work_type IN ('admin','support')`
	case "sales":
		return ` AND t.work_type='sales'`
	case "other":
		return ` AND COALESCE(t.work_type,'') NOT IN ('as','maintenance','project_work','admin','support','sales')`
	}
	return ""
}

const taskSearchDateSQL = `COALESCE(NULLIF(TRIM(t.work_date),''), NULLIF(TRIM(t.due_date),''), NULLIF(TRIM(t.receipt_date),''), substr(COALESCE(t.created_at,''),1,10))`

// SearchTasks 조직 판정(workTaskVisibleOrgSQL)과 검색어로 후보를 모아 최근 일자순으로 돌려준다.
// 취소·반복 부모·테스트 업무(업무 또는 사업이 is_test)는 제외한다. 상태·담당자·지연 판정, 개인/팀 범위, 담당 재배정 가림은 호출 측(핸들러).
// 두 번째 반환값은 일치 판정에 쓴 검색 대상 문자열(업무 ID 키).
func (r *WBRepo) SearchTasks(f TaskSearchFilter) ([]model.WorkTask, map[string]TaskSearchHay, error) {
	limit := f.Limit
	if limit <= 0 || limit > TaskSearchScanMax {
		limit = TaskSearchScanMax
	}
	where := `
		WHERE COALESCE(t.recurrence_role,'') != 'parent'
		  AND COALESCE(t.status,'') != 'cancelled'
		  AND COALESCE(t.is_test,0)=0
		  AND (TRIM(COALESCE(t.project_id,''))='' OR COALESCE(p.is_test,0)=0)`
	var args []interface{}
	orgFrag, orgArgs := workTaskVisibleOrgSQL("t", f.OrgID)
	where += orgFrag
	args = append(args, orgArgs...)
	tw, ta := taskSearchWhere(f.Terms)
	where += tw
	args = append(args, ta...)
	where += taskSearchTypeSQL(f.WorkType)
	if s := strings.TrimSpace(f.ProjectID); s != "" {
		where += ` AND t.project_id=?`
		args = append(args, s)
	}
	if s := strings.TrimSpace(f.From); s != "" {
		where += ` AND ` + taskSearchDateSQL + ` >= ?`
		args = append(args, s)
	}
	if s := strings.TrimSpace(f.To); s != "" {
		where += ` AND ` + taskSearchDateSQL + ` <= ?`
		args = append(args, s)
	}
	order := ` ORDER BY ` + taskSearchDateSQL + ` DESC, t.task_id DESC LIMIT ?`
	args = append(args, limit)
	tasks, err := r.listStoredTasks(where+order, args...)
	if err != nil {
		return nil, nil, err
	}
	hays, err := r.TaskSearchHays(tasks)
	if err != nil {
		return nil, nil, err
	}
	out := tasks[:0:0]
	for _, t := range tasks {
		if MatchTaskTerms(hays[t.TaskID], f.Terms) {
			out = append(out, t)
		}
	}
	return out, hays, nil
}

// TaskSearchHays 업무들의 검색 대상 문자열을 모은다(참여자 이름·사이트 전체 이름·AS 접수번호 포함).
func (r *WBRepo) TaskSearchHays(tasks []model.WorkTask) (map[string]TaskSearchHay, error) {
	out := make(map[string]TaskSearchHay, len(tasks))
	ids := make([]string, 0, len(tasks))
	var asIDs []string
	for _, t := range tasks {
		ids = append(ids, t.TaskID)
		if (t.SourceType == model.WBSourceAS || t.SourceType == model.WBSourceASWork) && strings.TrimSpace(t.SourceID) != "" {
			asIDs = append(asIDs, t.SourceID)
		}
	}
	members, err := r.ListMembersByTaskIDs(ids)
	if err != nil {
		return nil, err
	}
	sites, err := r.taskSiteNamesByTaskIDs(ids)
	if err != nil {
		return nil, err
	}
	asNo, err := r.asNumbersByIDs(asIDs)
	if err != nil {
		return nil, err
	}
	for _, t := range tasks {
		h := TaskSearchHay{
			TaskID: t.TaskID, Title: t.Title, Description: t.Description,
			Customer: t.OrgName, Sites: sites[t.TaskID], Project: t.ProjectName,
			ASNumber: asNo[t.SourceID],
		}
		if a := strings.TrimSpace(t.Assignee); a != "" {
			h.Assignees = append(h.Assignees, a)
		}
		for _, m := range members[t.TaskID] {
			if a := strings.TrimSpace(m.Assignee); a != "" {
				h.Assignees = append(h.Assignees, a)
			}
		}
		out[t.TaskID] = h
	}
	return out, nil
}

// HideAssignees 담당 재배정 표시로 이름을 감춘 업무는 담당자 이름으로 일치시키지 않는다(감춘 이름이 검색으로 드러나는 것을 막는다).
func (h TaskSearchHay) HideAssignees() TaskSearchHay {
	h.Assignees = nil
	return h
}

func searchInClause(ids []string) (string, []interface{}) {
	ph := make([]string, len(ids))
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	return strings.Join(ph, ","), args
}

func searchUniqueIDs(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

const searchChunk = 500

func (r *WBRepo) taskSiteNamesByTaskIDs(ids []string) (map[string]string, error) {
	out := map[string]string{}
	ids = searchUniqueIDs(ids)
	for i := 0; i < len(ids); i += searchChunk {
		end := i + searchChunk
		if end > len(ids) {
			end = len(ids)
		}
		ph, args := searchInClause(ids[i:end])
		rows, err := r.db.Query(`
			SELECT w.task_id, c.org_name, COALESCE(p.org_name,'')
			FROM work_task_sites w
			JOIN customers c ON c.customer_id=w.customer_id
			LEFT JOIN customers p ON p.customer_id=c.parent_customer_id
			WHERE w.task_id IN (`+ph+`)`, args...)
		if err != nil {
			if strings.Contains(err.Error(), "no such table") {
				return out, nil
			}
			return nil, err
		}
		for rows.Next() {
			var id, name, parent string
			if err := rows.Scan(&id, &name, &parent); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] += " " + name + " " + parent
		}
		rows.Close()
	}
	for k, v := range out {
		out[k] = strings.TrimSpace(v)
	}
	return out, nil
}

func (r *WBRepo) asNumbersByIDs(ids []string) (map[string]string, error) {
	out := map[string]string{}
	ids = searchUniqueIDs(ids)
	for i := 0; i < len(ids); i += searchChunk {
		end := i + searchChunk
		if end > len(ids) {
			end = len(ids)
		}
		ph, args := searchInClause(ids[i:end])
		rows, err := r.db.Query(`SELECT as_id, COALESCE(as_number,'') FROM as_receipts WHERE as_id IN (`+ph+`)`, args...)
		if err != nil {
			if strings.Contains(err.Error(), "no such table") {
				return out, nil
			}
			return nil, err
		}
		for rows.Next() {
			var id, no string
			if err := rows.Scan(&id, &no); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = no
		}
		rows.Close()
	}
	return out, nil
}

// TaskSearchSnippet 내용(메모)에서 첫 일치 주변 일부를 한 줄로 돌려준다. 일치가 없으면 "".
func TaskSearchSnippet(desc string, terms []string, width int) string {
	desc = strings.Join(strings.Fields(desc), " ")
	if desc == "" || len(terms) == 0 {
		return ""
	}
	if width <= 0 {
		width = 30
	}
	lower := strings.ToLower(desc)
	best := -1
	for _, t := range terms {
		if t == "" || IsChoTerm(t) {
			continue
		}
		if i := strings.Index(lower, t); i >= 0 && (best < 0 || i < best) {
			best = i
		}
	}
	if best < 0 {
		return ""
	}
	runes := []rune(desc)
	pos := utf8.RuneCountInString(lower[:best])
	from, to := pos-width, pos+width
	pre, post := "…", "…"
	if from <= 0 {
		from, pre = 0, ""
	}
	if to >= len(runes) {
		to, post = len(runes), ""
	}
	return pre + string(runes[from:to]) + post
}

// SortTaskIDs 테스트·진단용: 업무 ID 정렬.
func SortTaskIDs(ts []model.WorkTask) []string {
	ids := make([]string, 0, len(ts))
	for _, t := range ts {
		ids = append(ids, t.TaskID)
	}
	sort.Strings(ids)
	return ids
}

// TaskSearchHaysByIDs 업무 ID 들의 검색 대상 문자열(칸반 카드 필터용). 읽지 못하면 빈 맵.
func (r *WBRepo) TaskSearchHaysByIDs(ids []string) map[string]TaskSearchHay {
	ids = searchUniqueIDs(ids)
	var tasks []model.WorkTask
	for i := 0; i < len(ids); i += searchChunk {
		end := i + searchChunk
		if end > len(ids) {
			end = len(ids)
		}
		ph, args := searchInClause(ids[i:end])
		got, err := r.listStoredTasks(` WHERE t.task_id IN (`+ph+`)`, args...)
		if err != nil {
			return map[string]TaskSearchHay{}
		}
		tasks = append(tasks, got...)
	}
	hays, err := r.TaskSearchHays(tasks)
	if err != nil {
		return map[string]TaskSearchHay{}
	}
	return hays
}
