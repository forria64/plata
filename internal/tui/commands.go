package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/forria/plata/internal/query"
)

const readTimeout = 30 * time.Second

func runRead[T any](
	ctx context.Context,
	read func(context.Context) (T, error),
	wrap func(T, error) tea.Msg,
) tea.Cmd {
	return func() tea.Msg {
		readCtx, cancel := context.WithTimeout(ctx, readTimeout)
		defer cancel()
		value, err := read(readCtx)
		return wrap(value, err)
	}
}

func loadPlatformsCmd(ctx context.Context, service Service, generation uint64) tea.Cmd {
	return runRead(ctx,
		func(ctx context.Context) (query.PlatformList, error) {
			return service.Platforms(ctx)
		},
		func(data query.PlatformList, err error) tea.Msg {
			return platformsLoadedMsg{
				generation: generation, data: data, err: err, updatedAt: time.Now(),
			}
		},
	)
}

func loadProgramsCmd(
	ctx context.Context,
	service Service,
	platform string,
	filters query.ProgramFilters,
	generation uint64,
) tea.Cmd {
	return runRead(ctx,
		func(ctx context.Context) (query.ProgramList, error) {
			return service.Programs(ctx, platform, filters)
		},
		func(data query.ProgramList, err error) tea.Msg {
			return programsLoadedMsg{
				platform: platform, generation: generation, data: data,
				err: err, updatedAt: time.Now(),
			}
		},
	)
}

func loadROECmd(
	ctx context.Context, service Service, platform, handle string, generation uint64,
) tea.Cmd {
	return runRead(ctx,
		func(ctx context.Context) (query.ROEView, error) {
			return service.ROE(ctx, platform, handle)
		},
		func(data query.ROEView, err error) tea.Msg {
			return roeLoadedMsg{
				platform: platform, handle: handle, generation: generation,
				data: data, err: err, updatedAt: time.Now(),
			}
		},
	)
}
