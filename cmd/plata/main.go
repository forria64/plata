// Package main runs the plata logging MCP server over stdio.
//
// Startup: resolve paths, seed the config tree, load the config and the
// secrets file, open the shared database, upsert the platform rows,
// build the platform registry, register the tools, then serve until the
// client disconnects.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/forria/plata/internal/config"
	"github.com/forria/plata/internal/server"
	"github.com/forria/plata/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "plata: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	// Operational logs go to stderr: stdout belongs to the MCP
	// JSON-RPC stream once serving starts.
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))

	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	if err := config.Seed(paths); err != nil {
		return err
	}
	cfg, err := config.Load(paths.ConfigDir)
	if err != nil {
		return err
	}
	secrets, err := config.LoadSecrets(paths.SecretsPath)
	if err != nil {
		return err
	}

	ctx := context.Background()
	st, err := store.New(paths.DataDir)
	if err != nil {
		return err
	}
	shared, err := st.OpenShared(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = shared.Close() }()

	registry, enabled, err := wirePlatforms(cfg, secrets)
	if err != nil {
		return err
	}
	for _, name := range registryNames(registry) {
		if err := shared.UpsertPlatform(ctx, name, enabled[name]); err != nil {
			return fmt.Errorf("registering platform %s: %w", name, err)
		}
	}

	serverInstance := &server.Server{
		Registry: registry,
		Enabled:  enabled,
		Store:    st,
		Cache:    server.NewCache(st, cfg.Cache.TTLHours),
		Config:   cfg,
		Logger:   logger,
	}
	mcpServer := mcp.NewServer(
		&mcp.Implementation{Name: "plata", Version: version}, nil)
	serverInstance.Register(mcpServer)

	logger.Info("plata ready", "data_dir", paths.DataDir)
	return mcpServer.Run(ctx, &mcp.StdioTransport{})
}

// version is the reported server version.
const version = "1.0.0"
