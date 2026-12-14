package model

import (
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"
)

const (
	QuoteVATIncluded = "included"
	QuoteVATExcluded = "excluded"

	QuoteRoundNone     = "none"
	QuoteRoundHundred  = "hundred"
	QuoteRoundThousand = "thousand"
	QuoteRoundMan      = "man"

	QuoteCutTotal = "total"
	QuoteCutItem  = "item"

	QuoteFormA  = "A"
	QuoteFormA2 = "A2"
	QuoteFormB  = "B"
	QuoteFormB1 = "B1"
	QuoteFormB2 = "B2"

	QuoteStatusDraft     = "draft"
	QuoteStatusSent      = "sent"
	QuoteStatusWon       = "won"
	QuoteStatusLost      = "lost"
	QuoteStatusExpired   = "expired"
	QuoteStatusCancelled = "cancelled"

	QuotePurposeDeal      = "deal"
	QuotePurposeBudget    = "budget"
	QuotePurposeReference = "reference"

	QuoteRecipientCustomer = "customer"
	QuoteRecipientPartner  = "partner"

	QuoteKindMaint        = "maint_service"
	QuoteKindDev          = "dev_service"
	QuoteKindConstruction = "construction"
	QuoteKindSolution     = "solution"

	QuoteNoPrefix = "VI-견적-"
	QuoteDocNoA1  = "QEP-710-01"
)

var (
	ErrQuoteOwnerRequired  = fmt.Errorf("담당자와 연락처가 필요합니다")
	ErrQuoteNoDuplicate    = fmt.Errorf("같은 견적번호가 이미 있습니다")
	ErrQuoteReadOnly       = fmt.Errorf("이전 개정은 수정할 수 없습니다")
	ErrQuoteRevReason      = fmt.Errorf("개정 사유가 필요합니다")
	ErrQuoteSalesRequired  = fmt.Errorf("사업을 먼저 고르세요")
	ErrQuoteLineSum        = fmt.Errorf("라인 합계와 소계가 다릅니다")
	ErrQuoteDeleteNotDraft = fmt.Errorf("발송된 견적은 지울 수 없습니다. 「취소」로 바꾸세요.")
	ErrQuoteDeleteHasRev   = fmt.Errorf("개정본이 있는 견적은 지울 수 없습니다.")
	ErrQuoteDeleteHasOrder = fmt.Errorf("수주로 이어진 견적은 지울 수 없습니다.")
	ErrQuoteNotDownloaded  = fmt.Errorf("견적서를 받은 뒤에 발송 처리할 수 있습니다")
	ErrQuoteAlreadySent    = fmt.Errorf("이미 발송으로 처리된 견적입니다")
)

type SalesQuote struct {
	QuoteID        string
	SalesID        string
	SalesNo        string
	QuoteKind      string
	QuoteNo        string
	Rev            int
	FormType       string
	RecipientKind  string
	CustomerID     string
	RecipientName  string
	AttnName       string
	AttnTitle      string
	QuoteDate      string
	Title          string
	ValidUntilText string
	DueText        string
	PlaceText      string
	PaymentText    string
	VATMode        string
	RoundRule      string
	CutScope       string
	AttnPhone      string
	AttnEmail      string
	DownloadedAt   string
	SentAt         string
	Subtotal       int
	VAT            int
	Total          int
	OwnerUserID    string
	OwnerName      string
	OwnerPhone     string
	Remarks        string
	Purpose        string
	BudgetYear     int
	OverheadRate   float64
	TechFeeRate    float64
	Status         string
	IsLegacy       bool
	RevReason      string
	IsReverseCalc  bool
	TargetTotal    int
	MaintBlock     bool
	CreatedAt      string
	UpdatedAt      string
	OrgID          string
	Lines          []SalesQuoteLine
	Prev           []SalesQuote
	MissingSales   bool
}

