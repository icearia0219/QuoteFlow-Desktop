package eval

import (
	"reflect"
	"sync"
	"testing"
)

func TestOfflineRun(t *testing.T) {
	var wg sync.WaitGroup
	var reports [2]Report
	for i := range reports {
		wg.Add(1)
		go func() { defer wg.Done(); reports[i] = Run() }()
	}
	wg.Wait()
	r := reports[0]
	if !reflect.DeepEqual(reports[0].Cases, reports[1].Cases) {
		t.Fatal("parallel results differ")
	}
	if r.Total < 100 || r.Total != len(r.Cases) {
		t.Errorf("bad case count %d", r.Total)
	}
	for _, c := range r.Cases {
		if !c.OK {
			t.Errorf("%s / %s: got %s, want %s", c.Group, c.Input, c.Actual, c.Expected)
		}
	}
	t.Logf("%d/%d passed in %dms", r.Passed, r.Total, r.DurationMs)
}
