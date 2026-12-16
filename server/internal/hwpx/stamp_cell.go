package hwpx

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"log"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"customer-support/internal/model"
)

// 근태허가원 결재란 칸(7433x5434, 안쪽 여백 제외 약 6410x5150 HWPUNIT)에 꽉 차게 맞춘 그림 한도. 95-271
const (
	stampMaxW = 6300
	stampMaxH = 5000
)

// stampPicSize 원본 비율을 유지한 채 칸(한도)에 꽉 차도록 맞춘다. 작은 그림은 키우고 큰 그림은 줄인다.
func stampPicSize(pxW, pxH int) (w, h int) {
	if pxW < 1 || pxH < 1 {
		return stampMaxH, stampMaxH
	}
	ow, oh := float64(pxW*75), float64(pxH*75)
	sc := stampMaxW / ow
	if s := stampMaxH / oh; s < sc {
		sc = s
	}
	w, h = int(ow*sc+0.5), int(oh*sc+0.5)
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return w, h
}

// FillStampCell 근태허가원 결재란 한 칸을 채운다. 점검보고서용 InlineImageAt 과 별개. 95-271
//   - 사인 PNG 가 읽히면: {{키}} 글자를 지우고 같은 run 안에 글자처럼 취급(treatAsChar=1)하는 그림만 넣는다(이름 없음).
//   - 아니면 name 이 있을 때 이름 글자만 넣는다(그림·BinData 추가 없음). 6자 이상은 작은 글자 charPr.
//   - 둘 다 없으면 칸을 비운다. 자리표시자가 템플릿에 없으면 로그만 남기고 그대로 돌려준다.
func FillStampCell(doc []byte, key string, pngData []byte, name string) ([]byte, error) {
	key = strings.TrimSpace(key)
	if len(doc) == 0 || key == "" {
		return nil, fmt.Errorf("HWPX 또는 자리표시자가 없습니다")
	}
	parts, err := unzipEntries(doc)
	if err != nil {
		return nil, fmt.Errorf("HWPX를 열 수 없습니다: %w", err)
	}
	token := "{{" + key + "}}"
	found := false
	for _, e := range parts {
		if strings.Contains(normalizePlaceholders(string(e.Body)), token) {
			found = true
			break
		}
	}
	if !found {
		log.Printf("hwpx: 결재란 자리표시자 %s 가 템플릿에 없어 생략한다", token)
		return doc, nil
	}
	name = strings.TrimSpace(name)

	var cfg image.Config
	havePic := false
	if len(pngData) > 0 {
		if c, _, err := image.DecodeConfig(bytes.NewReader(pngData)); err == nil && c.Width > 0 && c.Height > 0 {
			cfg, havePic = c, true
		}
	}
	if havePic {
		if _, err := png.Decode(bytes.NewReader(pngData)); err != nil {
			havePic = false
		}
	}

	var binID string
	if havePic {
		binID = nextBinID(parts, "sig")
		href := "BinData/" + binID + ".png"
		added := []jpegAdd{{id: binID, href: href, mime: "image/png", blob: pngData}}
		parts = append(parts, hwpxEntry{Name: "Contents/" + href, Body: pngData})
		for i := range parts {
			switch filepath.ToSlash(parts[i].Name) {
			case "Contents/content.hpf":
				parts[i].Body = injectManifestItems(parts[i].Body, added)
			case "Contents/header.xml":
				parts[i].Body = injectHeaderBinItems(parts[i].Body, added)
			case "META-INF/manifest.xml":
				parts[i].Body = injectODFEntriesLoose(parts[i].Body, added)
			}
		}
	}

	small := !havePic && name != "" && utf8.RuneCountInString(name) >= 6
	smallPt := model.StampNameFontPt(name)
	var newCharPr string
	done := false
	for i := range parts {
		n := filepath.ToSlash(parts[i].Name)
		switch {
		case strings.HasPrefix(n, "Contents/section") && strings.HasSuffix(strings.ToLower(n), ".xml"):
			s := normalizePlaceholders(string(parts[i].Body))
			if !strings.Contains(s, token) {
				continue
			}
			if havePic {
				if !strings.Contains(s, `xmlns:hc=`) {
					s = strings.Replace(s, "<hs:sec", `<hs:sec xmlns:hc="http://www.hancom.co.kr/hwpml/2011/core"`, 1)
				}
				pw, ph := stampPicSize(cfg.Width, cfg.Height)
				pic := stampInlinePic(binID, nextShapeID(s), 5+strings.Count(s, "<hp:pic"), cfg.Width*75, cfg.Height*75, pw, ph)
				s = replaceStampRun(s, token, pic, ph, "")
			} else if small {
				s = replaceStampRun(s, token, xmlEscape(sanitizeValue(name)), 0, "@small")
			} else {
				s = strings.Replace(s, token, xmlEscape(sanitizeValue(name)), 1)
			}
			parts[i].Body = []byte(s)
			done = true
		case isPlainPreview(n):
			s := string(parts[i].Body)
			parts[i].Body = []byte(strings.ReplaceAll(s, token, plainReplacement(name)))
		}
	}
	if !done {
		return doc, nil
	}
	if small {
		// run 이 쓰는 charPr 를 복제해 글자 크기·자간만 바꾼다.
		for i := range parts {
			if filepath.ToSlash(parts[i].Name) != "Contents/header.xml" {
				continue
			}
			for j := range parts {
				if strings.HasPrefix(filepath.ToSlash(parts[j].Name), "Contents/section") {
					if m := stampSmallMarker.FindStringSubmatch(string(parts[j].Body)); m != nil {
						hdr, id, ok := cloneCharPr(string(parts[i].Body), m[1], int(smallPt*100+0.5))
						if ok {
							newCharPr = id
							parts[i].Body = []byte(hdr)
						}
						break
					}
				}
			}
		}
		for j := range parts {
			if strings.HasPrefix(filepath.ToSlash(parts[j].Name), "Contents/section") {
				body := string(parts[j].Body)
				if m := stampSmallMarker.FindStringSubmatch(body); m != nil {
					repl := m[1]
					if newCharPr != "" {
						repl = newCharPr
					}
					body = strings.Replace(body, m[0], `<hp:run charPrIDRef="`+repl+`">`, 1)
					parts[j].Body = []byte(body)
				}
			}
		}
	}
	return packHWPX(parts)
}

