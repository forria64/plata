// Command plata runs the plata MCP server and read-only terminal
// browser.
//
// Startup: resolve paths, seed the config tree, load the config and the
// secrets file, open the shared database, upsert the platform rows,
// build the platform registry, then run enabled services or the
// requested subcommand.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forria/plata/internal/config"
	"github.com/forria/plata/internal/platforms"
	"github.com/forria/plata/internal/query"
	"github.com/forria/plata/internal/server"
	"github.com/forria/plata/internal/store"
	"github.com/forria/plata/internal/tui"
)

const usageText = "usage: plata [tui|help]\n\n" +
	"  plata       run enabled services from config (MCP stdio and TUI SSH)\n" +
	"  plata tui   run the local terminal browser\n" +
	"  plata help  show this help (-h and --help are aliases)\n"

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "plata: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if len(args) == 0 {
		return runServices(logger)
	}
	switch args[0] {
	case "tui":
		if len(args[1:]) > 0 {
			return fmt.Errorf("tui takes no arguments\n%s", usageText)
		}
		return runTUI(logger)
	case "help", "-h", "--help":
		if len(args[1:]) > 0 {
			return fmt.Errorf("help takes no arguments\n%s", usageText)
		}
		_, err := fmt.Fprint(stdout, usageText)
		return err
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], usageText)
	}
}

type bootstrapped struct {
	paths    config.Paths
	cfg      *config.Config
	store    *store.Store
	shared   *store.SharedDB
	registry *platforms.Registry
	enabled  map[string]bool
}

func bootstrap() (*bootstrapped, error) {
	paths, err := config.ResolvePaths()
	if err != nil {
		return nil, err
	}
	if err := config.Seed(paths); err != nil {
		return nil, err
	}
	cfg, err := config.Load(paths.ConfigDir)
	if err != nil {
		return nil, err
	}
	secrets, err := config.LoadSecrets(paths.SecretsPath)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	st, err := store.New(paths.DataDir)
	if err != nil {
		return nil, err
	}
	shared, err := st.OpenShared(ctx)
	if err != nil {
		return nil, err
	}
	registry, enabled, err := wirePlatforms(cfg, secrets)
	if err != nil {
		_ = shared.Close()
		return nil, err
	}
	for _, name := range registryNames(registry) {
		if err := shared.UpsertPlatform(ctx, name, enabled[name]); err != nil {
			_ = shared.Close()
			return nil, fmt.Errorf("registering platform %s: %w", name, err)
		}
	}
	return &bootstrapped{
		paths: paths, cfg: cfg, store: st, shared: shared,
		registry: registry, enabled: enabled,
	}, nil
}

func (b *bootstrapped) close() {
	_ = b.shared.Close()
}

func newQueryService(boot *bootstrapped) *query.Service {
	return query.NewService(
		boot.registry, boot.enabled,
		query.NewCache(boot.store, boot.cfg.Cache.TTLHours),
		query.OptionsFromConfig(boot.cfg),
	)
}

func buildTUIOptions(cfg *config.Config) tui.Options {
	return tui.Options{
		Version:   version,
		ThemeMode: cfg.TUI.Theme,
		Theme:     tuiThemeSpec(cfg.Theme),
	}
}

func tuiThemeSpec(theme config.ThemeFile) tui.ThemeSpec {
	convertToken := func(style config.ThemeStyle) tui.ThemeTokenSpec {
		return tui.ThemeTokenSpec{
			Fg: style.Fg, Bg: style.Bg, Bold: style.Bold, Italic: style.Italic,
			Underline: style.Underline, Faint: style.Faint, Reverse: style.Reverse,
		}
	}
	convert := func(colors config.ThemeColors) tui.ThemeColors {
		return tui.ThemeColors{
			Text: convertToken(colors.Text), Muted: convertToken(colors.Muted),
			Accent: convertToken(colors.Accent), Link: convertToken(colors.Link),
			Info: convertToken(colors.Info), Success: convertToken(colors.Success),
			Warning: convertToken(colors.Warning), Error: convertToken(colors.Error),
		}
	}
	return tui.ThemeSpec{Light: convert(theme.Light), Dark: convert(theme.Dark)}
}

type service struct {
	name string
	run  func(context.Context) error
}

func planServices(cfg *config.Config) (mcpEnabled, sshEnabled bool, err error) {
	mcpEnabled = cfg.MCP.Enabled
	sshEnabled = cfg.TUI.Enabled && cfg.TUI.SSHEnabled
	if !mcpEnabled && !sshEnabled {
		return false, false, errors.New("no services enabled in config")
	}
	return mcpEnabled, sshEnabled, nil
}

func runServices(logger *slog.Logger) error {
	boot, err := bootstrap()
	if err != nil {
		return err
	}
	defer boot.close()
	mcpEnabled, sshEnabled, err := planServices(boot.cfg)
	if err != nil {
		return err
	}

	var (
		foreground service
		background []service
		sshService *tuiSSHService
	)
	if mcpEnabled {
		serverInstance := &server.Server{
			Registry: boot.registry,
			Enabled:  boot.enabled,
			Cache:    query.NewCache(boot.store, boot.cfg.Cache.TTLHours),
			Config:   boot.cfg,
			Logger:   logger,
		}
		mcpServer := mcp.NewServer(
			&mcp.Implementation{Name: "plata", Version: version}, nil)
		serverInstance.Register(mcpServer)
		foreground = service{name: "mcp", run: func(ctx context.Context) error {
			return mcpServer.Run(ctx, &mcp.StdioTransport{})
		}}
	}
	if sshEnabled {
		sshService, err = newTUISSHService(boot, logger)
		if err != nil {
			return err
		}
		if mcpEnabled {
			background = append(background, service{name: "tui-ssh", run: sshService.run})
		} else {
			foreground = service{name: "tui-ssh", run: sshService.run}
		}
	}
	if foreground.run == nil {
		return errors.New("no foreground service available")
	}

	runCtx, stop := signal.NotifyContext(
		context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var wait sync.WaitGroup
	for _, lane := range background {
		wait.Go(func() {
			if err := lane.run(runCtx); err != nil {
				logger.Warn("background service stopped", "service", lane.name, "error", err)
			}
		})
	}
	logger.Info("plata ready", "mode", "services", "mcp", mcpEnabled, "ssh", sshEnabled)
	runErr := foreground.run(runCtx)
	stop()
	wait.Wait()
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		return fmt.Errorf("running %s: %w", foreground.name, runErr)
	}
	return nil
}

func runTUI(logger *slog.Logger) error {
	boot, err := bootstrap()
	if err != nil {
		return err
	}
	defer boot.close()

	service := newQueryService(boot)
	logger.Info("plata ready", "mode", "tui")
	program := tea.NewProgram(tui.NewModel(service, buildTUIOptions(boot.cfg)))
	if _, err := program.Run(); err != nil {
		return fmt.Errorf("running TUI: %w", err)
	}
	return nil
}

// version is the reported server version.
const version = "2.0.0"
