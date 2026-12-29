package store

// sharedSchemaVersion is the current shared database schema version.
const sharedSchemaVersion = 4

// sharedSchemaSQL creates the platforms, program batch, programs, and
// roe_cache tables. Idempotent: applied at every open.
const sharedSchemaSQL = `
CREATE TABLE IF NOT EXISTS schema_version (
	id      INTEGER PRIMARY KEY CHECK (id = 1),
	version INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS platforms (
	name    TEXT PRIMARY KEY,
	enabled INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS program_batches (
	platform   TEXT PRIMARY KEY REFERENCES platforms(name) ON DELETE CASCADE,
	fetched_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS programs (
	platform             TEXT NOT NULL REFERENCES platforms(name) ON DELETE CASCADE,
	handle               TEXT NOT NULL,
	name                 TEXT,
	submission_state     TEXT,
	offers_bounties      INTEGER NOT NULL DEFAULT 0,
	currency             TEXT,
	started_accepting_at TEXT,
	extra_json           TEXT NOT NULL DEFAULT '',
	fetched_at           TEXT NOT NULL,
	PRIMARY KEY (platform, handle)
);
CREATE INDEX IF NOT EXISTS idx_programs_fetched ON programs (platform, fetched_at);

CREATE TABLE IF NOT EXISTS roe_cache (
	platform        TEXT NOT NULL REFERENCES platforms(name) ON DELETE CASCADE,
	handle          TEXT NOT NULL,
	meta_json       TEXT NOT NULL,
	scope_json      TEXT NOT NULL,
	policy_json     TEXT,
	fetched_at      TEXT NOT NULL,
	PRIMARY KEY (platform, handle)
);
`

// ProgramRow is one cached program row. The extra payload stays a JSON
// string: the store imports nothing internal, so the platform-specific
// projection belongs to the caller.
type ProgramRow struct {
	Platform           string
	Handle             string
	Name               *string
	SubmissionState    *string
	OffersBounties     bool
	Currency           *string
	StartedAcceptingAt *string
	ExtraJSON          string
}

// ROERow is one cached Rules of Engagement (ROE) document. The sections stay
// JSON strings for the same boundary reason as ProgramRow.ExtraJSON.
type ROERow struct {
	Platform   string
	Handle     string
	MetaJSON   string
	ScopeJSON  string
	PolicyJSON *string
	FetchedAt  string
}