// 작은 글자 표시용 임시 표식(헤더 복제 뒤 실제 charPr id 로 바뀐다).
var stampSmallMarker = regexp.MustCompile(`<hp:run charPrIDRef="(\d+)" data-stamp-small="1">`)

var stampLineSegRe = regexp.MustCompile(`<hp:linesegarray>.*?</hp:linesegarray>`)

// replaceStampRun 토큰이 든 <hp:t> 를 repl 로 바꾼다. 그림이면 <hp:t> 전체를 대체(글자 없음)하고
// 해당 문단 linesegarray 높이를 그림에 맞춘다.
func replaceStampRun(s, token, repl string, picH int, mode string) string {
	at := strings.Index(s, token)
	if at < 0 {
		return s
	}
	ts := strings.LastIndex(s[:at], "<hp:t>")
	te := strings.Index(s[at:], "</hp:t>")
	if ts < 0 || te < 0 {
		return strings.Replace(s, token, "", 1)
	}
	te += at + len("</hp:t>")
	if picH > 0 {
		out := s[:ts] + repl + s[te:]
		rest := out[ts+len(repl):]
		if loc := stampLineSegRe.FindStringIndex(rest); loc != nil {
			seg := rest[loc[0]:loc[1]]
			seg = fixLineSeg(seg, picH)
			rest = rest[:loc[0]] + seg + rest[loc[1]:]
		}
		return out[:ts+len(repl)] + rest
	}
	if mode == "@small" {
		// <hp:run charPrIDRef="N"><hp:t>…token…</hp:t> 의 run 여는 태그에 표식을 단다.
		rs := strings.LastIndex(s[:ts], "<hp:run ")
		if rs >= 0 {
			re := strings.Index(s[rs:], ">")
			if re > 0 && strings.HasPrefix(s[rs:rs+re+1], `<hp:run charPrIDRef="`) {
				open := s[rs : rs+re+1]
				marked := strings.TrimSuffix(open, ">") + ` data-stamp-small="1">`
				inner := s[ts:te]
				inner = strings.Replace(inner, token, repl, 1)
				return s[:rs] + marked + s[rs+len(open):ts] + inner + s[te:]
			}
		}
	}
	return s[:ts] + strings.Replace(s[ts:te], token, repl, 1) + s[te:]
}

var lineSegAttr = func(name string) *regexp.Regexp { return regexp.MustCompile(name + `="-?\d+"`) }
var (
	reVertsize   = lineSegAttr("vertsize")
	reTextheight = lineSegAttr("textheight")
	reBaseline   = lineSegAttr("baseline")
	reSpacing    = lineSegAttr("spacing")
)

func fixLineSeg(seg string, h int) string {
	seg = reVertsize.ReplaceAllString(seg, `vertsize="`+strconv.Itoa(h)+`"`)
	seg = reTextheight.ReplaceAllString(seg, `textheight="`+strconv.Itoa(h)+`"`)
	seg = reBaseline.ReplaceAllString(seg, `baseline="`+strconv.Itoa(h*85/100)+`"`)
	seg = reSpacing.ReplaceAllString(seg, `spacing="0"`)
	return seg
}

var charPrIDRe = regexp.MustCompile(`<hh:charPr id="(\d+)"`)

