package handler

import (
	"fmt"
	"strings"

	"customer-support/internal/model"
)

type meetingStatItem struct {
	model.WorkListItem
	Date string
	Kind string
	Site string
	Done bool
}

type meetingStatBox struct {
	Key   string
	Label string
	Line  string
	Done  int
	Total int
	Rate  string
	Items []meetingStatItem
}

var meetingStatBoxMeta = []struct {
	Key, Label string
}{
	{"mnt", "정기점검 방문"},
	{"as", "AS 방문/완료"},
	{"work", "작업 방문"},
	{"admin", "행정/지원 업무"},
	{"sales", "영업"},
}

func meetingStatBoxKey(prefix string) string {
	switch strings.TrimSpace(prefix) {
	case model.WorkPrefixMaintenance:
		return "mnt"
	case model.WorkPrefixAS:
		return "as"
	case model.WorkPrefixProjectWork:
		return "work"
	case model.WorkPrefixSales:
		return "sales"
	default:
		return "admin"
	}
}

func workListItemDone(it model.WorkListItem) bool {
	st := strings.TrimSpace(it.MappedStatus)
	if st == "" {
		st = model.MapASStatusToWB(it.Status)
	}
	return st == model.WBTaskComplete
}

func meetingStatLine(key string, done, total int) string {
	switch key {
	case "mnt":
		return fmt.Sprintf("완료 %d / 총 %d건", done, total)
	case "as":
		return fmt.Sprintf("방문 %d · 완료 %d", total, done)
	default:
		return fmt.Sprintf("%d건 · 완료 %d", total, done)
	}
}

func buildMeetingProjectStatBoxes(items []model.WorkListItem) []meetingStatBox {
	out := make([]meetingStatBox, len(meetingStatBoxMeta))
	idx := map[string]int{}
	for i, m := range meetingStatBoxMeta {
		out[i] = meetingStatBox{Key: m.Key, Label: m.Label, Rate: model.SiteCheckRateLabel(0, 0)}
		idx[m.Key] = i
	}
	for _, it := range items {
		k := meetingStatBoxKey(it.Prefix)
		i := idx[k]
		done := workListItemDone(it)
		site := strings.TrimSpace(it.OrgName)
		out[i].Items = append(out[i].Items, meetingStatItem{
			WorkListItem: it,
			Date:         model.WorkItemScheduledDate(it),
			Kind:         model.WorkPrefixLabel(it.Prefix),
			Site:         site,
			Done:         done,
		})
		out[i].Total++
		if done {
			out[i].Done++
		}
	}
	for i := range out {
		out[i].Rate = model.SiteCheckRateLabel(out[i].Done, out[i].Total)
		out[i].Line = meetingStatLine(out[i].Key, out[i].Done, out[i].Total)
	}
	return out
}

func attachMeetingProjectStatBoxes(groups []meetingProjectGroup) {
	for i := range groups {
		groups[i].StatBoxes = buildMeetingProjectStatBoxes(groups[i].Items)
	}
}

func meetingKindSummary(items []model.WorkListItem) string {
	var mnt, as, work, admin, sales int
	for _, it := range items {
		switch meetingStatBoxKey(it.Prefix) {
		case "mnt":
			mnt++
		case "as":
			as++
		case "work":
			work++
		case "sales":
			sales++
		default:
			admin++
		}
	}
	return fmt.Sprintf("정기점검 %d · AS %d · 작업 %d · 행정/지원 %d · 영업 %d", mnt, as, work, admin, sales)
}

func meetingUnlinkedKindLine(items []model.WorkListItem) string {
	var mnt, as, gen int
	for _, it := range items {
		switch meetingStatBoxKey(it.Prefix) {
		case "mnt":
			mnt++
		case "as":
			as++
		default:
			gen++
		}
	}
	return fmt.Sprintf("정기점검 %d · AS %d · 일반 %d", mnt, as, gen)
}

// meetingBoxesFromFacts 공용 집계(CollectWeeklyFacts) 박스를 업무 회의 박스로 옮긴다. 건수·목록이 주간 업무 보고서와 같다.
func meetingBoxesFromFacts(boxes []model.CompanyWeeklyStatBox) []meetingStatBox {
	out := make([]meetingStatBox, len(meetingStatBoxMeta))
	byKey := map[string]model.CompanyWeeklyStatBox{}
	for _, b := range boxes {
		byKey[b.Key] = b
	}
	for i, m := range meetingStatBoxMeta {
		b := byKey[m.Key]
		box := meetingStatBox{Key: m.Key, Label: m.Label, Done: b.Done, Total: b.Total}
		for _, it := range b.Items {
			prefix := factPrefix(m.Key, it.WorkType)
			mapped := model.WBTaskWaiting
			if it.Done {
				mapped = model.WBTaskComplete
			}
			wl := model.WorkListItem{
				Prefix: prefix, RefID: it.ID, Title: it.Title, OrgName: it.Site, Assignee: it.Assignee,
				Status: it.Status, StatusLabel: it.Status, MappedStatus: mapped, Href: it.Href, ScheduledDate: it.Date,
				ProjectID: it.ProjectID,
			}
			box.Items = append(box.Items, meetingStatItem{WorkListItem: wl, Date: it.Date, Kind: model.WorkPrefixLabel(prefix), Site: strings.TrimSpace(it.Site), Done: it.Done})
		}
		box.Rate = model.SiteCheckRateLabel(box.Done, box.Total)
		box.Line = meetingStatLine(m.Key, box.Done, box.Total)
		out[i] = box
	}
	return out
}

func factPrefix(boxKey, workType string) string {
	switch boxKey {
	case "mnt":
		return model.WorkPrefixMaintenance
	case "as":
		return model.WorkPrefixAS
	case "work":
		return model.WorkPrefixProjectWork
	case "sales":
		return model.WorkPrefixSales
	}
	if strings.TrimSpace(workType) == model.WBWorkSupport {
		return model.WorkPrefixSupport
	}
	return model.WorkPrefixGeneral
}

func boxesTotal(boxes []meetingStatBox) int {
	n := 0
	for _, b := range boxes {
		n += b.Total
	}
	return n
}
