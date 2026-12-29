//go:build ignore

// Reference driver for the loopback fixture only.
package main

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/providers/uniai"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/quailyquaily/mistermorph/tools/builtin"
)

func main() {
	start := time.Now()
	var first sync.Once
	dir, _ := os.Getwd()
	roots := pathroots.New(dir, dir, dir)
	client, err := uniai.New(uniai.Config{Provider: "openai", Model: "demo", APIKey: "local", Endpoint: os.Getenv("OPENAI_BASE_URL")})
	if err != nil {
		panic(err)
	}
	reg := tools.NewRegistry()
	reg.Register(builtin.NewReadFileToolWithDenyPaths(65536, nil, roots))
	reg.Register(builtin.NewWriteFileTool(true, 65536, roots))
	spec := agent.DefaultPromptSpec()
	e := agent.New(client, reg, agent.Config{MaxSteps: 6}, spec)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	task := os.Args[len(os.Args)-1]
	final, _, err := e.Run(ctx, task, agent.RunOptions{Model: "demo", OnStream: func(ev llm.StreamEvent) error {
		if ev.Delta != "" || ev.ToolCallDelta != nil {
			first.Do(func() { fmt.Fprintf(os.Stderr, "first_ms=%.3f\n", time.Since(start).Seconds()*1000) })
		}
		if task == "cancel" {
			cancel()
			return ctx.Err()
		}
		return nil
	}})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(final.Output)
}