type SalesQuoteLine struct {
	LineID          string
	QuoteID         string
	Seq             int
	ItemID          string
	GroupLabel      string
	Name            string
	Spec            string
	Qty             float64
	Unit            string
	UnitPrice       int
	Amount          int
	GovPrice        int
	MMRate          float64
	DiscountRate    float64
	Note            string
	SpecID          string
	RateID          string
	LaborYear       int
	PriceOverridden bool
}

type QuoteTotals struct {
	LineSum          int
	Supply           int
	VAT              int
	Total            int
	TotalBeforeRound int
	RoundRule        string
	CutScope         string
	CutAmount        int
	Direct           int
	Overhead         int
	TechFee          int
}

type QuoteGroupSubtotal struct {
	Label string
	Sum   int
}

type QuoteCompany struct {
	Name      string
	BizNo     string
	CEO       string
	BizType   string
	Item      string
	Address   string
	Phone     string
	Bank      string
	Account   string
	StampPath string
}

type LaborRate struct {
	RateID        string
	Year          int
	JobCode       string
	JobName       string
	Monthly       int
	Daily         int
	Hourly        int
	EffectiveFrom string
	EffectiveTo   string
	SourceNote    string
}

type LaborAddon struct {
	Direct   int
	Overhead int
	TechFee  int
	Subtotal int
}

func LineAmount(ln SalesQuoteLine) int {
	qty := ln.Qty
	if qty <= 0 {
		return 0
	}
	rate := ln.MMRate
	if rate <= 0 {
		rate = 1
	}
	disc := ln.DiscountRate
	if disc < 0 {
		disc = 0
	}
	if disc > 1 {
		disc = 1
	}
	v := qty * float64(ln.UnitPrice) * rate * (1 - disc)
	if v <= 0 {
		return 0
	}
	return int(v)
}

func PrepareQuoteLines(lines []SalesQuoteLine) []SalesQuoteLine {
	out := make([]SalesQuoteLine, 0, len(lines))
	for _, ln := range lines {
		if strings.TrimSpace(ln.Name) == "" && ln.Qty == 0 && ln.UnitPrice == 0 {
			continue
		}
		ln.Amount = LineAmount(ln)
		out = append(out, ln)
	}
	return out
}

func (ln *SalesQuoteLine) MarkPriceOverride(monthly int) {
	if ln == nil || monthly <= 0 {
		return
	}
	if ln.UnitPrice != monthly {
		ln.PriceOverridden = true
	}
}

func (ln SalesQuoteLine) LaborYearBadge(quoteYear int) string {
	if ln.LaborYear <= 0 || quoteYear <= 0 || ln.LaborYear == quoteYear {
		return ""
	}
	return fmt.Sprintf("%d년 단가", ln.LaborYear)
}

func LaborAddons(direct int, overheadPct, techPct float64) LaborAddon {
	oh := int(float64(direct) * overheadPct / 100)
	tech := int(float64(direct+oh) * techPct / 100)
	return LaborAddon{Direct: direct, Overhead: oh, TechFee: tech, Subtotal: direct + oh + tech}
}

func ComputeQuoteTotals(lines []SalesQuoteLine, vatMode, roundRule string) QuoteTotals {
	return ComputeQuoteTotalsScoped(lines, vatMode, roundRule, QuoteCutTotal)
}

func ComputeQuoteTotalsScoped(lines []SalesQuoteLine, vatMode, roundRule, cutScope string) QuoteTotals {
	roundRule = NormalizeRoundRule(roundRule)
	cutScope = NormalizeCutScope(cutScope)
	if cutScope == QuoteCutItem && RoundRuleUnit(roundRule) > 1 {
		raw := sumLineAmount(lines)
		sum := 0
		for _, ln := range lines {
			sum += ApplyRoundRule(LineAmount(ln), roundRule)
		}
		tot := ComputeQuoteTotalsFromBase(sum, vatMode, QuoteRoundNone)
		tot.RoundRule = roundRule
		tot.CutScope = QuoteCutItem
		tot.CutAmount = raw - sum
		if vatMode == QuoteVATIncluded {
			tot.TotalBeforeRound = raw
			tot.CutAmount = raw - tot.Total
		} else {
			tot.TotalBeforeRound = raw + raw/10
		}
		return tot
	}
	tot := ComputeQuoteTotalsFromBase(sumLineAmount(lines), vatMode, roundRule)
	tot.CutScope = QuoteCutTotal
	if tot.TotalBeforeRound > tot.Total {
		tot.CutAmount = tot.TotalBeforeRound - tot.Total
	}
	return tot
}

