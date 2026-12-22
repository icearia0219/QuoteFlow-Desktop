package agent

import (
	"testing"
	"time"
)

func TestChineseDates(t *testing.T) {
	now := time.Date(2026, 12, 14, 14, 0, 0, 0, time.FixedZone("CST", 8*3600)) // Monday
	cases := map[string]string{
		"明天给答复": "2026-12-15", "后天回访": "2026-12-16", "三天后给我消息": "2026-12-17", "7天后联系": "2026-12-21",
		"周五前送货": "2026-12-18", "周日": "2026-12-20", "本周一": "2026-12-14", "下周三我联系你": "2026-12-23",
		"下星期天再说": "2026-12-27", "下下周五": "2027-01-01", "明年1月2号": "2027-01-02", "12月31日之前": "2026-12-31",
		"2027年02月01日": "2027-02-01", "2026-12-23 电话": "2026-12-23", "2027/1/7": "2027-01-07",
		"改成300个": "", "下周有空再说": "", "月底联系": "", "12月32号": "", "2027年2月29日": "", "上周三": "", "昨天": "", "带 2 个月质保": "",
	}
	for msg, expected := range cases {
		t.Run(msg, func(t *testing.T) {
			got := dateIn(msg, now)
			if got != expected {
				t.Fatalf("dateIn(%q) = %q, want %q", msg, got, expected)
			}
		})
	}
}

func TestQuantityWords(t *testing.T) {
	cases := map[string]int{
		"1": 1, "3,000": 3000, "2万": 20000, "12万": 120000, "一百": 100, "两百": 200, "三百五十": 350, "六千零五": 6005, "十": 10, "十二": 12, "二十一": 21, "十万": 100000, "一万三千": 13000, "三千五": -1, "半个": -1, "十几": -1, "十二三": -1,
	}
	for s, n := range cases {
		if got := positiveInt(s); got != n {
			t.Errorf("positiveInt(%q)=%d want %d", s, got, n)
		}
	}
}
