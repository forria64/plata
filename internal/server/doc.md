# plata usage doctrine

The server fetches read-only public program data from bug bounty
platform APIs. It cannot submit reports, comment, or touch targets.

## The three tools

Every tool that names a platform or program takes `platform` as a
parameter; unknown names refuse with `unknown_platform`.

- `list_platforms` - check every configured platform live: credentials
  verified, reachability probed. Disabled platforms are listed
  unprobed. First call of any session.
- `list_programs` - one platform's public programs from the
  configured cache (default 24h); stale caches refetch on the call.
  Filters are platform-agnostic:
  `platform`, `query` (substring on handle/name), `submission_state`
  (exact case-insensitive), `offers_bounties` (bool), `started_after`/`started_before`
  (ISO bounds; undated programs excluded when set, date-only upper bound includes the day), `sort` (`age`,
  `handle`, `name`), `limit`. The JSON `count` is the untruncated
  match total; `cached` and `fetched_at` report cache provenance.
- `fetch_roe` - one program's Rules of Engagement (ROE) from one
  platform: program meta, the structured scope table, and the policy
  text where the platform exposes one. Cached as one document under
  `cache.ttl_hours` (default 24h).
  A handle the platform does not know refuses with `unknown_program`.

## The cache model

Program lists and ROE documents fetch lazily: a call serves the cached
copy while it is younger than `cache.ttl_hours` (default 24 hours),
otherwise it refetches from the platform API and stores. `cached` and
`fetched_at` ride on every response, so freshness judgment needs no
extra call. There is no sync tool and no force flag; a document older
than the configured TTL is refreshed by the next call. A failed
refresh surfaces the error and leaves the cached data untouched.

## Judging a program

`fetch_roe` is the whole verdict input: bounty-eligible and
submission-eligible scope assets, max severity per asset, and the
policy text. Judge programs on bounty-eligible assets and scope
instructions; a stale document is at most the configured TTL old.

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
