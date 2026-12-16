package hwpx

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// 코드로 만든 가로형 작은 PNG(실제 서명 이미지 아님).
func widePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := h / 4; y < h*3/4; y++ {
		for x := w / 8; x < w*7/8; x++ {
			img.Set(x, y, color.RGBA{R: 20, G: 20, B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func stampSec(t *testing.T, doc []byte) string {
	t.Helper()
	sec := string(mustZipFile(t, doc, "Contents/section0.xml"))
	assertXMLWellFormed(t, []byte(sec))
	return sec
}

// 칸(자리표시자가 있던 hp:tc) 하나의 본문을 돌려준다. 칸 라벨 다음 줄 순서로 작성=0, 승인=1.
func stampCellXML(t *testing.T, sec string, idx int) string {
	t.Helper()
	// 결재란 사인 행: paraPrIDRef=14 + charPrIDRef=5 칸 중 라벨 행 다음 행.
	re := regexp.MustCompile(`(?s)<hp:tc [^>]*>.*?</hp:tc>`)
	var cells []string
	for _, c := range re.FindAllString(sec, -1) {
		if strings.Contains(c, `paraPrIDRef="14"`) && strings.Contains(c, `rowAddr="1"`) && strings.Contains(c, `<hp:cellSz width="7`) {
			cells = append(cells, c)
		}
	}
	if len(cells) < 3 {
		t.Fatalf("결재란 사인 칸을 못 찾았다: %d", len(cells))
	}
	// colAddr 6=작성, 9=검토, 11=승인
	want := map[int]string{0: `colAddr="6"`, 1: `colAddr="11"`}[idx]
	for _, c := range cells {
		if strings.Contains(c, want) {
			return c
		}
	}
	t.Fatalf("칸 %d 없음", idx)
	return ""
}

func TestFillStampCellWithSignatureNoName(t *testing.T) {
	tpl := buildLeaveTpl(t)
	before := strings.Count(stampSec(t, tpl), "<hp:pic")
	out, err := FillStampCell(tpl, "작성사인", widePNG(t, 300, 120), "신청자")
	if err != nil {
		t.Fatal(err)
	}
	sec := stampSec(t, out)
	if strings.Contains(sec, "{{작성사인}}") {
		t.Fatal("자리표시자 잔존")
	}
	if got := strings.Count(sec, "<hp:pic"); got != before+1 {
		t.Fatalf("그림 수 %d want %d", got, before+1)
	}
	cell := stampCellXML(t, sec, 0)
	if strings.Count(cell, "<hp:pic") != 1 || !strings.Contains(cell, `treatAsChar="1"`) {
		t.Fatalf("작성 칸에 글자처럼 취급 그림 1개가 없다: %s", cell)
	}
	if strings.Contains(cell, "신청자") {
		t.Fatal("사인이 있는데 같은 칸에 이름이 있다")
	}
	if strings.Count(sec, `textWrap="IN_FRONT_OF_TEXT"`) != strings.Count(stampSec(t, tpl), `textWrap="IN_FRONT_OF_TEXT"`) {
		t.Fatal("떠 있는 그림이 들어갔다")
	}
	for _, w := range []string{`vertRelTo="PARA"`, `horzRelTo="PARA"`, `vertAlign="TOP"`, `horzAlign="LEFT"`, `vertOffset="0"`, `horzOffset="0"`, `paraPrIDRef="14"`} {
		if !strings.Contains(cell, w) {
			t.Fatalf("없음 %s", w)
		}
	}
	// 크기: 원본 비율(300:120), 한도 안, 일관 기록
	m := regexp.MustCompile(`<hp:sz width="(\d+)" widthRelTo="ABSOLUTE" height="(\d+)"`).FindStringSubmatch(cell)
	if m == nil {
		t.Fatal("hp:sz")
	}
	if !strings.Contains(cell, `<hp:curSz width="`+m[1]+`" height="`+m[2]+`"`) {
		t.Fatal("curSz 불일치")
	}
	if !strings.Contains(cell, `<hp:orgSz width="22500" height="9000"`) {
		t.Fatal("orgSz 는 원본 픽셀x75")
	}
	if !strings.Contains(cell, `<hc:pt1 x="22500" y="0"/>`) || !strings.Contains(cell, `<hp:imgDim dimwidth="22500" dimheight="9000"/>`) {
		t.Fatal("imgRect")
	}
	w, h := atoiT(m[1]), atoiT(m[2])
	if w > 6300 || h > 5000 {
		t.Fatalf("한도 초과 %dx%d", w, h)
	}
	if r := float64(w) / float64(h); r < 2.45 || r > 2.55 {
		t.Fatalf("비율 깨짐 %.2f", r)
	}
	if strings.Contains(cell, `vertsize="1100"`) {
		t.Fatal("linesegarray 가 그림 높이로 갱신되지 않았다")
	}
	// BinData·manifest·header 등록
	if len(mustZipFile(t, out, "Contents/BinData/sig1.png")) == 0 {
		t.Fatal("BinData PNG")
	}
	if !strings.Contains(string(mustZipFile(t, out, "Contents/content.hpf")), `id="sig1"`) {
		t.Fatal("manifest")
	}
	if !strings.Contains(string(mustZipFile(t, out, "Contents/header.xml")), `BinData="sig1.png"`) {
		t.Fatal("header binItem")
	}
	if !strings.Contains(string(mustZipFile(t, out, "META-INF/manifest.xml")), "BinData/sig1.png") {
		t.Fatal("ODF manifest")
	}
}

func TestFillStampCellNameOnlyNoPicture(t *testing.T) {
	tpl := buildLeaveTpl(t)
	before := strings.Count(stampSec(t, tpl), "<hp:pic")
	hdrBefore := string(mustZipFile(t, tpl, "Contents/header.xml"))
	for _, png := range [][]byte{nil, []byte("not-png")} {
		out, err := FillStampCell(tpl, "작성사인", png, "신청자")
		if err != nil {
			t.Fatal(err)
		}
		sec := stampSec(t, out)
		if strings.Contains(sec, "{{작성사인}}") {
			t.Fatal("자리표시자")
		}
		if got := strings.Count(sec, "<hp:pic"); got != before {
			t.Fatalf("그림이 늘었다 %d→%d", before, got)
		}
		if !strings.Contains(stampCellXML(t, sec, 0), "신청자") {
			t.Fatal("이름 없음")
		}
		if _, ok := zipHas(out, "Contents/BinData/sig1.png"); ok {
			t.Fatal("BinData 가 추가됐다")
		}
		if strings.Count(string(mustZipFile(t, out, "Contents/header.xml")), "<hh:binItem") != strings.Count(hdrBefore, "<hh:binItem") {
			t.Fatal("header binItem 이 늘었다")
		}
		if strings.Contains(string(mustZipFile(t, out, "Contents/content.hpf")), "sig1") {
			t.Fatal("manifest 항목이 늘었다")
		}
	}
}

func TestFillStampCellEmptyLeavesBlank(t *testing.T) {
	tpl := buildLeaveTpl(t)
	out, err := FillStampCell(tpl, "승인사인", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	sec := stampSec(t, out)
	if strings.Contains(sec, "{{승인사인}}") {
		t.Fatal("자리표시자 잔존")
	}
	cell := stampCellXML(t, sec, 1)
	if strings.Contains(cell, "<hp:pic") || regexp.MustCompile(`<hp:t>[^<]+</hp:t>`).MatchString(cell) {
		t.Fatalf("칸이 비어 있지 않다: %s", cell)
	}
}

func TestFillStampCellMixedAndLongName(t *testing.T) {
	tpl := buildLeaveTpl(t)
	sig := widePNG(t, 200, 100)
	// 작성만 사인, 승인은 긴 이름
	out, err := FillLeavePermit(tpl, LeavePermitValues(LeavePermitInput{DocNo: "VI-근태-261216-001"}),
		map[string][]byte{"작성사인": sig}, map[string]string{"작성사인": "신청자", "승인사인": "도서관사업팀관리자"})
	if err != nil {
		t.Fatal(err)
	}
	sec := stampSec(t, out)
	if strings.Contains(sec, "{{") {
		t.Fatal("자리표시자")
	}
	a, b := stampCellXML(t, sec, 0), stampCellXML(t, sec, 1)
	if !strings.Contains(a, "<hp:pic") || strings.Contains(a, "신청자") {
		t.Fatal("작성 칸은 그림만")
	}
	if strings.Contains(b, "<hp:pic") || !strings.Contains(b, "도서관사업팀관리자") {
		t.Fatal("승인 칸은 이름만")
	}
	// 긴 이름은 전용 charPr(8pt) 로 바뀐다.
	id := regexp.MustCompile(`<hp:run charPrIDRef="(\d+)"><hp:t>도서관사업팀관리자`).FindStringSubmatch(b)
	if id == nil || id[1] == "5" {
		t.Fatalf("긴 이름에 전용 charPr 가 적용되지 않았다: %v", id)
	}
	hdr := string(mustZipFile(t, out, "Contents/header.xml"))
	cp := regexp.MustCompile(`<hh:charPr id="` + id[1] + `" height="(\d+)"`).FindStringSubmatch(hdr)
	if cp == nil || cp[1] != "800" {
		t.Fatalf("charPr 크기 %v", cp)
	}
	if n := strings.Count(hdr, "<hh:charPr "); !strings.Contains(hdr, `<hh:charProperties itemCnt="`+itoaT(n)+`"`) {
		t.Fatalf("charProperties itemCnt 불일치(%d)", n)
	}
	if strings.Contains(sec, "data-stamp-small") {
		t.Fatal("임시 표식이 남았다")
	}
	// 짧은 이름은 기존 charPr 5 유지
	out2, _ := FillStampCell(tpl, "승인사인", nil, "팀장")
	if !strings.Contains(stampCellXML(t, stampSec(t, out2), 1), `<hp:run charPrIDRef="5"><hp:t>팀장`) {
		t.Fatal("짧은 이름은 기본 글자")
	}
	// 승인만 사인 + 작성 이름
	out3, err := FillLeavePermit(tpl, LeavePermitValues(LeavePermitInput{}),
		map[string][]byte{"승인사인": sig}, map[string]string{"작성사인": "신청자", "승인사인": "팀장"})
	if err != nil {
		t.Fatal(err)
	}
	s3 := stampSec(t, out3)
	if !strings.Contains(stampCellXML(t, s3, 0), "신청자") || strings.Contains(stampCellXML(t, s3, 0), "<hp:pic") {
		t.Fatal("작성=이름")
	}
	if !strings.Contains(stampCellXML(t, s3, 1), "<hp:pic") || strings.Contains(stampCellXML(t, s3, 1), "팀장") {
		t.Fatal("승인=그림")
	}
	// 두 사인: 서로 다른 binID
	out4, err := FillLeavePermit(tpl, LeavePermitValues(LeavePermitInput{}),
		map[string][]byte{"작성사인": sig, "승인사인": sig}, map[string]string{"작성사인": "a", "승인사인": "b"})
	if err != nil {
		t.Fatal(err)
	}
	s4 := stampSec(t, out4)
	if !strings.Contains(s4, `binaryItemIDRef="sig1"`) || !strings.Contains(s4, `binaryItemIDRef="sig2"`) {
		t.Fatal("작성·승인은 서로 다른 binID")
	}
}

func TestFillStampCellSizeRules(t *testing.T) {
	cases := []struct{ w, h int }{{300, 120}, {40, 40}, {2000, 500}, {100, 400}, {10, 10}}
	for _, c := range cases {
		pw, ph := stampPicSize(c.w, c.h)
		if pw > stampMaxW || ph > stampMaxH {
			t.Errorf("%v → %dx%d 한도 초과", c, pw, ph)
		}
		// 칸에 꽉 참: 폭 또는 높이 중 하나는 한도에 닿는다
		if pw < stampMaxW-1 && ph < stampMaxH-1 {
			t.Errorf("%v → %dx%d 칸에 꽉 차지 않는다", c, pw, ph)
		}
		// 비율 유지
		if r1, r2 := float64(pw)/float64(ph), float64(c.w)/float64(c.h); r1 < r2*0.99 || r1 > r2*1.01 {
			t.Errorf("%v 비율 깨짐 %.3f vs %.3f", c, r1, r2)
		}
	}
}

func TestFillStampCellMissingPlaceholderIsSkipped(t *testing.T) {
	tpl := buildLeaveTpl(t)
	out, err := FillStampCell(tpl, "없는키", widePNG(t, 50, 50), "x")
	if err != nil {
		t.Fatalf("자리표시자가 없어도 오류로 중단하면 안 된다: %v", err)
	}
	if !bytes.Equal(out, tpl) {
		t.Fatal("그대로 돌려줘야 한다")
	}
}

func TestInlineImageAtUnchangedStillFloats(t *testing.T) {
	// 점검보고서 경로(InlineImageAt)는 그대로 떠 있는 그림을 쓴다. 95-271 은 건드리지 않는다.
	if !strings.Contains(signatureFloatPic("sig1", 1001, 5, 100, 100, 4600, 0, 0), `treatAsChar="0"`) {
		t.Fatal("signatureFloatPic 변경됨")
	}
}

func atoiT(s string) int { n, _ := strconv.Atoi(s); return n }

func itoaT(n int) string { return strconv.Itoa(n) }

func zipHas(doc []byte, name string) ([]byte, bool) {
	zr, err := zip.NewReader(bytes.NewReader(doc), int64(len(doc)))
	if err != nil {
		return nil, false
	}
	for _, f := range zr.File {
		if f.Name == name {
			return nil, true
		}
	}
	return nil, false
}
