// Package query is the shared read model for program data. It owns
// the program and ROE views, the filtering and sorting rules, and the
// read defaults so the MCP tool layer renders one contract.
package query

import "github.com/forria64/plata/internal/config"

// Options carries the configured read limits shared by all presenters.
type Options struct {
	DefaultLimit int
}

// OptionsFromConfig builds read limits from the loaded configuration.
func OptionsFromConfig(cfg *config.Config) Options {
	return Options{DefaultLimit: cfg.List.DefaultLimit}
}

// LimitOrDefault returns limit when positive, otherwise the configured
// default.
func (o Options) LimitOrDefault(limit int) int {
	if limit <= 0 {
		return o.DefaultLimit
	}
	return limit
}
