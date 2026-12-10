package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Phase vocabulary values (mirrored in the schema CHECK constraint).
const (
	PhaseDueDiligence = "due-diligence"
	PhaseRecon        = "recon"
	PhaseCapture      = "capture"
	PhaseTest         = "test"
	PhaseVerification = "verification"
	PhaseSubmission   = "submission"
)

// Scope vocabulary values (mirrored in the schema CHECK constraint).
const (
	ScopeInScope    = "in-scope"
	ScopeOutOfScope = "out-of-scope"
	ScopePassive    = "passive"
)

// ValidPhase reports whether the value is in the phase vocabulary.
// The phase and scope vocabularies are CHECK-enforced in the schema;
// these mirrors let the tool layer refuse bad values before the
// database rejects them.
func ValidPhase(phase string) bool {
	switch phase {
	case PhaseDueDiligence, PhaseRecon, PhaseCapture,
		PhaseTest, PhaseVerification, PhaseSubmission:
		return true
	}
	return false
}

// ValidScope reports whether the value is in the scope vocabulary.
func ValidScope(scope string) bool {
	switch scope {
	case ScopeInScope, ScopeOutOfScope, ScopePassive:
		return true
	}
	return false
}

// LogAppend is one engagement log entry to insert. Refs carries the
// standard's default when the caller omits it; every other field is
// mandatory and validated by the tool layer.
type LogAppend struct {
	Phase    string
	Target   string
	Refs     string
	Action   string
	Observed string
	Scope    string
}

// LogEntry is one stored engagement log entry.
type LogEntry struct {
	ID       int64  `json:"id"`
	TS       string `json:"ts"`
	Phase    string `json:"phase"`
	Target   string `json:"target"`
	Refs     string `json:"refs"`
	Action   string `json:"action"`
	Observed string `json:"observed"`
	Scope    string `json:"scope"`
}

// LogFilter selects a keyset page of entries. OrderRecent walks newest
// first, OrderChronological oldest first; Cursor is the last seen row id
// (0 starts from the end or the beginning respectively). Query is a
// substring filter over target, action, and observed.
type LogFilter struct {
	Phase  string
	Scope  string
	Query  string
	Order  string
	Cursor int64
	Limit  int
}

// Log page orders.
const (
	OrderRecent        = "recent"
	OrderChronological = "chrono"
)

// Append inserts one entry. Refs defaults to "none" when omitted; the
// mutex serializes process-local writers on top of SQLite's
// single-writer discipline. Returns the assigned row id and timestamp.
func (d *LogDB) Append(ctx context.Context, in LogAppend, now time.Time) (int64, string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	refs := in.Refs
	if refs == "" {
		refs = "none"
	}
	ts := now.UTC().Format(time.RFC3339)

	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", fmt.Errorf("append entry: %w", err)
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(ctx,
		`INSERT INTO entries (ts, phase, target, refs, action, observed, scope)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ts, in.Phase, in.Target, refs, in.Action, in.Observed, in.Scope)
	if err != nil {
		return 0, "", fmt.Errorf("append entry: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, "", fmt.Errorf("append entry: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, "", fmt.Errorf("append entry: %w", err)
	}
	return id, ts, nil
}

// List returns one keyset page. hasMore reports whether a further page
// exists past this one; nextCursor carries the last returned row id for
// the follow-up call (0 when the page is the last).
func (d *LogDB) List(ctx context.Context, filter LogFilter) (
	[]LogEntry, int64, bool, error,
) {
	query := `SELECT id, ts, phase, target, refs,
	                 action, observed, scope
	          FROM entries WHERE 1 = 1`
	args := []any{}
	if filter.Phase != "" {
		query += ` AND phase = ?`
		args = append(args, filter.Phase)
	}
	if filter.Scope != "" {
		query += ` AND scope = ?`
		args = append(args, filter.Scope)
	}
	if filter.Query != "" {
		escaped := "%" + escapeLike(filter.Query) + "%"
		query += ` AND (target LIKE ? ESCAPE '\' OR action LIKE ? ESCAPE '\'` +
			` OR observed LIKE ? ESCAPE '\')`
		args = append(args, escaped, escaped, escaped)
	}
	switch filter.Order {
	case OrderChronological:
		if filter.Cursor > 0 {
			query += ` AND id > ?`
			args = append(args, filter.Cursor)
		}
		query += ` ORDER BY id ASC`
	default:
		if filter.Cursor > 0 {
			query += ` AND id < ?`
			args = append(args, filter.Cursor)
		}
		query += ` ORDER BY id DESC`
	}
	query += ` LIMIT ?`
	args = append(args, filter.Limit+1)

	rows, err := d.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, false, fmt.Errorf("list entries: %w", err)
	}
	defer rows.Close()

	entries, err := scanEntries(rows)
	if err != nil {
		return nil, 0, false, err
	}
	hasMore := len(entries) > filter.Limit
	if hasMore {
		entries = entries[:filter.Limit]
	}
	var nextCursor int64
	if hasMore && len(entries) > 0 {
		nextCursor = entries[len(entries)-1].ID
	}
	return entries, nextCursor, hasMore, nil
}

