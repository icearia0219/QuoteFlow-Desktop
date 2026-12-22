package agent

import (
	"regexp"
	"slices"
	"strings"

	"quoteflow/internal/domain"
)

// A positive answer to “which size should we leave out?” can instead name the
// size to keep. A bare size still answers the original cancellation question.
var keepIntent = regexp.MustCompile("(?:不要|别|不必|不用|不|无需)(?:再)?(?:取消|去掉|删掉|移除|删除|去除)|(?:不是|没说)(?:要|让你|叫你)?(?:取消|不要|去掉|删掉|删除|移除)|保留|留着|只留|都留|都要(?:了|吧)?$")

func preserveCurrent(req domain.Request, s, source string, m match, pending []string, r *plan) bool {
	if req.Current == nil {
		return false
	}
	scope := m.products
	pendingIndex := -1
	for i, q := range pending {
		if !strings.HasSuffix(q, cancelSpec) {
			continue
		}
		fields := questionRE.FindStringSubmatch(q)
		if fields == nil {
			continue
		}
		group := matchProducts(normalize(fields[2]), req.Products).products
		if m.term != "" && !slices.ContainsFunc(group, func(p domain.Product) bool {
			return slices.ContainsFunc(m.products, func(candidate domain.Product) bool { return candidate.ID == p.ID })
		}) {
			continue
		}
		scope, pendingIndex = group, i
		break
	}
	if pendingIndex < 0 && m.term == "" {
		scope = req.Products
	}
	size := sizeInText.FindString(s)
	var keep, other []domain.Product
	for _, p := range scope {
		if itemAt(req.Current.Items, p.ID) < 0 {
			continue
		}
		if size != "" && sizeInText.FindString(p.Name) != size {
			other = append(other, p)
		} else {
			keep = append(keep, p)
		}
	}
	if len(keep) == 0 {
		return false
	}
	for _, p := range keep {
		r.Keep = addUnique(r.Keep, p.SKU)
	}
	if pendingIndex >= 0 {
		pending[pendingIndex] = ""
		// “只留小号” excludes other sizes only within the pending group.
		if has(s, "只留", "只保留") && len(keep) == 1 {
			for _, p := range other {
				r.Changes = append(r.Changes, change{SKU: p.SKU, Action: "remove", Source: source})
			}
		}
	}
	return true
}
