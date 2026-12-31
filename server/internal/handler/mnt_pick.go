package handler

// PickRow 95-294 공통 선택 표(site_pick_table)의 한 행.
type PickRow struct {
	Key      string
	Cells    []string
	Checked  bool
	Disabled bool
	Group    string
	Link     string // 마지막 「계약」 열 주소
	// HasExtra 표에서만: 행마다 고르는 값(고객 선택)과 확인(신규 등록·주기 덮어쓰기).
	SelectName string
	Options    []PickOption
	Flags      []PickFlag
}

type PickOption struct{ Value, Label string }

type PickFlag struct{ Name, Value, Label string }