// cloneCharPr srcID 의 charPr 를 복제해 height(1/100pt)와 자간 0 으로 새 id 를 붙인다.
func cloneCharPr(hdr, srcID string, height int) (string, string, bool) {
	start := strings.Index(hdr, `<hh:charPr id="`+srcID+`"`)
	if start < 0 {
		return hdr, "", false
	}
	end := strings.Index(hdr[start:], "</hh:charPr>")
	if end < 0 {
		return hdr, "", false
	}
	end += start + len("</hh:charPr>")
	maxID := -1
	for _, m := range charPrIDRe.FindAllStringSubmatch(hdr, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && n > maxID {
			maxID = n
		}
	}
	newID := strconv.Itoa(maxID + 1)
	c := hdr[start:end]
	c = strings.Replace(c, `<hh:charPr id="`+srcID+`"`, `<hh:charPr id="`+newID+`"`, 1)
	c = regexp.MustCompile(`height="\d+"`).ReplaceAllString(c, `height="`+strconv.Itoa(height)+`"`)
	c = regexp.MustCompile(`<hh:spacing [^>]*/>`).ReplaceAllString(c,
		`<hh:spacing hangul="0" latin="0" hanja="0" japanese="0" other="0" symbol="0" user="0"/>`)
	// 한글은 charPr 를 id 순서대로 읽으므로 목록 맨 끝에 붙인다.
	if cp := strings.Index(hdr, "</hh:charProperties>"); cp >= 0 {
		hdr = hdr[:cp] + c + hdr[cp:]
	} else {
		hdr = hdr[:end] + c + hdr[end:]
	}
	if p := strings.Index(hdr, `<hh:charProperties itemCnt="`); p >= 0 {
		q := p + len(`<hh:charProperties itemCnt="`)
		if r := strings.Index(hdr[q:], `"`); r >= 0 {
			hdr = hdr[:q] + strconv.Itoa(strings.Count(hdr, "<hh:charPr ")) + hdr[q+r:]
		}
	}
	return hdr, newID, true
}

// stampInlinePic 글자처럼 취급(treatAsChar=1)하는 그림. 한글이 직접 저장한 인라인 그림(템플릿의 로고)과
// 같은 요소 순서·이름공간(hc:img, imgDim, shapeComment)으로 쓴다. 칸 가운데 정렬은 문단 설정을 따른다.
func stampInlinePic(binID string, shapeID, zOrder, orgW, orgH, w, h int) string {
	sx := float64(w) / float64(orgW)
	sy := float64(h) / float64(orgH)
	return fmt.Sprintf(
		`<hp:pic id="%d" zOrder="%d" numberingType="PICTURE" textWrap="TOP_AND_BOTTOM" textFlow="BOTH_SIDES" lock="0" dropcapstyle="None" href="" groupLevel="0" instid="%d" reverse="0">`+
			`<hp:offset x="0" y="0"/>`+
			`<hp:orgSz width="%d" height="%d"/>`+
			`<hp:curSz width="%d" height="%d"/>`+
			`<hp:flip horizontal="0" vertical="0"/>`+
			`<hp:rotationInfo angle="0" centerX="%d" centerY="%d" rotateimage="1"/>`+
			`<hp:renderingInfo>`+
			`<hc:transMatrix e1="1" e2="0" e3="0" e4="0" e5="1" e6="0"/>`+
			`<hc:scaMatrix e1="%.6f" e2="0" e3="0" e4="0" e5="%.6f" e6="0"/>`+
			`<hc:rotMatrix e1="1" e2="0" e3="0" e4="0" e5="1" e6="0"/>`+
			`</hp:renderingInfo>`+
			`<hc:img binaryItemIDRef="%s" bright="0" contrast="0" effect="REAL_PIC" alpha="0"/>`+
			`<hp:imgRect><hc:pt0 x="0" y="0"/><hc:pt1 x="%d" y="0"/><hc:pt2 x="%d" y="%d"/><hc:pt3 x="0" y="%d"/></hp:imgRect>`+
			`<hp:imgClip left="0" right="%d" top="0" bottom="%d"/>`+
			`<hp:inMargin left="0" right="0" top="0" bottom="0"/>`+
			`<hp:imgDim dimwidth="%d" dimheight="%d"/>`+
			`<hp:effects/>`+
			`<hp:sz width="%d" widthRelTo="ABSOLUTE" height="%d" heightRelTo="ABSOLUTE" protect="0"/>`+
			`<hp:pos treatAsChar="1" affectLSpacing="0" flowWithText="1" allowOverlap="0" holdAnchorAndSO="0" vertRelTo="PARA" horzRelTo="PARA" vertAlign="TOP" horzAlign="LEFT" vertOffset="0" horzOffset="0"/>`+
			`<hp:outMargin left="0" right="0" top="0" bottom="0"/>`+
			`<hp:shapeComment>그림입니다.</hp:shapeComment>`+
			`</hp:pic><hp:t/>`,
		shapeID, zOrder, shapeID, orgW, orgH, w, h, w/2, h/2, sx, sy, binID,
		orgW, orgW, orgH, orgH, orgW, orgH, orgW, orgH, w, h)
}
