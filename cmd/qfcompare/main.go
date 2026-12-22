// Command qfcompare contrasts local rules and assisted analysis on fixed cases.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"quoteflow/internal/eval"
)

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("qfcompare", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // never echo malformed arguments or credentials
	live := flags.Bool("live", false, "使用环境中配置的模型服务，可能计费")
	limit := flags.Int("limit", eval.CompareCaseCount(), "按固定顺序运行前 N 例")
	timeout := flags.Duration("timeout", eval.CompareMaxTime, "总时限，最长 3m")
	err := flags.Parse(args)
	if err != nil || flags.NArg() != 0 || *timeout <= 0 || *timeout > eval.CompareMaxTime {
		fmt.Fprintln(stderr, "用法  qfcompare [-limit N] [-timeout 30s] [-live]")
		flags.SetOutput(stderr)
		flags.PrintDefaults()
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *live {
		fmt.Fprintln(stderr, "已显式选择真实模型。仅发送内置合成场景，模型请求可能计费。")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	r, err := eval.Compare(ctx, *live, *limit)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if enc.Encode(r) != nil {
		fmt.Fprintln(stderr, "无法写入评测报告")
		return 2
	}
	if !r.OK {
		return 1
	}
	return 0
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
