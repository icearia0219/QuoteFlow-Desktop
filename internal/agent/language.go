package agent

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func has(s string, options ...string) bool {
	for _, part := range options {
		if part != "" && strings.Contains(s, part) {
			return true
		}
	}
	return false
}

func normalize(s string) string {
	return strings.ToLower(strings.TrimSpace(strings.Map(func(r rune) rune {
		if r >= '０' && r <= '９' || r >= 'Ａ' && r <= 'Ｚ' || r >= 'ａ' && r <= 'ｚ' {
			return r - 0xfee0
		}
		if r == '，' {
			return ','
		}
		if r == '　' || r == '\t' {
			return ' '
		}
		return r
	}, s)))
}

const digits = "(?:[0-9]+(?:,[0-9]{3})*万?|[零〇一二两三四五六七八九十百千万]+)"

var arabic = regexp.MustCompile("^[0-9]+(?:,[0-9]{3})*万?$")

// positiveInt deliberately rejects shorthand like 三千五, which could be 3005 or 3500.
func positiveInt(s string) int {
	s = strings.ReplaceAll(s, "两", "二")
	if arabic.MatchString(s) {
		scale := 1
		if strings.HasSuffix(s, "万") {
			scale = 10000
		}
		v, err := strconv.Atoi(strings.TrimSuffix(strings.ReplaceAll(s, ",", ""), "万"))
		if err == nil && v <= 100_000_000/scale {
			return v * scale
		}
		return -1
	}
	if left, right, ok := strings.Cut(s, "万"); ok {
		if strings.Contains(right, "万") {
			return -1
		}
		hi := positiveInt(left)
		if hi < 1 || hi > 9999 {
			return -1
		}
		if right == "" {
			return hi * 10000
		}
		if len([]rune(right)) < 2 {
			return -1
		}
		lo := positiveInt(strings.TrimPrefix(right, "零"))
		if lo < 1 || lo > 9999 {
			return -1
		}
		return hi*10000 + lo
	}
	total, digit, last := 0, 0, 10000
	zero := false
	for _, r := range strings.ReplaceAll(s, "〇", "零") {
		if r == '零' {
			if digit > 0 || total == 0 {
				return -1
			}
			zero = true
			continue
		}
		if d := strings.IndexRune("零一二三四五六七八九", r); d > 0 {
			if digit > 0 {
				return -1
			}
			digit = d / 3 // Chinese numerals above are three bytes in UTF-8.
			continue
		}
		scale := map[rune]int{'十': 10, '百': 100, '千': 1000}[r]
		if scale == 0 || scale >= last {
			return -1
		}
		if digit == 0 {
			if scale != 10 || total != 0 {
				return -1
			}
			digit = 1
		}
		total += digit * scale
		digit, last, zero = 0, scale, false
	}
	if total+digit == 0 || digit > 0 && total > 0 && last > 10 && !zero {
		return -1
	}
	return total + digit
}

var (
	absoluteDate = regexp.MustCompile("(?:(20[0-9]{2})[年./-])?([0-9]{1,2})[月./-]([0-9]{1,2})[日号]?")
	weekdayDate  = regexp.MustCompile("(上上|上|本|这|下下|下)?(?:周|星期|礼拜)([一二三四五六日天1-7])")
	relativeDate = regexp.MustCompile("(" + digits + ")\\s*天后")
)

func dateIn(s string, now time.Time) string {
	if m := weekdayDate.FindStringSubmatch(s); m != nil {
		if strings.HasPrefix(m[1], "上") {
			return ""
		}
		target := positiveInt(m[2])
		if m[2] == "天" || m[2] == "日" {
			target = 7
		}
		delta := target - 1 - (int(now.Weekday())+6)%7
		switch m[1] {
		case "下":
			delta += 7
		case "下下":
			delta += 14
		case "":
			if delta < 0 {
				delta += 7
			}
		}
		return now.AddDate(0, 0, delta).Format(time.DateOnly)
	}
	for plus, keyword := range []string{"今天", "明天", "后天", "大后天"} {
		if strings.Contains(s, keyword) {
			if plus == 2 && strings.Contains(s, "大后天") {
				plus = 3
			}
			return now.AddDate(0, 0, plus).Format(time.DateOnly)
		}
	}
	if m := relativeDate.FindStringSubmatch(s); m != nil {
		if days := positiveInt(m[1]); days > 0 && days <= 365 {
			return now.AddDate(0, 0, days).Format(time.DateOnly)
		}
	}
	for _, ix := range absoluteDate.FindAllStringSubmatchIndex(s, -1) {
		// A decimal unit price like 2.40 or a model number like A-12-01 is not a date.
		token := s[ix[0]:ix[1]]
		if ix[0] > 0 && (unicode.IsDigit(rune(s[ix[0]-1])) || s[ix[0]-1] == '-') {
			continue
		}
		if ix[1] < len(s) && (s[ix[1]] >= '0' && s[ix[1]] <= '9' || strings.HasPrefix(s[ix[1]:], "元")) {
			continue
		}
		if strings.Count(token, ".") == 1 {
			continue
		}
		year, month, day := now.Year(), positiveInt(s[ix[4]:ix[5]]), positiveInt(s[ix[6]:ix[7]])
		if ix[2] >= 0 {
			year = positiveInt(s[ix[2]:ix[3]])
		} else if has(s, "明年") {
			year++
		}
		date := time.Date(year, time.Month(month), day, 0, 0, 0, 0, now.Location())
		if ix[2] < 0 && date.Format(time.DateOnly) < now.Format(time.DateOnly) && !has(s, "今年") {
			date = date.AddDate(1, 0, 0)
		}
		if int(date.Month()) == month && date.Day() == day {
			return date.Format(time.DateOnly)
		}
	}
	return ""
}
