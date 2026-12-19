package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"bus-studio/internal/runner"
)

func main() {
	var opts runner.Options
	flag.BoolVar(&opts.SimMode, "sim", false, "Run with deterministic synthetic bus hardware simulator")
	flag.StringVar(&opts.SimScene, "scene", "", "Simulator scene (idle|bme280|esp|wrongbaud|spi|servo|floating|brownout|gps)")
	flag.BoolVar(&opts.ProbeMode, "probe", false, "Probe buses, power/ADC, 3-model .czml suite, print JSON, and exit")
	flag.BoolVar(&opts.MCPMode, "mcp", false, "Run JSON-RPC 2.0 stdio MCP server (must be enabled in Settings)")
	flag.StringVar(&opts.ConfigPath, "config", "", "Override config.json path")
	flag.StringVar(&opts.FBPath, "fb", "", "Framebuffer device path (default /dev/fb0)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := runner.Run(ctx, opts); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}
