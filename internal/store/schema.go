package store

// sharedSchemaVersion is the current shared database schema version.
const sharedSchemaVersion = 1

// logSchemaVersion is the current log database schema version.
const logSchemaVersion = 1

// sharedSchemaSQL creates the platforms, programs, and roe_cache tables.
// Idempotent: applied at every open.
const sharedSchemaSQL = `
CREATE TABLE IF NOT EXISTS schema_version (
	version INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS platforms (
	name    TEXT PRIMARY KEY,
	enabled INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS programs (
	platform             TEXT NOT NULL REFERENCES platforms(name),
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
	platform        TEXT NOT NULL,
	handle          TEXT NOT NULL,
	meta_json       TEXT NOT NULL,
	scope_json      TEXT NOT NULL,
	hacktivity_json TEXT NOT NULL,
	policy_json     TEXT,
	fetched_at      TEXT NOT NULL,
	PRIMARY KEY (platform, handle)
);
`

// logSchemaSQL creates the schema_version table and the entries table
// (via logEntriesSchemaSQL). Idempotent: applied at every open.
const logSchemaSQL = `
CREATE TABLE IF NOT EXISTS schema_version (
	version INTEGER NOT NULL
);
` + logEntriesSchemaSQL

// logEntriesSchemaSQL creates the engagement log entries table and its
// index on its own, so the clear path can drop and recreate the table
// without touching schema_version. The phase and scope vocabularies
// are schema-enforced: a bad value cannot enter the log through any
// code path.
const logEntriesSchemaSQL = `
CREATE TABLE IF NOT EXISTS entries (
	id     INTEGER PRIMARY KEY AUTOINCREMENT,
	ts     TEXT NOT NULL,
	phase  TEXT NOT NULL CHECK (phase IN
		('due-diligence','recon','capture','test','verification','submission')),
	target     TEXT NOT NULL,
	refs       TEXT NOT NULL DEFAULT 'none',
	action     TEXT NOT NULL,
	observed   TEXT NOT NULL,
	scope      TEXT NOT NULL CHECK (scope IN
		('in-scope','out-of-scope','passive'))
);
CREATE INDEX IF NOT EXISTS idx_entries_ts ON entries (ts);
`

// PlatformRow is one row of platforms.
type PlatformRow struct {
	Name    string
	Enabled bool
}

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
	FetchedAt          string
}

// ROERow is one cached Rules of Engagement (ROE) document. The sections stay
// JSON strings for the same boundary reason as ProgramRow.ExtraJSON.
type ROERow struct {
	Platform       string
	Handle         string
	MetaJSON       string
	ScopeJSON      string
	HacktivityJSON string
	PolicyJSON     *string
	FetchedAt      string
}
