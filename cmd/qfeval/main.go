// Command qfeval runs both suites offline and returns a failing exit code for regression.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"quoteflow/internal/eval"
)

func main() {
	report := eval.Run()
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if report.Passed != report.Total || report.Trajectory.Passed != report.Trajectory.Total {
		os.Exit(1)
	}
}
