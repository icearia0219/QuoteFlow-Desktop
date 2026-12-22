package eval

import (
	"testing"
)

func TestTrajectorySuite(t *testing.T) {
	report := Run().Trajectory
	for _, c := range report.Cases {
		if !c.OK {
			t.Errorf("%s: want %s, got %s", c.Name, c.Expected, c.Actual)
		}
	}
	if report.Total < 20 || report.Fallbacks < 18 || report.ToolErrors < 16 || report.Passed != report.Total {
		t.Errorf("incomplete evaluation: totals %d, %d, %d", report.Total, report.Fallbacks, report.ToolErrors)
	}
	t.Logf("cases=%d passed=%d fallback=%d model=%d tool=%d rejected=%d", report.Total, report.Passed, report.Fallbacks, report.ModelCalls, report.ToolCalls, report.ToolErrors)
}

func TestTrajectoryDetectsFalseSuccess(t *testing.T) {
	cases := scenarios()
	good := cases[0]
	good.path = []string{"propose"}
	if evaluateTrajectory(good).OK {
		t.Fatal("accepted unexpected path")
	}
	invalid := cases[2]
	invalid.code = ""
	if evaluateTrajectory(invalid).OK {
		t.Fatal("correct price masked model failure")
	}
}