func ComputeQuoteTotalsFromBase(sum int, vatMode, roundRule string) QuoteTotals {
	vatMode = NormalizeVATMode(vatMode)
	roundRule = NormalizeRoundRule(roundRule)
	tot := QuoteTotals{LineSum: sum, Direct: sum, RoundRule: roundRule, CutScope: QuoteCutTotal}
	if vatMode == QuoteVATIncluded {
		tot.TotalBeforeRound = sum
		tot.Total = ApplyRoundRule(sum, roundRule)
		if tot.Total > 0 {
			tot.Supply = int(float64(tot.Total) / 1.1)
		}
		tot.VAT = tot.Total - tot.Supply
		if tot.TotalBeforeRound > tot.Total {
			tot.CutAmount = tot.TotalBeforeRound - tot.Total
		}
		return tot
	}
	tot.Supply = sum
	tot.VAT = sum / 10
	tot.TotalBeforeRound = tot.Supply + tot.VAT
	tot.Total = ApplyRoundRule(tot.TotalBeforeRound, roundRule)
	if tot.TotalBeforeRound > tot.Total {
		tot.CutAmount = tot.TotalBeforeRound - tot.Total
	}
	return tot
}

func (q *SalesQuote) Totals() QuoteTotals {
	if q == nil {
		return QuoteTotals{}
	}
	lines := PrepareQuoteLines(q.Lines)
	direct := sumLineAmount(lines)
	if QuoteFormIsLabor(q.FormType) {
		add := LaborAddons(direct, q.OverheadRate, q.TechFeeRate)
		if NormalizeCutScope(q.CutScope) == QuoteCutItem && RoundRuleUnit(q.RoundRule) > 1 {
			rounded := ApplyRoundRule(add.Subtotal, q.RoundRule)
			tot := ComputeQuoteTotalsFromBase(rounded, q.VATMode, QuoteRoundNone)
			tot.RoundRule = NormalizeRoundRule(q.RoundRule)
			tot.CutScope = QuoteCutItem
			tot.CutAmount = add.Subtotal - rounded
			tot.LineSum = rounded
			tot.Direct = add.Direct
			tot.Overhead = add.Overhead
			tot.TechFee = add.TechFee
			return tot
		}
		tot := ComputeQuoteTotalsFromBase(add.Subtotal, q.VATMode, q.RoundRule)
		tot.LineSum = add.Subtotal
		tot.Direct = add.Direct
		tot.Overhead = add.Overhead
		tot.TechFee = add.TechFee
		tot.CutScope = NormalizeCutScope(q.CutScope)
		return tot
	}
	return ComputeQuoteTotalsScoped(lines, q.VATMode, q.RoundRule, q.CutScope)
}

func ApplyQuoteTotals(q *SalesQuote, lines []SalesQuoteLine) error {
	if q == nil {
		return fmt.Errorf("견적이 필요합니다")
	}
	q.Lines = PrepareQuoteLines(lines)
	q.CutScope = NormalizeCutScope(q.CutScope)
	q.RoundRule = NormalizeRoundRule(q.RoundRule)
	tot := q.Totals()
	q.Subtotal = sumLineAmount(q.Lines)
	if QuoteFormIsLabor(q.FormType) {
		add := LaborAddons(q.Subtotal, q.OverheadRate, q.TechFeeRate)
		q.Subtotal = add.Subtotal
	}
	q.VAT = tot.VAT
	q.Total = tot.Total
	return nil
}

func sumLineAmount(lines []SalesQuoteLine) int {
	sum := 0
	for _, ln := range lines {
		sum += LineAmount(ln)
	}
	return sum
}

