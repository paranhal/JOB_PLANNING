package handler

import (
	"net/url"
	"sort"
	"strings"
	"time"

	"customer-support/internal/model"
	"customer-support/internal/service"
)

// 주·월 요약·칸반 임시안(지시서 §5-B). 정의를 바꿀 때는 이 파일만 고친다.

const (
	boardViewSummary = "summary"

	summaryKindAdm   = "adm"
	summaryKindAS    = "as"
	summaryKindMnt   = "mnt"
	summaryKindWork  = "work"
	summaryKindSales = "sales"
)

var boardSummaryKindOrder = []string{summaryKindAdm, summaryKindAS, summaryKindMnt, summaryKindWork, summaryKindSales}

var boardSummaryKindLabel = map[string]string{
	summaryKindAdm:   "행정/지원",
	summaryKindAS:    "AS",
	summaryKindMnt:   "정기점검",
	summaryKindWork:  "작업",
	summaryKindSales: "영업",
}

type boardSummaryCard struct {
	Key     string
	Title   string
	IsToday bool
	Rows    []boardSummaryRow
}

type boardSummaryRow struct {
	Key   string
	Label string
	N     int
	Done  int
	Total int
	Items []boardSummaryItem // 95-283: 이 건수에 들어간 업무(건수와 같은 판정에서 함께 담는다)
}

// boardSummaryItem 95-283: 요약 건수를 눌렀을 때 목록 팝업의 한 줄. 같은 업무가 두 카드에 들어가지 않는다.
type boardSummaryItem struct {
	Key       string
	Kind      string
	Title     string
	Date      string // 표시용 날짜(시간 포함 가능)
	SortKey   string // 날짜·시간순 정렬용
	Assignee  string
	Reassign  bool // 담당이 조직 밖 → 「담당 재배정 필요」
	StatusKey string
	Status    string
	DelayDays int
	Done      bool
	Href      string // 전체 화면으로 열기(새 탭)
	EmbedHref string // 2단계 팝업(iframe) 주소. 비어 있으면 팝업으로 열 수 없다
}

// AllItems 카드의 모든 행 Items 를 합친 「전체」 목록. 지연 카드는 지연일 내림차순, 나머지는 날짜·시간순.
func (c boardSummaryCard) AllItems() []boardSummaryItem {
	var out []boardSummaryItem
	for _, r := range c.Rows {
		out = append(out, r.Items...)
	}
	sortSummaryItems(out, c.Key == "delay")
	return out
}

func sortSummaryItems(items []boardSummaryItem, delay bool) {
	sort.SliceStable(items, func(i, j int) bool {
		if delay && items[i].DelayDays != items[j].DelayDays {
			return items[i].DelayDays > items[j].DelayDays
		}
		if items[i].SortKey != items[j].SortKey {
			return items[i].SortKey < items[j].SortKey
		}
		return items[i].Title < items[j].Title
	})
}

// summaryEmbedHref 업무 종류별 2단계 팝업 주소. embed(HideNav·읽기 전용)를 지원하는 화면만 쓴다.
//
//	AS 접수            /as/:id?embed=1
//	정기점검 방문       /maintenance/visits/:id?embed=1
//	행정·지원·영업·작업(하부작업·project_work 포함)  /workboard/tasks/:id?embed=1  (조치 화면은 embed 미지원이라 읽기용 상세로 대체)
//	ext: 등 상세 없음   빈 값(링크 없이 제목만)
func summaryEmbedHref(t model.WorkTask) string {
	src, sid := strings.TrimSpace(t.SourceType), strings.TrimSpace(t.SourceID)
	switch {
	case src == model.WBSourceAS && sid != "":
		return model.ASEmbedHref(sid)
	case src == model.WBSourceMaintenance && sid != "":
		return "/maintenance/visits/" + sid + "?embed=1"
	}
	if id := strings.TrimSpace(t.TaskID); id != "" && !strings.HasPrefix(id, "ext:") {
		return "/workboard/tasks/" + id + "?embed=1"
	}
	return ""
}

func newBoardSummaryItem(it boardItem, kind string) boardSummaryItem {
	date := strings.TrimSpace(it.DateLabel)
	if t := strings.TrimSpace(it.TimeLabel); t != "" {
		date += " " + t
	}
	sortDay := model.NormalizeAppDate(it.PlaceDate)
	if sortDay == "" {
		sortDay = model.NormalizeAppDate(it.Task.WorkDate)
	}
	if sortDay == "" {
		sortDay = model.NormalizeAppDate(it.Task.DueDate)
	}
	name := strings.TrimSpace(it.AssigneeName)
	if it.AssigneeReassign {
		name = "담당 재배정 필요"
	}
	return boardSummaryItem{
		Key: it.DedupKey, Kind: kind, Title: it.Task.Title, Date: date,
		SortKey: sortDay + " " + strings.TrimSpace(it.Task.StartTime), Assignee: name, Reassign: it.AssigneeReassign,
		StatusKey: it.Status.Key, Status: it.Status.Label, DelayDays: it.OverdueDays, Done: boardItemDone(it),
		Href: it.Href, EmbedHref: summaryEmbedHref(it.Task),
	}
}

