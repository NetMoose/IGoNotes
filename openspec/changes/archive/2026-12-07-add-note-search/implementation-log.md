# Implementation ledger — add-note-search

Plan: `openspec/changes/add-note-search/tasks.md`; contract: `specs/note-search/spec.md`.
Branch: `codex/add-note-search`, base `dd07169`.

## Pre-flight

- Working in the existing checkout on a feature branch; no new worktree requested.
- OpenSpec checkboxes are the authoritative task ledger; this file records interface rulings and evidence across context compactions.
- Shared interfaces: query/matcher -> repository candidate filtering -> active service -> HTTP DTO -> frontend. Agreed DTOs use UTF-16 `{from,to}` ranges, `scope`, `index_revision`, bounded `items`, `next_cursor`, `has_more`.
- Spec wins over implementation shortcuts: two indices, literal exactness, short-query fallback, one content copy, background bulk state, no stale publication or corpus-in-memory cache.
- Baseline `go test ./... -count=1`: PASS (full log `/tmp/igonotes-search-baseline.log`).
- Repository RED: `go test ./internal/repository -run '^TestSearchRepository' -count=1` failed because `NewSearchRepository` was absent.
- Parallel ownership: query agent only `internal/search`; frontend agent only `web/src`; root backend repository/service/hooks/docs. Agents do not commit or update task state.

## Delivered

- Query parser/matcher, Unicode-aware conservative FTS candidates, bounded UTF-16 snippets; SQLite schema v6 with shared content, word/trigram FTS, root/pass revisions and pruning.
- One cancellable active-base worker with pinned roots and per-document publication; startup/switch/manual hash reconciliation, targeted file operations, Clipper receipts/recovery, local Git publication before push.
- Local guarded search/status/locate API, bounded revision cursors, request deadlines and admission; client cancellation during pool wait does not invalidate a healthy index.
- Fullscreen Svelte search with bounded pages, polling/debounce/abort, safe editor flush and first-match navigation. Real-browser testing exposed hidden-editor scroll reset and focus attempted while inert; fixed with a same-document scroll snapshot and ending transition before focus.
- Private SQLite and existing sidecars protected with Unix mode 0600 before SQLite opens. Existing base-directory permissions are preserved.
- No new library dependency or service. No changes to go.mod/package lockfiles.

## Review and regressions

Independent review found four defects; all reproduced before fixes and re-reviewed without P1/P2 findings:
1. A superseded running partial job lost paths: replacement coalesces pending and running paths within the same activation.
2. Locate could expose unfinished Clipper material: it checks the journal under the base read lock before reading or indexing.
3. Prefix deletion could remove a newer saved document: it re-reads through the mutation-checked publication path instead of deleting a stale row snapshot.
4. Moving the same physical base retained the old canonical key: path changes reactivate search before old-root pruning.

Persistent tests include controlled save/read/delete/switch interleavings, overlapping directory renames, moved/replaced roots, aliases/forget, canceled restart, unreadable retry, Clipper recovery/replay/inactive/faults, SQLite pool cancellation and native local Git conflict/failed-push flows. A separate deadline regression reproduced blocked requests before snapshot reads were changed to the request context.

## Verification

2026-12-05, Node 24.20.0 / Go 1.26.0. All exit codes below are 0:

- `npm --prefix web ci`; `npm --prefix web run verify` (603 tests / 37 files; Vite build).
- `make test test-git test-race vet verify` (all requested make targets, including real local Git integration and full race suite). Full log during execution: `/tmp/igonotes-search-ci-full.log`.
- Final focused search/service/HTTP/repository tests with `-race`; docs mirror tests; Unix metadata/WAL/SHM permission regression.
- Windows/amd64 and macOS/arm64 service test binary cross-compilation; native execution is not claimed.
- Real Chromium/Chrome browser scenarios, including source UTF-16/CRLF, focus/scroll return, same-note locate, save-to-search and safe snippets. Vivaldi NOT VERIFIED due automation stall, not silently counted as PASS.
- `git diff --check`; `openspec validate add-note-search --strict`.

The 1k/5k and separate 10MiB-document fixture profiles were generated and measured in separate processes with seed 42. Every query passed the independent full-pagination/source-range oracle. Main 5k warm ordinary-query p95 <=22.29ms and sampled RSS delta 26.52MiB; the extra 10MiB profile reached 136.54MiB, explicitly recorded as a limitation. Measurements include concurrent host tests and warmed source pages, not controlled disk-cold or browser RSS.

Stable evidence:
- `docs/superpowers/reports/2026-12-05-note-search-performance.md` + compact JSON profiles.
- `docs/superpowers/reports/2026-12-05-note-search-acceptance.md` + browser JSON and full requirement/scenario mapping.

## Still pending

User-observed focus/selection/scroll acceptance, Vivaldi search acceptance, and native Windows/macOS execution. Tasks 7.6 and 9.2 remain open for these specific reasons. No release, merge, archive, commit or push was performed as part of this implementation.

## Final focused follow-up

After the full make checks, review also reproduced client cancellation during Locate's final Put/missing-file Delete; these paths now preserve healthy readiness on a canceled transaction. Both permanent pool-wait regressions pass with `-race`, and the entire `^TestSearch` service/HTTP subset was repeated successfully. A same-base search/settings/reopen regression initially failed, then passed after SearchWorkspace lifetime was tied to the selected base rather than the editor screen. Frontend verify now passes 603 tests / 37 files. Real Chromium/Chrome rechecked query AND nonzero list scroll retention through both editor and settings, save-to-search and same-note first match with no page errors. `make all` builds `builds/igonotes`; no real user profile was launched.

## User feedback — 2026-12-07

The open note is now identified independently of the tree's file-action selection. Opening a search result reveals and scrolls to the nested tree row without moving keyboard focus away from the editor; same-note reopen works even after manually collapsing its parent. A stale sidebar snapshot is refreshed on demand. The editor header displays the relative note path with a full tooltip. Regression tests first reproduced missing nested reveal/path, then passed. Full frontend verify: 606 tests / 37 files PASS; docs test and production build PASS; real installed Chromium/Chrome verified nested reveal, visible row, same-note reopen and CodeMirror first-match selection with no page errors. See the acceptance report's 2026-12-07 section. Prior pending manual/native acceptance remains pending; no commit/archive/release performed.

## User acceptance and commit request — 2026-12-07

The user checked the navigation improvements, confirmed that they work correctly, and explicitly requested committing the search changes. Acceptance is recorded in the report without inventing browser/platform or viewport coverage. This commit includes the complete search implementation, UI navigation refinement, tests, documentation and evidence; archive and native CI/publication are separate actions.

## Archive requested — 2026-12-07

The user merged PR #13 and selected develop, then explicitly requested archiving add-note-search. Verified local merge 9bbe161 and GitHub MERGED state; head bb11d69 has 14/14 SUCCESS checks, including native backend jobs on Ubuntu, macOS and Windows. This closes the earlier lack of native backend CI evidence, while Vivaldi/Windows-macOS GUI and detailed manual viewport observations remain unverified. Tasks 7.6 and 9.2 retain unchecked markers (42/44 complete).

The new main note-search specification receives all 18 ADDED requirements / 44 scenarios with Purpose verbatim and no delta headers. Archive destination: openspec/changes/archive/2026-12-07-add-note-search/. The explicit archive request is carried out with the previously disclosed acceptance limitations preserved; no runtime source changes, release or remote publication are part of this archive operation.
