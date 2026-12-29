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

func loadPlatformsCmd(ctx context.Context, svc Service, gen uint64) tea.Cmd {
	return runRead(ctx,
		func(ctx context.Context) (query.PlatformList, error) {
			return svc.Platforms(ctx)
		},
		func(data query.PlatformList, err error) tea.Msg {
			return platformsLoadedMsg{gen: gen, data: data, err: err, at: time.Now()}
		},
	)
}

func loadProgramsCmd(
	ctx context.Context, svc Service, platform string, filters query.ProgramFilters, gen uint64,
) tea.Cmd {
	return runRead(ctx,
		func(ctx context.Context) (query.ProgramList, error) {
			return svc.Programs(ctx, platform, filters)
		},
		func(data query.ProgramList, err error) tea.Msg {
			return programsLoadedMsg{
				platform: platform, gen: gen, data: data, err: err, at: time.Now(),
			}
		},
	)
}

func loadROECmd(
	ctx context.Context, svc Service, platform, handle string, gen uint64,
) tea.Cmd {
	return runRead(ctx,
		func(ctx context.Context) (query.ROEView, error) {
			return svc.ROE(ctx, platform, handle)
		},
		func(data query.ROEView, err error) tea.Msg {
			return roeLoadedMsg{
				platform: platform, handle: handle, gen: gen, data: data,
				err: err, at: time.Now(),
			}
		},
	)
}
