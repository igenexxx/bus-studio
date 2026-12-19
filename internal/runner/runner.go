package runner

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"bus-studio/internal/busdrv"
	"bus-studio/internal/busengine"
	"bus-studio/internal/busml"
	"bus-studio/internal/busstore"
	"bus-studio/internal/config"
	"bus-studio/internal/fb"
	"bus-studio/internal/input"
	"bus-studio/internal/mcpserver"
	"bus-studio/internal/ui"
)

const probeTicks = 3

// Options configures bus-studio CLI execution modes and optional DI overrides for tests.
type Options struct {
	SimMode          bool
	SimScene         string
	ProbeMode        bool
	MCPMode          bool
	ConfigPath       string
	FBPath           string
	DataDir          string
	ModelOverrideDir string
	Stdin            io.Reader
	Stdout           io.Writer
	Stderr           io.Writer
}

// Run is the Composition Root wiring config, 6-model .czml suite (Domains 23-28),
// hardware/sim transport, BusStore, BusEngine, MCP server, probe output, and interactive UI.
func Run(ctx context.Context, opts Options) error {
	stdin, stdout := resolveIO(opts)

	cfgPath, cfg, err := loadRuntimeConfig(opts)
	if err != nil {
		return err
	}

	// Enforce Default-Deny MCP Opt-In Invariant before touching hardware or starting background loops.
	if opts.MCPMode {
		if err := mcpserver.CheckOptIn(cfg.MCPEnabled); err != nil {
			return err
		}
	}

	overrideDir := resolveOverrideDir(opts)
	suite, err := busml.LoadDefaultSuite(overrideDir)
	if err != nil {
		return fmt.Errorf("bus-studio: load neural suite: %w", err)
	}

	tr := buildTransport(opts)
	eng, err := buildEngine(tr, suite, cfg, cfgPath, opts.DataDir)
	if err != nil {
		return err
	}
	defer eng.Stop()

	if opts.ProbeMode {
		return runProbe(stdout, eng, cfg)
	}

	eng.Start(ctx)

	if opts.MCPMode {
		srv := mcpserver.NewServer(eng, overrideDir)
		return srv.ServeStdio(ctx, stdin, stdout)
	}

	return runInteractiveUI(ctx, opts, eng, cfgPath)
}

func resolveIO(opts Options) (io.Reader, io.Writer) {
	stdin := opts.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	stdout := opts.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	return stdin, stdout
}

func loadRuntimeConfig(opts Options) (string, config.Settings, error) {
	cfgPath := opts.ConfigPath
	if cfgPath == "" {
		var err error
		cfgPath, err = config.DefaultConfigPath()
		if err != nil {
			return "", config.Settings{}, err
		}
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return "", config.Settings{}, err
	}
	return cfgPath, cfg, nil
}

func resolveOverrideDir(opts Options) string {
	if opts.ModelOverrideDir != "" {
		return opts.ModelOverrideDir
	}
	dir, _ := config.DefaultModelOverrideDir()
	return dir
}

func buildTransport(opts Options) busdrv.Transport {
	if !opts.SimMode && busdrv.IsHardwareAvailable() {
		return busdrv.NewLinuxTransport()
	}
	scene, _ := busdrv.ParseSimScene(opts.SimScene)
	return busdrv.NewSimTransport(scene)
}

func buildEngine(
	tr busdrv.Transport,
	suite *busml.Suite,
	cfg config.Settings,
	cfgPath string,
	dataDirOverride string,
) (*busengine.Engine, error) {
	dataDir := dataDirOverride
	if dataDir == "" {
		var err error
		dataDir, err = config.DefaultDataDir()
		if err != nil {
			return nil, fmt.Errorf("bus-studio: resolve data dir: %w", err)
		}
	}
	cfgDir := filepath.Dir(cfgPath)
	store := busstore.NewStore(dataDir)
	known := busstore.NewKnownI2CEnvStore(filepath.Join(cfgDir, "known_env.json"))
	fps := busstore.NewFingerprintStore(filepath.Join(cfgDir, "fingerprints.json"))
	return busengine.NewEngine(tr, suite, store, known, fps, cfgPath, cfg), nil
}

func runProbe(w io.Writer, eng *busengine.Engine, cfg config.Settings) error {
	for range probeTicks {
		eng.TickOnce(time.Now().UTC())
	}
	_, _ = eng.ScanI2C(cfg.DefaultI2CBus)
	_, _ = eng.RefreshGPIO()
	_, _ = eng.RefreshUARTPorts()

	snap := eng.Snapshot()
	models := snap.Models
	if models == nil {
		models = []busml.ModelInfo{}
	}
	out := map[string]any{
		"model_count": len(models),
		"models":      models,
		"verdict":     snap.Verdict,
		"advisor":     snap.Advisor,
		"i2c":         snap.I2C,
		"power":       snap.Power,
		"rails":       snap.Rails,
		"gpio":        snap.GPIO,
		"uart":        snap.UART,
		"esp":         snap.ESP,
		"blackbox":    snap.BlackBox,
		"sim_mode":    snap.SimMode,
		"sim_scene":   snap.SimScene,
		"settings":    snap.Settings,
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func runInteractiveUI(
	ctx context.Context,
	opts Options,
	eng *busengine.Engine,
	cfgPath string,
) error {
	fbPath := cmp.Or(opts.FBPath, "/dev/fb0")
	if opts.SimMode || !busdrv.IsHardwareAvailable() {
		if _, err := os.Stat(fbPath); err != nil {
			fbPath = ""
		}
	}
	canvas, err := fb.NewCanvas(fbPath)
	if err != nil {
		return fmt.Errorf("bus-studio: open framebuffer %s: %w", fbPath, err)
	}
	defer func() { _ = canvas.Close() }()

	keys := input.StartEvdevReader()
	defer func() { _ = keys.Close() }()

	app := ui.NewApp(eng, canvas, keys.KeyEvents(), cfgPath)
	return app.Run(ctx)
}