func ApplyRoundRule(n int, rule string) int {
	unit := RoundRuleUnit(rule)
	if unit <= 1 || n == 0 {
		return n
	}
	neg := n < 0
	if neg {
		n = -n
	}
	n = n / unit * unit
	if neg {
		return -n
	}
	return n
}

func RoundRuleUnit(rule string) int {
	switch NormalizeRoundRule(rule) {
	case QuoteRoundHundred:
		return 100
	case QuoteRoundThousand:
		return 1000
	case QuoteRoundMan:
		return 10000
	default:
		return 1
	}
}

func RoundRuleLabel(rule string) string {
	switch NormalizeRoundRule(rule) {
	case QuoteRoundHundred:
		return "100원 단위 절사"
	case QuoteRoundThousand:
		return "1,000원 단위 절사"
	case QuoteRoundMan:
		return "10,000원 단위 절사"
	default:
		return "절사 없음"
	}
}

func RoundRuleUnitWord(rule string) string {
	switch NormalizeRoundRule(rule) {
	case QuoteRoundHundred:
		return "백"
	case QuoteRoundThousand:
		return "천"
	case QuoteRoundMan:
		return "만"
	default:
		return "원"
	}
}

func NormalizeRoundRule(s string) string {
	switch strings.TrimSpace(s) {
	case QuoteRoundHundred, "100":
		return QuoteRoundHundred
	case QuoteRoundThousand, "1000", "1,000":
		return QuoteRoundThousand
	case QuoteRoundMan, "10000", "10,000":
		return QuoteRoundMan
	default:
		return QuoteRoundNone
	}
}

func NormalizeCutScope(s string) string {
	if strings.TrimSpace(s) == QuoteCutItem {
		return QuoteCutItem
	}
	return QuoteCutTotal
}

func QuoteRoundOptions() [][]string {
	return [][]string{
		{QuoteRoundNone, "원 (절사 없음)"},
		{QuoteRoundHundred, "백 (100원)"},
		{QuoteRoundThousand, "천 (1,000원)"},
		{QuoteRoundMan, "만 (10,000원)"},
	}
}

func QuoteCutDisplay(rule, scope string, cut int) string {
	rule = NormalizeRoundRule(rule)
	if rule == QuoteRoundNone {
		return ""
	}
	loc := "총액"
	if NormalizeCutScope(scope) == QuoteCutItem {
		loc = "품목별"
	}
	return fmt.Sprintf("절사: %s 단위 · %s 기준 · 절사액 %s원", RoundRuleUnitWord(rule), loc, formatQuoteCutWon(cut))
}

func formatQuoteCutWon(n int) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := fmt.Sprintf("%d", n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	out := b.String()
	if neg {
		return "-" + out
	}
	return out
}

func NormalizeVATMode(s string) string {
	if strings.TrimSpace(s) == QuoteVATIncluded {
		return QuoteVATIncluded
	}
	return QuoteVATExcluded
}

func DefaultVATMode(form string) string {
	switch NormalizeQuoteForm(form) {
	case QuoteFormB, QuoteFormB1, QuoteFormB2:
		return QuoteVATIncluded
	default:
		return QuoteVATExcluded
	}
}

func VATModeLabel(s string) string {
	if NormalizeVATMode(s) == QuoteVATIncluded {
		return "VAT 포함"
	}
	return "VAT 미포함"
}

func NormalizeQuoteForm(s string) string {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case QuoteFormA2:
		return QuoteFormA2
	case QuoteFormB2:
		return QuoteFormB2
	case QuoteFormB1, "B-1":
		return QuoteFormB1
	case QuoteFormB, "B-ICT":
		return QuoteFormB
	default:
		return QuoteFormA
	}
}

func QuoteFormIsLabor(form string) bool {
	return NormalizeQuoteForm(form) == QuoteFormA2
}

func QuoteFormIsGrouped(form string) bool {
	return NormalizeQuoteForm(form) == QuoteFormB2
}

