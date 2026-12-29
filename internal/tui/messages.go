package tui

import (
	"time"

	"github.com/forria/plata/internal/query"
)

type platformsLoadedMsg struct {
	generation uint64
	data       query.PlatformList
	err        error
	updatedAt  time.Time
}

type programsLoadedMsg struct {
	platform   string
	generation uint64
	data       query.ProgramList
	err        error
	updatedAt  time.Time
}

type roeLoadedMsg struct {
	platform   string
	handle     string
	generation uint64
	data       query.ROEView
	err        error
	updatedAt  time.Time
}

type loadStatus int

const (
	loadLoading loadStatus = iota + 1
	loadLoaded
	loadError
)

type loadState[T any] struct {
	status     loadStatus
	data       T
	err        error
	updatedAt  time.Time
	isStale    bool
	hasData    bool
	generation uint64
}
