package repository

import (
	"regexp"
	"strconv"
	"strings"

	"customer-support/internal/model"
)

// 95-270 5-2: 주간보고 줄 문구 = 「업무명 — 업무 내용 첫 줄 요약(40자 내외)」. 업무명이 내용과 같으면 업무명만 쓴다.
// 합침(95-205)은 이렇게 만든 문구가 같을 때만 일어나므로, 같은 업무명이라도 내용이 다르면 별도 줄이 된다.

const weeklySummaryMax = 40

var weeklyListMarker = regexp.MustCompile(`^(?:[-*•·ㆍ▪▶○●]+|\(?\d{1,2}[.)]|[①-⑩])\s*`)

// weeklyContentSummary 업무 내용에서 첫 의미 있는 줄을 골라 목록 기호를 떼고 40자(룬)로 줄인다.
func weeklyContentSummary(desc string) string {
	for _, ln := range strings.Split(strings.ReplaceAll(desc, "\r", ""), "\n") {
		s := strings.Join(strings.Fields(ln), " ")
		s = strings.TrimSpace(weeklyListMarker.ReplaceAllString(s, ""))
		if s == "" {
			continue
		}
		if rs := []rune(s); len(rs) > weeklySummaryMax {
			s = strings.TrimSpace(string(rs[:weeklySummaryMax])) + "…"
		}
		return s
	}
	return ""
}

// weeklyLineText 업무명 + 내용 요약. 내용이 없거나 업무명과 같으면 업무명만.
func weeklyLineText(title, desc string) string {
	title = strings.Join(strings.Fields(title), " ")
	sum := weeklyContentSummary(desc)
	if sum == "" || normWeeklyTitle(sum) == normWeeklyTitle(title) || strings.Contains(normWeeklyTitle(title), normWeeklyTitle(sum)) {
		return title
	}
	return title + " — " + sum
}

// taskDescriptions 업무 ID → 업무 내용. 없는 ID는 맵에 없다.
func (r *StatsRepo) taskDescriptions(ids []string) map[string]string {
	out := map[string]string{}
	ids = uniqueNonEmpty(ids)
	for start := 0; start < len(ids); start += 400 {
		end := start + 400
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		args := make([]interface{}, 0, len(chunk))
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := r.db.Query(`SELECT task_id, COALESCE(description,'') FROM work_tasks WHERE task_id IN (`+lookupPlaceholders(len(chunk))+`)`, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id, d string
			if rows.Scan(&id, &d) == nil {
				out[id] = d
			}
		}
		rows.Close()
	}
	return out
}

// taggedTaskLine 분류(활동 태그) 업무 한 건. 같은 문구는 기간·횟수를 붙여 1줄로 합친다.
type taggedTaskLine struct {
	ID, Text, Date string
}

// groupTaggedTaskLines 문구(정규화)가 같은 건을 1줄로 합친다. 대표 키는 첫 건의 task:ID.
// done=true 이면 「(12/7~12/11, 3회)」, 아니면 「(3회)」를 붙인다. 한 건이면 그대로.
func groupTaggedTaskLines(in []taggedTaskLine, done bool) []keyedLine {
	type grp struct {
		first taggedTaskLine
		dates []string
		n     int
	}
	var order []string
	bag := map[string]*grp{}
	for _, t := range in {
		k := normWeeklyTitle(t.Text)
		g, ok := bag[k]
		if !ok {
			g = &grp{first: t}
			bag[k] = g
			order = append(order, k)
		}
		g.n++
		if d := firstISODay(t.Date); d != "" {
			g.dates = append(g.dates, d)
		}
	}
	out := make([]keyedLine, 0, len(order))
	for _, k := range order {
		g := bag[k]
		text := g.first.Text
		if g.n > 1 {
			suffix := strconv.Itoa(g.n) + "회"
			if done {
				if rg := formatWorkDateRange(g.dates); rg != "" {
					suffix = rg + ", " + suffix
				}
			}
			text += "(" + suffix + ")"
		}
		out = append(out, keyedLine{Key: lineKey("task", g.first.ID), Text: text})
	}
	return out
}

var _ = model.ScopeWorkAS