func QuoteFormLabel(form string) string {
	switch NormalizeQuoteForm(form) {
	case QuoteFormA2:
		return "용역(A-2)"
	case QuoteFormB1:
		return "ICT솔루션(B-1)"
	case QuoteFormB2:
		return "ICT솔루션(B-2)"
	case QuoteFormB:
		return "ICT솔루션(B)"
	default:
		return "QEP-710-01(A)"
	}
}

func NormalizeQuoteStatus(s string) string {
	switch strings.TrimSpace(s) {
	case QuoteStatusSent, QuoteStatusWon, QuoteStatusLost, QuoteStatusExpired, QuoteStatusCancelled:
		return strings.TrimSpace(s)
	default:
		return QuoteStatusDraft
	}
}

func QuoteStatusLabel(s string) string {
	switch NormalizeQuoteStatus(s) {
	case QuoteStatusSent:
		return "제출"
	case QuoteStatusWon:
		return "수주"
	case QuoteStatusLost:
		return "실주"
	case QuoteStatusExpired:
		return "만료"
	case QuoteStatusCancelled:
		return "취소"
	default:
		return "작성중"
	}
}

func QuoteKanbanDefs() []KanbanColumnDef {
	return []KanbanColumnDef{
		{Key: QuoteStatusDraft, Title: "작성중", Border: "border-slate-200"},
		{Key: QuoteStatusSent, Title: "제출", Border: "border-sky-200"},
		{Key: QuoteStatusWon, Title: "수주", Border: "border-emerald-200"},
		{Key: QuoteStatusLost, Title: "실주", Border: "border-rose-200"},
		{Key: QuoteStatusExpired, Title: "만료", Border: "border-amber-200"},
	}
}

func QuoteStatusDefs() []KanbanColumnDef {
	return append(QuoteKanbanDefs(), KanbanColumnDef{Key: QuoteStatusCancelled, Title: "취소", Border: "border-gray-300"})
}

func FillQuoteKanban(items []SalesQuote) KanbanView {
	cols := emptyKanbanColumns(QuoteKanbanDefs())
	idx := indexKanbanColumns(cols)
	seen := map[string]bool{}
	for i := range items {
		q := items[i]
		id := strings.TrimSpace(q.QuoteID)
		if id == "" || seen[id] {
			continue
		}
		b := NormalizeQuoteStatus(q.Status)
		j, ok := idx[b]
		if !ok {
			continue
		}
		seen[id] = true
		ref := q.DisplayNo()
		if s := q.SalesDisplayNo(); s != "" {
			ref = s + " / " + ref
		}
		cols[j].Items = append(cols[j].Items, KanbanCard{
			ID: id, RefID: id, RefNumber: ref, Title: q.Title,
			Href: "/quotes/" + id, EditHref: "/quotes/" + id + "/edit",
			OrgName: q.RecipientName, Extra: formatSalesAmount(q.Total) + "원",
			Bucket: b, AmountDesc: q.Total,
		})
	}
	v := finishKanbanView(cols)
	for i := range v.Columns {
		v.Columns[i].CountUnit = "건"
	}
	return v
}

func NormalizeQuoteKind(s string) string {
	switch strings.TrimSpace(s) {
	case QuoteKindDev, QuoteKindConstruction, QuoteKindSolution, QuoteKindMaint:
		return strings.TrimSpace(s)
	default:
		return ""
	}
}

func QuoteKindForm(kind string) string {
	if NormalizeQuoteKind(kind) == QuoteKindDev {
		return QuoteFormA2
	}
	if kind == "" {
		return ""
	}
	return QuoteFormA
}

func QuoteKindFromBizType(biz string) string {
	switch strings.TrimSpace(biz) {
	case "maintenance":
		return QuoteKindMaint
	case "develop":
		return QuoteKindDev
	case "construction":
		return QuoteKindConstruction
	case "build", "goods":
		return QuoteKindSolution
	default:
		return ""
	}
}

func QuoteKindFromContractTarget(target string) string {
	switch strings.TrimSpace(target) {
	case "construction":
		return QuoteKindConstruction
	case "goods_make", "goods_buy":
		return QuoteKindSolution
	case "service":
		return QuoteKindMaint
	default:
		return QuoteKindMaint
	}
}

