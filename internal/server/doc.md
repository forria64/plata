# plata usage doctrine

BUG BOUNTY LOGGING ONLY: read-only bug bounty program data; never for
website or domain recon (use the recon server). The server fetches
public program data from bug bounty platform APIs and keeps local
engagement logs. It cannot submit reports, comment, or touch targets.

## The six tools

Every tool that names a platform or program takes `platform` as a
parameter; unknown names refuse with `unknown_platform`.

- `list_platforms` - check every configured platform live: credentials
  verified, reachability probed. Disabled platforms are listed
  unprobed. First call of any logging session.
- `list_programs` - one platform's public programs from the 24h cache;
  stale caches refetch on the call. Filters are platform-agnostic:
  `platform`, `query` (substring on handle/name), `submission_state`
  (exact), `offers_bounties` (bool), `started_after`/`started_before`
  (ISO bounds; undated programs excluded when set), `sort` (`age`,
  `handle`, `name`), `limit`. The JSON `count` is the untruncated
  match total; `cached` and `fetched_at` report cache provenance.
- `fetch_roe` - one program's Rules of Engagement (ROE) from one
  platform: program meta, the structured scope table, the
  disclosed-report digest, and the policy text where the platform
  exposes one. Cached as one document for 24h. A handle the platform
  does not know refuses with `unknown_program`.
- `append_log` - append one structured engagement log entry for one
  program. `phase` (due-diligence, recon, capture, test,
  verification, submission) and `scope` (in-scope, out-of-scope,
  passive) are checked vocabularies. `target`, `action`, and
  `observed` are required; `refs` defaults to `none`. The server
  assigns the UTC timestamp and the entry id. A handle the platform
  does not list refuses with `unknown_program`; a log database is
  never created for an unlisted program.
- `read_logs` - one keyset page of a program's log. `order` recent
  (default, newest first) or chrono (oldest first); `cursor` is the
  last seen entry id; `next_cursor` is null on the last page. `phase`
  and `scope` filter exactly, `query` filters by substring over target,
  action, and observed. A handle the platform does not list refuses
  with `unknown_program`.
- `clear_logs` - delete one program's engagement log entries, or
  every program's log on one platform (omit `program`). A
  platform-wide clear reports 0 when no log files exist. Destructive
  and local-only: it touches nothing but the local log entries, never
  the platform cache. It refuses with `confirm_required` unless
  `confirm` is true. After a clear, a cleared log's entries start at
  1 again.

## The cache model

Program lists and ROE documents fetch lazily: a call serves the cached
copy when it is younger than 24 hours, otherwise it refetches from the
platform API and stores. `cached` and `fetched_at` ride on every
response, so freshness judgment needs no extra call. There is no sync
tool and no force flag; a document older than a day is refreshed by the
next call. A failed refresh surfaces the error and leaves the cached
data untouched. The log tools run the same lazy fetch for their
existence check: logging to a cold cache pays one platform fetch
first, and a failed fetch fails the call with `transport` rather than
logging to an unverified handle.

## Judging a program

`fetch_roe` is the whole verdict input: bounty-eligible and
submission-eligible scope assets, max severity per asset, the
disclosed-report digest (title, severity, awarded, disclosed date),
and the policy text. Judge programs on bounty-eligible assets and
recent disclosed activity; a stale digest is 24h old at most.

## Refusals and failures

A refused or failed call returns one shape: `status` (`refused` when
the server understood the call and declined it, `failed` when it tried
and something broke), `reason` (`invalid_input`, `unknown_platform`,
`unknown_program`, `invalid_vocabulary`, `confirm_required`,
`auth_failed`, `transport`, `storage`), and a human-readable
`message`. Branch on the fields; never parse the message.
`auth_failed` means the platform rejected the credentials: the secrets
file needs attention, and no cache data was harmed.

## Boundaries

- The server is read-only toward platforms: no report submission, no
  comments, no program mutations.
- The engagement log is the only write surface, and it writes only to
  your own disk.
- Credentials live in the secrets file alone; they never appear in
  tool outputs or errors.
- Config and secrets edits require a server restart.