type boardSummary struct {
	Period      bool
	PrevLabel   string
	WorkLabel   string
	PrevWorkday string
	Cards       []boardSummaryCard
}

func boardPrevWorkday(day string) string {
	t, err := time.ParseInLocation(dateLayout, strings.TrimSpace(day), time.Local)
	if err != nil {
		t = time.Now()
	}
	got, _ := service.PrevWorkday(t, nil, "", false)
	return got
}

func boardSummaryKindOf(t model.WorkTask) string {
	key := strings.TrimSpace(t.WorkType)
	if key == "" {
		key = strings.TrimSpace(t.SourceType)
	}
	switch key {
	case model.WBWorkAS:
		return summaryKindAS
	case model.WBWorkMaintenance:
		return summaryKindMnt
	case model.WBWorkProjectWork:
		return summaryKindWork
	case model.WBWorkSales, model.WBSourceSalesActivity:
		return summaryKindSales
	case model.WBWorkAdmin, model.WBWorkSupport:
		return summaryKindAdm
	default:
		return summaryKindAdm
	}
}

func boardItemDelayState(it boardItem, today string) model.TaskDelay {
	t := it.Task
	if strings.TrimSpace(t.DueDate) == "" {
		switch strings.TrimSpace(t.WorkType) {
		case model.WBWorkAS, model.WBWorkMaintenance:
			t.DueDate = t.WorkDate
		}
	}
	return model.TaskDelayState(t, today)
}

func skipBoardSummaryItem(t model.WorkTask) bool {
	if t.RecurrenceRole == model.RecurrenceRoleParent {
		return true
	}
	if strings.TrimSpace(t.Status) == model.WBTaskCancelled {
		return true
	}
	return false
}

func itemOnDay(it boardItem, day string) bool {
	day = model.NormalizeAppDate(day)
	if day == "" {
		return false
	}
	if model.NormalizeAppDate(it.PlaceDate) == day {
		return true
	}
	if model.NormalizeAppDate(it.Task.WorkDate) == day || model.NormalizeAppDate(it.Task.DueDate) == day {
		return true
	}
	if model.NormalizeAppDate(it.Task.CompleteDate) == day {
		return true
	}
	return model.TaskSpansDate(it.Task.WorkDate, it.Task.DueDate, day)
}

func itemInPeriod(it boardItem, from, toIncl string) bool {
	from = model.NormalizeAppDate(from)
	toIncl = model.NormalizeAppDate(toIncl)
	if from == "" || toIncl == "" {
		return false
	}
	d := model.NormalizeAppDate(it.PlaceDate)
	if d == "" {
		d = model.NormalizeAppDate(it.Task.WorkDate)
	}
	if d == "" {
		d = model.NormalizeAppDate(it.Task.DueDate)
	}
	if d == "" {
		d = model.NormalizeAppDate(it.Task.CompleteDate)
	}
	if d != "" && d >= from && d <= toIncl {
		return true
	}
	cur, err := time.ParseInLocation(dateLayout, from, time.Local)
	end, err2 := time.ParseInLocation(dateLayout, toIncl, time.Local)
	if err != nil || err2 != nil {
		return false
	}
	for !cur.After(end) {
		if model.TaskSpansDate(it.Task.WorkDate, it.Task.DueDate, cur.Format(dateLayout)) {
			return true
		}
		cur = cur.AddDate(0, 0, 1)
	}
	return false
}

func inProgressForSummary(it boardItem, today string) bool {
	st := strings.TrimSpace(it.Task.Status)
	if st == model.WBTaskInProgress || st == model.WBTaskHold || st == model.WBTaskTransfer || st == model.WBTaskReview || st == model.StatusPartialComplete || st == model.WBTaskWaitingFor {
		return true
	}
	w := model.NormalizeAppDate(it.Task.WorkDate)
	due := model.NormalizeAppDate(it.Task.DueDate)
	if w != "" && today != "" && w < today && due != "" && due >= today {
		return true
	}
	return false
}

func emptySummaryRows() []boardSummaryRow {
	out := make([]boardSummaryRow, 0, len(boardSummaryKindOrder))
	for _, k := range boardSummaryKindOrder {
		out = append(out, boardSummaryRow{Key: k, Label: boardSummaryKindLabel[k]})
	}
	return out
}

func bumpRow(rows []boardSummaryRow, kind string, done bool, item boardSummaryItem) {
	for i := range rows {
		if rows[i].Key != kind {
			continue
		}
		rows[i].N++
		rows[i].Total++
		if done {
			rows[i].Done++
		}
		rows[i].Items = append(rows[i].Items, item)
		return
	}
}

