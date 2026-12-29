package tui

import (
	"time"

	"github.com/forria/plata/internal/query"
)

type platformsLoadedMsg struct {
	gen  uint64
	data query.PlatformList
	err  error
	at   time.Time
}

type programsLoadedMsg struct {
	platform string
	gen      uint64
	data     query.ProgramList
	err      error
	at       time.Time
}

type roeLoadedMsg struct {
	platform string
	handle   string
	gen      uint64
	data     query.ROEView
	err      error
	at       time.Time
}

type loadStatus int

const (
	loadIdle loadStatus = iota + 1
	loadLoading
	loadLoaded
	loadError
)

type loadState[T any] struct {
	status  loadStatus
	data    T
	err     error
	at      time.Time
	stale   bool
	hasData bool
	gen     uint64
}
