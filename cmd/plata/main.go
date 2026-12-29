// Command plata runs the plata MCP server and read-only terminal
// browser.
//
// Startup: resolve paths, seed the config tree, load the config and the
// secrets file, open the shared database, build the platform registry,
// upsert the platform rows, then run enabled services or the requested
// subcommand.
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

	"github.com/forria64/plata/internal/config"
	"github.com/forria64/plata/internal/platforms"
	"github.com/forria64/plata/internal/query"
	"github.com/forria64/plata/internal/server"
	"github.com/forria64/plata/internal/store"
	"github.com/forria64/plata/internal/tui"
)

const usageText = "usage: plata [tui|help]\n\n" +
	"  plata       run enabled services from config (MCP stdio and TUI SSH)\n" +
	"  plata tui   run the local terminal browser\n" +
	"  plata help  show this help (-h and --help are aliases)\n"

type usageError struct {
	message string
}

func (e usageError) Error() string {
	return e.message
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		var usageErr usageError
		if errors.As(err, &usageErr) {
			fmt.Fprintf(os.Stderr, "plata: %s\n%s", usageErr.message, usageText)
		} else {
			fmt.Fprintf(os.Stderr, "plata: %v\n", err)
		}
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
			return usageError{message: "tui takes no arguments"}
		}
		return runTUI(logger)
	case "help", "-h", "--help":
		if len(args[1:]) > 0 {
			return usageError{message: "help takes no arguments"}
		}
		_, err := fmt.Fprint(stdout, usageText)
		return err
	default:
		return usageError{message: fmt.Sprintf("unknown command %q", args[0])}
	}
}

type bootstrapped struct {
	paths    config.Paths
	cfg      *config.Config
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
	secrets, err := loadSecretsForConfig(cfg, paths.SecretsPath)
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
		paths: paths, cfg: cfg, shared: shared,
		registry: registry, enabled: enabled,
	}, nil
}

func loadSecretsForConfig(cfg *config.Config, path string) (*config.Secrets, error) {
	if !cfg.H1.Enabled {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return &config.Secrets{}, nil
		} else if err != nil {
			return nil, fmt.Errorf("reading %s: %w", path, err)
		}
	}
	return config.LoadSecrets(path)
}

func (b *bootstrapped) close() {
	_ = b.shared.Close()
}

func newQueryService(boot *bootstrapped) *query.Service {
	return query.NewService(
		boot.registry, boot.enabled,
		query.NewCache(boot.shared, boot.cfg.Cache.TTLHours),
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
			Meta: convertToken(colors.Meta), Warning: convertToken(colors.Warning),
			Error: convertToken(colors.Error),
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
	serverService := newQueryService(boot)
	if mcpEnabled {
		serverInstance := &server.Server{
			Service: serverService,
			Logger:  logger,
		}
		mcpServer := mcp.NewServer(
			&mcp.Implementation{Name: "plata", Version: version}, nil)
		serverInstance.Register(mcpServer)
		foreground = service{name: "mcp", run: func(ctx context.Context) error {
			return mcpServer.Run(ctx, &mcp.StdioTransport{})
		}}
	}
	if sshEnabled {
		sshService, err = newTUISSHService(boot, serverService, logger)
		if err != nil {
			return err
		}
		if mcpEnabled {
			background = append(background, service{name: "tui-ssh", run: sshService.run})
		} else {
			foreground = service{name: "tui-ssh", run: sshService.run}
		}
	}
	runCtx, stop := signal.NotifyContext(
		context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var wait sync.WaitGroup
	var backgroundErr error
	var backgroundErrOnce sync.Once
	for _, lane := range background {
		wait.Go(func() {
			if err := lane.run(runCtx); err != nil {
				backgroundErrOnce.Do(func() {
					backgroundErr = fmt.Errorf("running %s: %w", lane.name, err)
				})
				stop()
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
	if backgroundErr != nil && !errors.Is(backgroundErr, context.Canceled) {
		return backgroundErr
	}
	return nil
}

func runTUI(logger *slog.Logger) error {
	boot, err := bootstrap()
	if err != nil {
		return err
	}
	defer boot.close()

	queryService := newQueryService(boot)
	logger.Info("plata ready", "mode", "tui")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	options := buildTUIOptions(boot.cfg)
	options.Context = ctx
	model := tui.NewModel(queryService, options)
	defer model.Close()
	program := tea.NewProgram(model, tea.WithContext(ctx))
	if _, err := program.Run(); err != nil {
		return fmt.Errorf("running TUI: %w", err)
	}
	return nil
}

// version is the reported server version.
const version = "3.0.0"
