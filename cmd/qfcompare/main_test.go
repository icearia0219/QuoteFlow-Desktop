package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestOfflineCLI(t *testing.T) {
	t.Setenv("QUOTEFLOW_API_KEY", "")
	var stdout, stderr bytes.Buffer
	if run(context.Background(), []string{"-limit", "1"}, &stdout, &stderr) != 0 || stderr.Len() != 0 {
		t.Fatal(stderr.String())
	}
	var r struct {
		Mode      string
		OK        bool
		Attempted int
	}
	if json.Unmarshal(stdout.Bytes(), &r) != nil || r.Mode != "scripted" || !r.OK || r.Attempted != 1 {
		t.Fatal("expected a single scripted case")
	}
}

func TestCLIRejectsInvalidOptions(t *testing.T) {
	t.Setenv("QUOTEFLOW_API_KEY", "")
	for _, args := range [][]string{{"-live"}, {"-timeout=0"}, {"-timeout=181s"}, {"-limit=9"}, {"-key=private-test"}, {"private-test"}} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != 2 || stdout.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), "private-test") {
			t.Fatal("invalid options not rejected safely")
		}
	}
}
