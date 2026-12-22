package sheets

import (
	"fmt"

	"github.com/xuri/excelize/v2"
)

const (
	ink      = "17324D"
	body     = "213B50"
	muted    = "526879"
	accent   = "087E67"
	pale     = "E5F4F0"
	white    = "FFFFFF"
	tint     = "F4F7FA"
	currency = `"¥" #,##0.00`
)

type book struct {
	file  *excelize.File
	sheet string
	err   error
}

func (b *book) check(err error) {
	if b.err == nil {
		b.err = err
	}
}

func newBook(sheet string, widths ...float64) *book {
	f := excelize.NewFile()
	b := &book{file: f, sheet: sheet}
	b.check(f.SetSheetName("Sheet1", sheet))
	on, off := true, false
	b.check(f.SetSheetView(sheet, 0, &excelize.ViewOptions{ShowGridLines: &off}))
	tabColor := "FF" + accent
	b.check(f.SetSheetProps(sheet, &excelize.SheetPropsOptions{FitToPage: &on, TabColorRGB: &tabColor}))
	a4, width, height := 9, 1, 0
	b.check(f.SetPageLayout(sheet, &excelize.PageLayoutOptions{Size: &a4, FitToWidth: &width, FitToHeight: &height}))
	side, top := 0.25, 0.55
	b.check(f.SetPageMargins(sheet, &excelize.PageLayoutMarginsOptions{Left: &side, Right: &side, Top: &top, Bottom: &top, Horizontally: &on}))
	b.check(f.SetHeaderFooter(sheet, &excelize.HeaderFooterOptions{OddFooter: "&LQuoteFlow&R&P / &N"}))
	for i, w := range widths {
		col := string(rune('A' + i))
		b.check(f.SetColWidth(sheet, col, col, w))
	}
	return b
}

func (b *book) finish() ([]byte, error) {
	defer b.file.Close()
	if b.err != nil {
		return nil, b.err
	}
	buf, err := b.file.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (b *book) style(bg, fg string, size float64, bold bool, align, numberFormat string) int {
	s := excelize.Style{
		Font:      &excelize.Font{Family: "Microsoft YaHei", Size: size, Color: fg, Bold: bold},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{bg}, Pattern: 1},
		Alignment: &excelize.Alignment{Vertical: "center", Horizontal: align, ShrinkToFit: true},
	}
	if align != "center" {
		s.Alignment.Indent = 1
	}
	if numberFormat != "" {
		s.CustomNumFmt = &numberFormat
	}
	id, err := b.file.NewStyle(&s)
	b.check(err)
	return id
}

// fen is used only for numeric cells. All user-controlled strings are written
// explicitly as text even if they begin with '=' or contain leading zeros.
type fen int64

func (v fen) String() string { return fmt.Sprintf("%d.%02d", v/100, v%100) }

func (b *book) put(start, end string, value any, style int) {
	if b.err != nil {
		return
	}
	if end == "" {
		end = start
	} else if start != end {
		b.check(b.file.MergeCell(b.sheet, start, end))
	}
	switch v := value.(type) {
	case string:
		b.check(b.file.SetCellStr(b.sheet, start, v))
	case fen:
		if v >= 1e15 { // Excel stores at most 15 significant digits
			b.check(b.file.SetCellStr(b.sheet, start, "¥ "+v.String()))
		} else {
			b.check(b.file.SetCellDefault(b.sheet, start, v.String()))
		}
	default:
		b.check(b.file.SetCellValue(b.sheet, start, v))
	}
	b.check(b.file.SetCellStyle(b.sheet, start, end, style))
}

func (b *book) row(n int, height float64, styles []int, values ...any) {
	b.check(b.file.SetRowHeight(b.sheet, n, height))
	for i, v := range values {
		b.put(fmt.Sprintf("%c%d", 'A'+i, n), "", v, styles[i])
	}
}

func (b *book) header(n int, titles ...string) {
	b.check(b.file.SetRowHeight(b.sheet, n, 30))
	s := b.style(ink, white, 11, true, "center", "")
	for i, v := range titles {
		b.put(fmt.Sprintf("%c%d", 'A'+i, n), "", v, s)
	}
	b.check(b.file.SetPanes(b.sheet, &excelize.Panes{Freeze: true, YSplit: n, TopLeftCell: fmt.Sprintf("A%d", n+1), ActivePane: "bottomLeft"}))
}

// cells builds styles for the alternating table rows, one letter per column.
// L=left, C=center, P=price, Q=quantity, T=text (preserve zero-padded SKUs).
func (b *book) cells(alignments string) [2][]int {
	var styles [2][]int
	for i, bg := range []string{white, tint} {
		for _, align := range alignments {
			a, format := "left", ""
			switch align {
			case 'C':
				a = "center"
			case 'P':
				a, format = "right", currency
			case 'Q':
				a, format = "right", "#,##0"
			case 'T':
				format = "@"
			}
			styles[i] = append(styles[i], b.style(bg, body, 10.5, false, a, format))
		}
	}
	return styles
}
