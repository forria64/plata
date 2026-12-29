# plata usage doctrine

BUG BOUNTY PROGRAM DATA ONLY: read-only bug bounty program data; never
for website or domain recon (use the recon server). The server fetches
public program data from bug bounty platform APIs. It cannot submit
reports, comment, or touch targets.

## The three tools

Every tool that names a platform or program takes `platform` as a
parameter; unknown names refuse with `unknown_platform`.

- `list_platforms` - check every configured platform live: credentials
  verified, reachability probed. Disabled platforms are listed
  unprobed. First call of any session.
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

## The cache model

Program lists and ROE documents fetch lazily: a call serves the cached
copy when it is younger than 24 hours, otherwise it refetches from the
platform API and stores. `cached` and `fetched_at` ride on every
response, so freshness judgment needs no extra call. There is no sync
tool and no force flag; a document older than a day is refreshed by the
next call. A failed refresh surfaces the error and leaves the cached
data untouched.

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
`unknown_program`, `invalid_vocabulary`, `auth_failed`, `transport`,
`storage`), and a human-readable `message`. Branch on the fields;
never parse the message. `auth_failed` means the platform rejected the
credentials: the secrets file needs attention, and no cache data was
harmed.

## Boundaries

- The server is read-only toward platforms: no report submission, no
  comments, no program mutations.
- Credentials live in the secrets file alone; they never appear in
  tool outputs or errors.
- Config and secrets edits require a server restart.