func GroupLatestQuotes(items []SalesQuote) []SalesQuote {
	best := map[string]int{}
	for i := range items {
		no := strings.TrimSpace(items[i].QuoteNo)
		if no == "" {
			no = items[i].QuoteID
		}
		j, ok := best[no]
		if !ok || items[i].Rev > items[j].Rev {
			best[no] = i
		}
	}
	var out []SalesQuote
	seen := map[string]bool{}
	for i := range items {
		no := strings.TrimSpace(items[i].QuoteNo)
		if no == "" {
			no = items[i].QuoteID
		}
		if best[no] != i || seen[no] {
			continue
		}
		seen[no] = true
		q := items[i]
		q.MissingSales = strings.TrimSpace(q.SalesID) == ""
		for j := range items {
			jn := strings.TrimSpace(items[j].QuoteNo)
			if jn == "" {
				jn = items[j].QuoteID
			}
			if jn == no && items[j].Rev < q.Rev {
				q.Prev = append(q.Prev, items[j])
			}
		}
		out = append(out, q)
	}
	return out
}

func NormalizeQuotePurpose(s string) string {
	switch strings.TrimSpace(s) {
	case QuotePurposeBudget, QuotePurposeReference:
		return strings.TrimSpace(s)
	default:
		return QuotePurposeDeal
	}
}

func QuotePurposeLabel(s string) string {
	switch NormalizeQuotePurpose(s) {
	case QuotePurposeBudget:
		return "예산용"
	case QuotePurposeReference:
		return "참고"
	default:
		return "실거래"
	}
}

func QuotePurposeBadgeClass(s string) string {
	switch NormalizeQuotePurpose(s) {
	case QuotePurposeBudget:
		return "bg-violet-50 text-violet-800"
	case QuotePurposeReference:
		return "bg-slate-100 text-slate-600"
	default:
		return "bg-emerald-50 text-emerald-800"
	}
}

func (q *SalesQuote) ValidateOwner() error {
	if q == nil || strings.TrimSpace(q.OwnerName) == "" || strings.TrimSpace(q.OwnerPhone) == "" {
		return ErrQuoteOwnerRequired
	}
	return nil
}

func (q *SalesQuote) ValidatePurpose() error {
	if q == nil {
		return nil
	}
	q.Purpose = NormalizeQuotePurpose(q.Purpose)
	if q.Purpose == QuotePurposeBudget && q.BudgetYear <= 0 {
		return fmt.Errorf("예산용은 대상 연도가 필요합니다")
	}
	return nil
}

func (q *SalesQuote) DisplayNo() string {
	if q == nil {
		return ""
	}
	no := strings.TrimSpace(q.QuoteNo)
	if q.Rev > 0 && no != "" {
		return fmt.Sprintf("%s-%d", no, q.Rev)
	}
	return no
}

// QuoteXLSXBaseName 견적번호_수신기관_사업명. 빈 조각은 밑줄까지 뺀다. §49.4
func QuoteXLSXBaseName(quoteNo, recipient, salesName string) string {
	parts := make([]string, 0, 3)
	if p := sanitizeQuoteFilePart(quoteNo, 80); p != "" {
		parts = append(parts, p)
	}
	if p := sanitizeQuoteFilePart(recipient, 20); p != "" {
		parts = append(parts, p)
	}
	if p := sanitizeQuoteFilePart(salesName, 40); p != "" {
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return "quote"
	}
	return strings.Join(parts, "_")
}

func QuoteXLSXContentDisposition(base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "quote"
	}
	file := base + ".xlsx"
	ascii := quoteFileASCIIFallback(file)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii, url.PathEscape(file))
}

func sanitizeQuoteFilePart(s string, maxRunes int) string {
	s = strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(s), "\n", ""), "\r", "")
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			continue
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	rs := []rune(out)
	if maxRunes > 0 && len(rs) > maxRunes {
		out = string(rs[:maxRunes])
	}
	return strings.TrimSpace(out)
}

