// Package xlsximport 열 정의 하나로 양식 생성·해석·오류 파일을 만든다(95-294).
package xlsximport

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/xuri/excelize/v2"
)

const (
	SheetInput = "입력"
	sheetHelp  = "작성 안내"
	sheetCodes = "코드목록"
	// MaxRows 한 번에 읽는 행 상한.
	MaxRows = 3000
)

// ColumnSpec 열 하나. Required 면 머리글에 * 가 붙고, 비어 있는 행은 데이터로 보지 않는다.
type ColumnSpec struct {
	Key, Header string
	Required    bool
	Validate    func(string) error
	Example     string
	Help        string
}

// CodeList 코드목록 시트의 한 열.
type CodeList struct {
	Title  string
	Values []string
}

// Row 해석한 한 행. Errors 가 있으면 등록 대상에서 뺀다.
type Row struct {
	N      int               `json:"n"`
	Values map[string]string `json:"v"`
	Errors []string          `json:"-"`
}

func header(s ColumnSpec) string {
	if s.Required {
		return s.Header + "*"
	}
	return s.Header
}

// Template 입력·작성 안내·코드목록 시트를 가진 양식.
func Template(specs []ColumnSpec, codes []CodeList) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	if err := f.SetSheetName("Sheet1", SheetInput); err != nil {
		return nil, err
	}
	for _, name := range []string{sheetHelp, sheetCodes} {
		if _, err := f.NewSheet(name); err != nil {
			return nil, err
		}
	}
	bold, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}, NumFmt: 49})
	if err != nil {
		return nil, err
	}
	text, err := f.NewStyle(&excelize.Style{NumFmt: 49}) // 날짜·코드가 숫자로 바뀌지 않게 글자 서식
	if err != nil {
		return nil, err
	}
	_ = f.SetSheetRow(sheetHelp, "A1", &[]string{"열", "필수", "예시", "설명"})
	for i, s := range specs {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetCellValue(SheetInput, col+"1", header(s))
		_ = f.SetColStyle(SheetInput, col, text)
		_ = f.SetColWidth(SheetInput, col, col, 18)
		_ = f.SetCellStyle(SheetInput, col+"1", col+"1", bold)
		req := ""
		if s.Required {
			req = "●"
		}
		_ = f.SetSheetRow(sheetHelp, fmt.Sprintf("A%d", i+2), &[]string{header(s), req, s.Example, s.Help})
	}
	_ = f.SetSheetRow(sheetHelp, fmt.Sprintf("A%d", len(specs)+3), &[]string{"머리글에 * 가 있는 열이 비어 있는 행은 데이터로 인식하지 않습니다."})
	_ = f.SetColWidth(sheetHelp, "A", "D", 28)
	for i, list := range codes {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetCellValue(sheetCodes, col+"1", list.Title)
		for j, v := range list.Values {
			_ = f.SetCellValue(sheetCodes, fmt.Sprintf("%s%d", col, j+2), v)
		}
		_ = f.SetColWidth(sheetCodes, col, col, 24)
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Parse 머리글 이름으로 열을 찾는다. 완전히 빈 행은 건너뛴다.
func Parse(r io.Reader, specs []ColumnSpec) ([]Row, error) {
	f, err := excelize.OpenReader(r, excelize.Options{UnzipSizeLimit: 64 << 20})
	if err != nil {
		return nil, fmt.Errorf("엑셀 파일(.xlsx)을 읽을 수 없습니다")
	}
	defer f.Close()
	sheet := SheetInput
	if i, _ := f.GetSheetIndex(sheet); i < 0 {
		sheet = f.GetSheetName(0)
	}
	raw, err := f.GetRows(sheet)
	if err != nil || len(raw) == 0 {
		return nil, fmt.Errorf("머리글 행이 없습니다. 양식을 내려받아 작성하세요")
	}
	at := map[string]int{}
	for i, h := range raw[0] {
		at[strings.TrimSuffix(strings.TrimSpace(h), "*")] = i
	}
	for _, s := range specs {
		if _, ok := at[s.Header]; !ok && s.Required {
			return nil, fmt.Errorf("「%s」 열이 없습니다. 양식을 내려받아 작성하세요", header(s))
		}
	}
	if len(raw)-1 > MaxRows {
		return nil, fmt.Errorf("%d행까지 올릴 수 있습니다", MaxRows)
	}
	var out []Row
	for n, cells := range raw[1:] {
		row := Row{N: n + 2, Values: map[string]string{}}
		filled := false
		for _, s := range specs {
			i, ok := at[s.Header]
			v := ""
			if ok && i < len(cells) {
				v = strings.TrimSpace(cells[i])
			}
			row.Values[s.Key] = v
			filled = filled || v != ""
		}
		if !filled {
			continue
		}
		row.Errors = Check(row.Values, specs)
		out = append(out, row)
	}
	return out, nil
}

// Check 필수·형식 검사. 적용할 때도 다시 부른다.
func Check(values map[string]string, specs []ColumnSpec) []string {
	var errs []string
	for _, s := range specs {
		v := strings.TrimSpace(values[s.Key])
		if v == "" {
			if s.Required {
				errs = append(errs, s.Header+" 없음")
			}
			continue
		}
		if s.Validate != nil {
			if err := s.Validate(v); err != nil {
				errs = append(errs, s.Header+": "+err.Error())
			}
		}
	}
	return errs
}

// ErrorFile 오류 행만 담은 파일. 고쳐서 다시 올릴 수 있게 같은 열 순서를 쓰고 마지막에 오류를 적는다.
func ErrorFile(specs []ColumnSpec, rows []Row) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	_ = f.SetSheetName("Sheet1", SheetInput)
	head := make([]string, 0, len(specs)+2)
	for _, s := range specs {
		head = append(head, header(s))
	}
	head = append(head, "원본 행", "오류")
	_ = f.SetSheetRow(SheetInput, "A1", &head)
	line := 2
	for _, r := range rows {
		if len(r.Errors) == 0 {
			continue
		}
		vals := make([]string, 0, len(head))
		for _, s := range specs {
			vals = append(vals, r.Values[s.Key])
		}
		vals = append(vals, fmt.Sprint(r.N), strings.Join(r.Errors, ", "))
		_ = f.SetSheetRow(SheetInput, fmt.Sprintf("A%d", line), &vals)
		line++
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