func scanEntries(rows *sql.Rows) ([]LogEntry, error) {
	var out []LogEntry
	for rows.Next() {
		var entry LogEntry
		if err := rows.Scan(&entry.ID, &entry.TS, &entry.Phase,
			&entry.Target, &entry.Refs, &entry.Action,
			&entry.Observed, &entry.Scope); err != nil {
			return nil, fmt.Errorf("scan entry: %w", err)
		}
		out = append(out, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate entries: %w", err)
	}
	return out, nil
}

// escapeLike escapes the SQL LIKE wildcards so a query matches
// literally; callers wrap the result in % pairs.
func escapeLike(query string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(query)
}

// Clear deletes every entry from this program's log, returning the
// number removed. The entries table is dropped and recreated inside
// one transaction, so the autoincrement counter resets with the rows:
// a cleared log's new entries start at id 1 again. SQLite DDL is
// transactional, so a failed clear leaves the old table and counter
// untouched.
func (d *LogDB) Clear(ctx context.Context) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return clearEntries(ctx, d.db)
}

// clearEntries counts and then drops and recreates the entries table
// in one transaction. Both clear paths (an open LogDB and a direct
// file open) route through it so the counter-reset semantics cannot
// drift between them.
func clearEntries(ctx context.Context, db *sql.DB) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("clear entries: %w", err)
	}
	defer tx.Rollback()

	var cleared int64
	if err := tx.QueryRowContext(ctx,
		`SELECT count(*) FROM entries`).Scan(&cleared); err != nil {
		return 0, fmt.Errorf("counting entries: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE entries`); err != nil {
		return 0, fmt.Errorf("dropping entries: %w", err)
	}
	if _, err := tx.ExecContext(ctx, logEntriesSchemaSQL); err != nil {
		return 0, fmt.Errorf("recreating entries: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("clear entries: %w", err)
	}
	return cleared, nil
}

// ClearLog deletes every entry from one program's log database,
// returning the number removed. A program without a log database yet
// clears nothing and succeeds: the file is created only for listed
// programs, and a missing file is the same as an empty log. An unsafe
// handle is a caller bug and fails loudly rather than mangling the
// path.
func (s *Store) ClearLog(ctx context.Context, platform, handle string) (int64, error) {
	if !ValidateHandle(platform) || !ValidateHandle(handle) {
		return 0, fmt.Errorf("unsafe database path component %q / %q", platform, handle)
	}
	path := filepath.Join(s.dataDir, "logs", platform, handle+".db")
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("stating %s: %w", path, err)
	}
	db, err := openMigrated(ctx, path, logSchemaSQL, logSchemaVersion)
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()
	return clearEntries(ctx, db)
}

// ClearPlatformLogs clears every program's log under one platform,
// returning the total entries removed. The walk reads the platform's
// log directory, so a platform with no logs at all clears nothing.
func (s *Store) ClearPlatformLogs(ctx context.Context, platform string) (int64, error) {
	if !ValidateHandle(platform) {
		return 0, fmt.Errorf("unsafe database path component %q", platform)
	}
	dir := filepath.Join(s.dataDir, "logs", platform)
	names, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("listing %s: %w", dir, err)
	}
	var total int64
	for _, name := range names {
		if name.IsDir() || !strings.HasSuffix(name.Name(), ".db") {
			continue
		}
		cleared, err := s.ClearLog(ctx, platform, strings.TrimSuffix(name.Name(), ".db"))
		if err != nil {
			return 0, err
		}
		total += cleared
	}
	return total, nil
}
