// Package sheets handles the three spreadsheet boundaries: product catalog,
// inbound customer inquiries and the customer-facing quotation.
package sheets

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

const (
	maxFile     = 5 << 20
	maxUnzipped = 32 << 20
	maxColumns  = 24
	maxProducts = 1000
	maxInquiry  = 100
)

var invalidFile = errors.New("无法读取文件，请使用未加密的 .xlsx 工作簿")

// Read XML first to reject formulas (including ones with no cached value)
// and pathological sheet dimensions before materializing any cells.
func inspect(data []byte, maxRows int) error {
	if len(data) > maxFile {
		return errors.New("Excel 文件不能超过 5 MB")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) > 512 {
		return invalidFile
	}
	remaining := uint64(maxUnzipped)
	for _, part := range z.File {
		if part.UncompressedSize64 > remaining {
			return errors.New("工作簿内容过大，请只保留需要导入的数据")
		}
		remaining -= part.UncompressedSize64
		if strings.HasSuffix(part.Name, "vbaProject.bin") {
			return errors.New("不支持含宏的工作簿")
		}
		if !strings.HasPrefix(part.Name, "xl/worksheets/") || !strings.HasSuffix(part.Name, ".xml") {
			continue
		}
		r, e := part.Open()
		if e != nil {
			return invalidFile
		}
		e = inspectSheet(xml.NewDecoder(r), maxRows)
		r.Close()
		if e != nil {
			return e
		}
	}
	return nil
}

func inspectSheet(dec *xml.Decoder, maxRows int) error {
	for {
		token, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return invalidFile
		}
		elem, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		switch elem.Name.Local {
		case "f":
			return errors.New("表格含公式，请将公式复制并粘贴为值后重试")
		case "row", "c":
			for _, a := range elem.Attr {
				if a.Name.Local != "r" {
					continue
				}
				if elem.Name.Local == "row" {
					n, err := strconv.Atoi(a.Value)
					if err != nil || n <= 0 {
						return invalidFile
					}
					if n > maxRows+1 {
						return fmt.Errorf("最多导入 %d 行数据，请检查表尾是否有多余的空行", maxRows)
					}
				} else {
					col, n, err := excelize.CellNameToCoordinates(a.Value)
					if err != nil || n > maxRows+1 || col > maxColumns {
						return fmt.Errorf("表格范围超出限制，最多 %d 行数据、%d 列", maxRows, maxColumns)
					}
				}
			}
		}
	}
}

type row struct {
	number int
	values map[string]string
}

func (r row) problem(msg string) error {
	return fmt.Errorf("第 %d 行，%s", r.number, msg)
}

// Accept reordered columns and familiar alternate labels but only consume
// the fields in the schema. The first spelling is used in our template.
type field struct {
	key      string
	required bool
	labels   []string
}

func readRows(data []byte, schema []field, limit int) ([]row, error) {
	if err := inspect(data, limit); err != nil {
		return nil, err
	}
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: maxUnzipped, UnzipXMLSizeLimit: 8 << 20})
	if err != nil {
		return nil, invalidFile
	}
	defer f.Close()
	sheet := f.GetSheetName(0)
	if sheet == "" {
		return nil, invalidFile
	}
	matrix, err := f.GetRows(sheet, excelize.Options{RawCellValue: true})
	if err != nil {
		return nil, invalidFile
	}
	if len(matrix) < 2 {
		return nil, errors.New("请在首张工作表第一行填写表头，第二行起填写数据")
	}
	if len(matrix) > limit+1 {
		return nil, fmt.Errorf("最多导入 %d 行数据", limit)
	}
	headers := map[string]int{}
	translate := map[string]string{}
	for _, c := range schema {
		for _, label := range c.labels {
			translate[normalize(label)] = c.key
		}
	}
	for i, label := range matrix[0] {
		if key, known := translate[normalize(label)]; known {
			if _, dup := headers[key]; dup {
				return nil, fmt.Errorf("表头重复，请检查「%s」列", label)
			}
			headers[key] = i
		}
	}
	for _, c := range schema {
		if _, ok := headers[c.key]; !ok && c.required {
			return nil, fmt.Errorf("缺少「%s」列，请对照模板调整表头", c.labels[0])
		}
	}
	var rows []row
	for j, line := range matrix[1:] {
		r := row{j + 2, make(map[string]string)}
		nonEmpty := false
		for _, s := range line {
			if strings.TrimSpace(s) != "" {
				nonEmpty = true
				break
			}
		}
		if !nonEmpty {
			continue
		}
		for name, i := range headers {
			if i < len(line) {
				value := strings.TrimSpace(line[i])
				if utf8.RuneCountInString(value) > 1000 || strings.IndexFunc(value, unicode.IsControl) >= 0 {
					return nil, r.problem("单元格内容过长或含控制字符，请使用单行文本")
				}
				r.values[name] = value
			}
		}
		rows = append(rows, r)
	}
	if len(rows) == 0 {
		return nil, errors.New("首张工作表没有可导入的数据")
	}
	return rows, nil
}

func normalize(s string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", "（", "(", "）", ")", "：", ":", "*", "").Replace(strings.TrimSpace(s)))
}

func integer(s string, min, max int) (int, bool) {
	v, err := strconv.Atoi(s)
	return v, err == nil && v >= min && v <= max
}