func buildBoardSummary(items []boardItem, view, from, to, today, prev string) boardSummary {
	period := view == boardViewWeek || view == boardViewMonth
	doneTitle, workTitle := "전일 완료", "오늘 업무"
	if period {
		doneTitle, workTitle = "기간 완료", "기간 업무"
	}
	cards := []boardSummaryCard{
		{Key: "done", Title: doneTitle, Rows: emptySummaryRows()},
		{Key: "prog", Title: "진행중", Rows: emptySummaryRows()},
		{Key: "today", Title: workTitle, IsToday: true, Rows: emptySummaryRows()},
		{Key: "delay", Title: "지연 업무", Rows: emptySummaryRows()},
	}
	seen := map[string]bool{}
	for _, it := range items {
		if skipBoardSummaryItem(it.Task) {
			continue
		}
		key := it.DedupKey
		if key == "" {
			key = taskDedupKey(it.Task)
		}
		if seen[key] {
			continue
		}
		kind := boardSummaryKindOf(it.Task)
		sumItem := newBoardSummaryItem(it, kind)
		sumItem.Key = key
		done := boardItemDone(it)
		completeDay := model.NormalizeAppDate(it.Task.CompleteDate)
		ds := boardItemDelayState(it, today)
		onToday := itemOnDay(it, today)
		if view == boardViewDay || view == boardViewSummary {
			onToday = itemOnDay(it, from)
		}
		inWin := true
		if period {
			inWin = itemInPeriod(it, from, to)
		}

		switch {
		case done && !period && completeDay == prev:
			seen[key] = true
			bumpRow(cards[0].Rows, kind, true, sumItem)
		case done && period && completeDay >= from && completeDay <= to:
			seen[key] = true
			bumpRow(cards[0].Rows, kind, true, sumItem)
		case !done && ds.Delayed:
			seen[key] = true
			bumpRow(cards[3].Rows, kind, false, sumItem)
		case !done && onToday && !period:
			seen[key] = true
			bumpRow(cards[2].Rows, kind, false, sumItem)
		case done && onToday && !period:
			seen[key] = true
			bumpRow(cards[2].Rows, kind, true, sumItem)
		case period && !done && inWin && !ds.Delayed:
			seen[key] = true
			if inProgressForSummary(it, today) && !onPeriodScheduled(it, from, to) {
				bumpRow(cards[1].Rows, kind, false, sumItem)
			} else {
				bumpRow(cards[2].Rows, kind, false, sumItem)
			}
		case period && done && inWin:
			seen[key] = true
			bumpRow(cards[2].Rows, kind, true, sumItem)
		case !done && inProgressForSummary(it, today):
			seen[key] = true
			bumpRow(cards[1].Rows, kind, false, sumItem)
		}
	}
	for ci := range cards {
		for ri := range cards[ci].Rows {
			sortSummaryItems(cards[ci].Rows[ri].Items, cards[ci].Key == "delay")
		}
	}
	return boardSummary{
		Period:      period,
		PrevLabel:   doneTitle,
		WorkLabel:   workTitle,
		PrevWorkday: prev,
		Cards:       cards,
	}
}

func onPeriodScheduled(it boardItem, from, to string) bool {
	d := model.NormalizeAppDate(it.PlaceDate)
	if d == "" {
		d = model.NormalizeAppDate(it.Task.WorkDate)
	}
	if d == "" {
		d = model.NormalizeAppDate(it.Task.DueDate)
	}
	return d >= from && d <= to
}

func uniqueBoardItems(items []boardItem) int {
	seen := map[string]bool{}
	n := 0
	for _, it := range items {
		if skipBoardSummaryItem(it.Task) {
			continue
		}
		key := it.DedupKey
		if key == "" {
			key = taskDedupKey(it.Task)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		n++
	}
	return n
}

func summaryCardTotal(c boardSummaryCard) int {
	n := 0
	for _, r := range c.Rows {
		if c.IsToday {
			n += r.Total
		} else {
			n += r.N
		}
	}
	return n
}

func boardKanbanMapDate(it model.WorkListItem, from, to, selected string) string {
	completeOn := model.NormalizeAppDate(it.CompleteDate)
	if completeOn != "" && completeOn >= from && completeOn <= to {
		return completeOn
	}
	sched := model.NormalizeAppDate(model.WorkItemScheduledDate(it))
	if sched != "" && sched >= from && sched <= to {
		return sched
	}
	if selected != "" {
		return selected
	}
	return from
}

func boardRangeView(period string) string {
	switch period {
	case boardRangeWeek:
		return boardViewWeek
	case boardRangeMonth:
		return boardViewMonth
	default:
		return boardViewDay
	}
}

func boardModeURL(display, period, date string, keep url.Values) string {
	k := cloneBoardQuery(keep)
	if period == boardRangeWeek || period == boardRangeMonth || display == boardDisplaySchedule {
		k.Set("range", period)
	} else {
		k.Del("range")
	}
	return boardURL(boardURLView(display, period), date, k)
}

// summaryPop 95-283: 목록 팝업 템플릿에 넘길 값.
func summaryPop(key, title string, items []boardSummaryItem) map[string]interface{} {
	return map[string]interface{}{"Key": key, "ID": strings.NewReplacer(" ", "-", "·", "-").Replace(key), "Title": title, "Items": items}
}
