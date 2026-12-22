package agent

import (
	"regexp"
	"slices"
	"strings"

	"quoteflow/internal/domain"
)

// Match only explicit catalog colors. A color attached to a logo describes
// the printing, not necessarily the base product.
const colorStem = "(?:黑|白|红|蓝|绿|黄|紫|灰|橙|棕|粉|金|银|米|咖啡|透明|原)"

var colorInText = regexp.MustCompile(colorStem + "色")
var mixedColorPrefix = regexp.MustCompile(colorStem + "色?$")

var inkColor = regexp.MustCompile("(?:加印|印刷|印上|印|烫印) *" + colorInText.String() + "|" + colorInText.String() + " *(?:的)?(?:logo|图案|文字|印刷|字样)")
var colorSuffix = regexp.MustCompile("^(?:要|换成|颜色选|颜色要|颜色是)?" + colorInText.String() + "(?:款|的)?(?:吧|就行|可以吗|多少钱)?$")

func productColor(s string) string {
	return colorInText.FindString(inkColor.ReplaceAllString(s, ""))
}

// Keep a trailing color with its immediately preceding product so a comma
// cannot silently remove a required variant from the inquiry.
func productClauses(message string, catalog []domain.Product) []string {
	var parts []string
	for _, part := range clauses(message) {
		if part == "" {
			continue
		}
		if i := len(parts) - 1; i >= 0 && colorSuffix.MatchString(normalize(part)) {
			if i > 0 && quantityOnly.MatchString(normalize(parts[i])) && matchProducts(normalize(parts[i-1]), catalog).term != "" {
				// An intervening quantity still belongs to the named product.
				parts[i-1] += "，" + parts[i] + "，" + part
				parts = parts[:i]
				continue
			}
			if matchProducts(normalize(parts[i]), catalog).term != "" {
				parts[i] += "，" + part
				continue
			}
		}
		parts = append(parts, part)
	}
	return parts
}

var (
	sizeSwap      = regexp.MustCompile(`(?:换|改)(?:成|为|用|到)?\s*(?:白色)?(` + sizeInText.String() + `)`)
	rejectedSize  = regexp.MustCompile(`^不是` + sizeInText.String() + `的?`)
	correctedSize = regexp.MustCompile(`^(?:是|要)?` + sizeInText.String())
)

const sizeMergeQuestion = "请确认换规格后每款商品的数量。"

// Replace a single row only within the same catalog family and unit. Keep
// the source row intact until resolveLine has verified the new unit price.
func replaceSize(req domain.Request, s, source string, qty int, hasQty bool, r *plan) bool {
	ix := sizeSwap.FindStringSubmatchIndex(s)
	if ix == nil || has(s, "别改", "不改", "不要改", "不换", "别换", "不要换") {
		return false
	}
	prefix := s[:ix[0]]
	targetSize := s[ix[2]:ix[3]]
	originalSize := sizeInText.FindString(prefix)
	scope := matchProducts(prefix, req.Products)
	var sources []domain.Product
	for _, row := range req.Current.Items {
		p, ok := bySKU(req.Products, row.SKU)
		if !ok || row.ProductID != p.ID || !sizeSuffix.MatchString(p.Name) || row.Unit != p.Unit {
			continue
		}
		if originalSize != "" && originalSize != sizeInText.FindString(p.Name) {
			continue
		}
		if scope.term != "" && !slices.ContainsFunc(scope.products, func(option domain.Product) bool { return option.ID == p.ID }) {
			continue
		}
		sources = append(sources, p)
	}
	if len(sources) == 0 {
		return false
	}
	uncertain := func() bool {
		r.Questions = addUnique(r.Questions, sizeMergeQuestion)
		return true
	}
	if len(sources) != 1 {
		return uncertain()
	}
	from := sources[0]
	stem := strings.TrimSpace(sizeSuffix.ReplaceAllString(from.Name, ""))
	var group, targets []domain.Product
	for _, p := range req.Products {
		if p.Unit != from.Unit || strings.TrimSpace(sizeSuffix.ReplaceAllString(p.Name, "")) != stem {
			continue
		}
		group = append(group, p)
		if sizeInText.FindString(p.Name) == targetSize {
			targets = append(targets, p)
		}
	}
	if !hasQty {
		qty = req.Current.Items[itemAt(req.Current.Items, from.ID)].Qty
		if n := len(r.Changes); n > 0 && r.Changes[n-1].SKU == from.SKU && r.Changes[n-1].Action == "set" {
			qty = r.Changes[n-1].Qty
		}
	}
	unavailable := targetSize
	if color := productColor(s); color != "" && color != productColor(stem) {
		unavailable = color
		targets = nil
	}
	if len(targets) == 0 {
		r.Questions = addUnique(r.Questions, askSpec(match{term: stem, products: group}, qty)+"未匹配规格「"+unavailable+"」。")
		return true
	}
	if len(targets) != 1 || qty <= 0 || needsConversion(s, from) {
		return uncertain()
	}
	target := targets[0]
	if target.ID == from.ID {
		return false
	}
	if itemAt(req.Current.Items, target.ID) >= 0 {
		return uncertain()
	}
	// A preceding "小号不要了" is part of this same replacement.
	if n := len(r.Changes); n > 0 && r.Changes[n-1].Action == "remove" && r.Changes[n-1].SKU == from.SKU {
		r.Changes = r.Changes[:n-1]
	}
	r.Changes = append(r.Changes, change{SKU: target.SKU, replaces: from.SKU, Action: "set", Qty: qty, Source: source, Price: offeredPrice(s), PriceDate: requestedPriceDate(s, req.Now)})
	return true
}

func unavailableVariant(s string, m match, catalog []domain.Product) (string, match) {
	if len(m.products) == 0 {
		if size := sizeInText.FindString(s); size != "" {
			alternatives := matchProducts(strings.ReplaceAll(s, size, ""), catalog)
			if len(alternatives.products) > 0 {
				return size, alternatives
			}
		}
		return "", match{}
	}
	color := productColor(s)
	if color == "" {
		return "", match{}
	}
	for _, p := range m.products {
		existing := colorInText.FindString(p.Name)
		if existing == color || existing == "" {
			return "", match{}
		}
	}
	// Preserve an already resolved size when asking for a different color.
	if len(m.products) == 1 {
		m.term = m.products[0].Name
	}
	return color, m
}
