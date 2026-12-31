package xlsximport

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestTemplateParseErrorFile(t *testing.T) {
	specs := []ColumnSpec{{Key: "name", Header: "사이트명", Required: true}, {Key: "sido", Header: "시·도", Required: true}, {Key: "note", Header: "비고"}}
	body, err := Template(specs, []CodeList{{Title: "시·도", Values: []string{"세종"}}})
	if err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.GetSheetList(); strings.Join(got, ",") != "입력,작성 안내,코드목록" {
		t.Fatalf("시트 %v", got)
	}
	_ = f.SetSheetRow(SheetInput, "A2", &[]string{"가나도서관", "세종", "메모"})
	_ = f.SetSheetRow(SheetInput, "A4", &[]string{"다라도서관", "", ""})
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	rows, err := Parse(&buf, specs)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].N != 2 || rows[0].Values["note"] != "메모" || len(rows[0].Errors) != 0 {
		t.Fatalf("행 %+v", rows)
	}
	if rows[1].N != 4 || strings.Join(rows[1].Errors, ",") != "시·도 없음" {
		t.Fatalf("필수 누락 %+v", rows[1])
	}
	bad, err := ErrorFile(specs, rows)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(bytes.NewReader(bad), specs)
	if err != nil || len(again) != 1 || again[0].Values["name"] != "다라도서관" {
		t.Fatalf("오류 파일 %+v %v", again, err)
	}
}