func quoteFileASCIIFallback(file string) string {
	for i := 0; i < len(file); i++ {
		if file[i] > 127 || file[i] < 32 {
			return "quote.xlsx"
		}
	}
	return strings.ReplaceAll(file, `"`, "")
}

func (q *SalesQuote) SalesDisplayNo() string {
	if q == nil {
		return ""
	}
	if s := strings.TrimSpace(q.SalesNo); s != "" {
		return s
	}
	return strings.TrimSpace(q.SalesID)
}

func (q *SalesQuote) QuoteYear() int {
	if q == nil {
		return 0
	}
	t, err := ParseQuoteDateISO(q.QuoteDate)
	if err != nil {
		return 0
	}
	return t.Year()
}

func (q *SalesQuote) InPipeline() bool {
	return q != nil && NormalizeQuotePurpose(q.Purpose) == QuotePurposeDeal
}

func ParseQuoteDateISO(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("견적일이 필요합니다")
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, fmt.Errorf("견적일이 올바르지 않습니다")
	}
	if t.Format("2006-01-02") != s {
		return time.Time{}, fmt.Errorf("견적일이 올바르지 않습니다")
	}
	return t, nil
}

func FormatQuoteDateKorean(iso string) string {
	t, err := ParseQuoteDateISO(iso)
	if err != nil {
		return strings.TrimSpace(iso)
	}
	return t.Format("2006년 01월 02일")
}

func FormatQuoteNo(iso string, seq int) string {
	t, err := ParseQuoteDateISO(iso)
	if err != nil || seq < 1 {
		return ""
	}
	return fmt.Sprintf("%s%s-%03d", QuoteNoPrefix, t.Format("20060102"), seq)
}

func AssertQuoteNoMatchesDate(no, iso string, legacy bool) error {
	no = strings.TrimSpace(no)
	t, err := ParseQuoteDateISO(iso)
	if err != nil {
		return err
	}
	if legacy {
		compact := strings.ReplaceAll(iso, "-", "")
		yy := compact[2:]
		if strings.Contains(no, compact) || strings.Contains(no, yy) || strings.Contains(no, t.Format("060102")) {
			return nil
		}
		return fmt.Errorf("견적번호와 견적일이 다릅니다")
	}
	day := t.Format("20060102")
	if !strings.HasPrefix(no, QuoteNoPrefix) || !strings.Contains(no, day) {
		return fmt.Errorf("견적번호와 견적일이 다릅니다")
	}
	return nil
}

func GroupSubtotals(lines []SalesQuoteLine) []QuoteGroupSubtotal {
	order := []string{}
	sum := map[string]int{}
	for _, ln := range PrepareQuoteLines(lines) {
		g := strings.TrimSpace(ln.GroupLabel)
		if g == "" {
			g = "(구분 없음)"
		}
		if _, ok := sum[g]; !ok {
			order = append(order, g)
		}
		sum[g] += LineAmount(ln)
	}
	out := make([]QuoteGroupSubtotal, 0, len(order))
	for _, g := range order {
		out = append(out, QuoteGroupSubtotal{Label: g, Sum: sum[g]})
	}
	return out
}

func AssertGroupSumEquals(lines []SalesQuoteLine, want int) error {
	got := 0
	for _, g := range GroupSubtotals(lines) {
		got += g.Sum
	}
	if got != want {
		return fmt.Errorf("그룹 소계 합(%d)이 소계(%d)와 다릅니다", got, want)
	}
	return nil
}

