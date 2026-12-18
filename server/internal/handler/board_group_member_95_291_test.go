package handler

import (
	"testing"

	"customer-support/internal/model"
)

// 95-291: 업무 그룹으로 넣은 AS·업무는 구성원마다 카드가 있고, 일정표에서도 구성원마다 보인다.
func TestGroupMemberCardsKeepOwnDedupKey(t *testing.T) {
	main := model.WorkTask{SourceType: model.WBSourceAS, SourceID: "R1"}
	member := model.WorkTask{SourceType: model.WBSourceAS, SourceID: "R1", SourceRole: "member:USR-2"}
	other := model.WorkTask{SourceType: model.WBSourceAS, SourceID: "R1", SourceRole: "member:USR-3"}
	if taskDedupKey(main) == taskDedupKey(member) || taskDedupKey(member) == taskDedupKey(other) {
		t.Fatalf("구성원 카드 키가 겹침: %s %s %s", taskDedupKey(main), taskDedupKey(member), taskDedupKey(other))
	}
	grp := model.WorkTask{SourceType: model.WBSourceWorkGroup, SourceID: "WT-1", SourceRole: "member:USR-2"}
	grp2 := model.WorkTask{SourceType: model.WBSourceWorkGroup, SourceID: "WT-1", SourceRole: "member:USR-3"}
	if taskDedupKey(grp) == taskDedupKey(grp2) {
		t.Fatal("그룹 업무 구성원끼리 키가 겹침")
	}
	// 같은 AS 의 일반 업무는 여전히 한 장
	if taskDedupKey(main) != "as:R1" {
		t.Fatalf("원 업무 키 %s", taskDedupKey(main))
	}
	// 카드(WBCard) 키도 같다
	cm := model.WBCard{Kind: "task", Category: model.WBSourceAS, SourceHref: "/as/R1/action", TaskID: "WT-2", SourceRole: "member:USR-2"}
	cp := model.WBCard{Kind: "task", Category: model.WBSourceAS, SourceHref: "/as/R1/action", TaskID: "WT-1"}
	if cardDedupKey(cm) == cardDedupKey(cp) {
		t.Fatalf("카드 키가 겹침: %s", cardDedupKey(cm))
	}
}
