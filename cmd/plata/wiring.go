package main

import (
	"fmt"

	"github.com/forria/plata/internal/config"
	"github.com/forria/plata/internal/platforms"
)

// wirePlatforms constructs the concrete platform set and the enabled
// map. This is the only file that names concrete platforms. A platform
// enabled in config without complete credentials fails startup loudly;
// a disabled platform still registers (it stays visible to
// list_platforms, unprobed) but contributes no tools.
func wirePlatforms(
	cfg *config.Config, secrets *config.Secrets,
) (*platforms.Registry, map[string]bool, error) {
	if cfg.H1.Enabled && !secrets.Complete(secrets.H1) {
		return nil, nil, fmt.Errorf(
			"platform h1 is enabled in config but the secrets file carries " +
				"no complete [h1] identifier/token pair")
	}

	enabled := map[string]bool{
		"h1": cfg.H1.Enabled,
	}
	registry, err := platforms.NewRegistry([]platforms.Platform{
		platforms.NewH1(cfg.H1, secrets.H1),
	})
	if err != nil {
		return nil, nil, err
	}
	return registry, enabled, nil
}

// registryNames lists the registry's platform names for the startup
// upsert.
func registryNames(registry *platforms.Registry) []string {
	names := make([]string, 0, len(registry.Platforms()))
	for _, platform := range registry.Platforms() {
		names = append(names, platform.Name())
	}
	return names
}