// ReverseQuoteLines 목표 총액(VAT 포함)에 맞게 단가를 비례 역산한다.
// 95-269: VAT 미포함 모드는 라인 합이 공급가이고 합계 = 공급가 + 부가세이므로, 공급가 목표를 목표/1.1 로 잡고
// 잔차 보정도 공급가 기준(차이/1.1)으로 한다. 포함 모드는 라인 합이 곧 합계다.
func ReverseQuoteLines(lines []SalesQuoteLine, target int, vatMode, roundRule string) []SalesQuoteLine {
	out := PrepareQuoteLines(lines)
	if target <= 0 || len(out) == 0 {
		return out
	}
	excluded := NormalizeVATMode(vatMode) != QuoteVATIncluded
	toSum := func(total int) int { // 합계 → 라인 합
		if excluded {
			return int(math.Round(float64(total) / 1.1))
		}
		return total
	}
	want := toSum(target)
	base := sumLineAmount(out)
	if base <= 0 {
		if len(out) == 1 && out[0].Qty > 0 {
			out[0].UnitPrice = want
			out[0].Amount = LineAmount(out[0])
		}
		return out
	}
	for i := range out {
		out[i].UnitPrice = int(float64(out[i].UnitPrice) * float64(want) / float64(base))
		out[i].Amount = LineAmount(out[i])
	}
	last := len(out) - 1
	for iter := 0; iter < 5 && out[last].Qty > 0; iter++ {
		tot := ComputeQuoteTotals(out, vatMode, roundRule)
		diff := target - tot.Total
		if diff == 0 {
			break
		}
		delta := toSum(diff)
		if delta == 0 {
			if diff > 0 {
				delta = 1
			} else {
				delta = -1
			}
		}
		step := int(math.Round(float64(delta) / out[last].Qty))
		if step == 0 {
			break
		}
		out[last].UnitPrice += step
		out[last].Amount = LineAmount(out[last])
	}
	return out
}

func RateDiffLabel(used, standard float64) string {
	if used <= 0 || standard <= 0 || used == standard {
		return ""
	}
	return fmt.Sprintf("표준 %g%% → %g%%", standard, used)
}

func BudgetFollowupActive(year int, today time.Time) bool {
	if year <= 0 || today.IsZero() {
		return false
	}
	return today.Year() == year && today.Month() <= 3
}

func (q SalesQuote) IsExpiredSent(today string) bool {
	if NormalizeQuoteStatus(q.Status) != QuoteStatusSent {
		return false
	}
	exp := q.expiryDate()
	return exp != "" && today > exp
}

func (q SalesQuote) IsExpiringSoon(today string) bool {
	if NormalizeQuoteStatus(q.Status) != QuoteStatusSent {
		return false
	}
	exp := q.expiryDate()
	if exp == "" || today > exp {
		return false
	}
	t, err := ParseQuoteDateISO(today)
	if err != nil {
		return false
	}
	e, err := ParseQuoteDateISO(exp)
	if err != nil {
		return false
	}
	return e.Sub(t).Hours() <= 7*24
}

func (q SalesQuote) ExpiryLabel(today string) string {
	if q.IsExpiredSent(today) {
		return "만료"
	}
	if q.IsExpiringSoon(today) {
		return "만료 임박"
	}
	return ""
}

func (q SalesQuote) expiryDate() string {
	t, err := ParseQuoteDateISO(q.QuoteDate)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, 14).Format("2006-01-02")
}

type QuoteListKPI struct {
	WaitSend    int
	MonthQuotes int
	AvgDiscount string
	WinRate     string
}

func BuildQuoteListKPI(items []SalesQuote, ym string) QuoteListKPI {
	ym = strings.TrimSpace(ym)
	if ym == "" {
		ym = time.Now().Format("2006-01")
	}
	k := QuoteListKPI{AvgDiscount: "—", WinRate: "—"}
	won, lost := 0, 0
	var discSum float64
	discN := 0
	for i := range items {
		q := items[i]
		st := NormalizeQuoteStatus(q.Status)
		if st == QuoteStatusDraft {
			k.WaitSend++
		}
		if len(q.QuoteDate) >= 7 && q.QuoteDate[:7] == ym {
			k.MonthQuotes++
		}
		if st == QuoteStatusWon {
			won++
		}
		if st == QuoteStatusLost {
			lost++
		}
		for _, ln := range q.Lines {
			if ln.DiscountRate > 0 {
				discSum += ln.DiscountRate
				discN++
			}
		}
	}
	k.WinRate = FormatSalesRate(won, won+lost)
	if discN > 0 {
		k.AvgDiscount = fmt.Sprintf("%.1f%%", discSum/float64(discN))
	}
	return k
}
