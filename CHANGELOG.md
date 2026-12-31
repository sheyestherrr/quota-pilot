# Changelog

## 2.1.3 (2026-12-31)

### Changed

- With `exclusive_accounts`, the next reset of Claude's weekly limits is computed after a reset, because they reset at a fixed time each week. Before, it was unknown until the account's next request, and `reset_first` and `balanced` ranked the account last although its quota could expire first.
- The description of `max_age` states when data becomes stale and how it recovers.

## 2.1.2 (2026-12-31)

### Added

- **New setting `exclusive_accounts` for accounts used only through this CPA.** It is off by default. When on:
  - Idle accounts are not polled, and their quota does not become stale.
  - A window counts as unused one minute after its reset time, without a poll to confirm it.
  - Quota comes from response headers. An account is polled only if it is new, its credential must be verified, or a used window is missing from the headers, and on manual refresh.

### Changed

- `poll_interval` can be up to 24 h and `max_age` up to 168 h. Both were limited to 1 h.

## 2.1.1 (2026-12-24)

### Changed

- Releases no longer include macOS plugins, because GitHub's macOS runners delay every build. [The README](https://github.com/sheyestherrr/quota-pilot/blob/main/README.en.md#macos) explains how to build them on GitHub or on a Mac.

## 2.1.0 (2026-12-23)

### Added

- **The Sessions page shows the ID mapping of each session:** what the client and the upstream see for each ID, which side issued it, where it occurs, which response headers were removed, and which IDs are not mapped. Fields that look like an ID but are unknown to the plugin are marked. The records are kept in memory only.
- The dashboard follows CPAMP's light or dark theme inside its panel, and uses the panel's theme by default elsewhere.

### Changed

- The colors of both themes now match CPAMP. The dark theme is no longer almost black.
- **ID mapping (`id_mapping`) now covers all structured IDs of a Claude conversation,** not only those of tools, messages, and containers:
  - the client's session, parent session, subagent, device, and account IDs in `metadata.user_id` and in the `X-Claude-*-Id` headers, including remote sessions and containers;
  - prompt and client request IDs, and the IDs in Claude Code's billing line;
  - `request_id` in error events, and `previous_message_id` at the top level of a request.
- With `id_mapping` on, response headers that identify the request, organization, workspace, or user profile at the provider are removed.
- Start new conversations after the update if `id_mapping` is on: the upstream sees running ones under a new session ID.

### Fixed

- Text fields in the account details and in dialogs keep the focus while the page refreshes. Before, typing an alias was interrupted every few seconds.

## 2.0.2 (2026-12-23)

### Added

- **The dashboard can remember the management key itself.** When it finds no usable sign-in in the browser, it asks for the key once and saves it there after CPA accepts it. The Settings page can remove it.
- The notice tells why the management page's sign-in cannot be used: signed out, not remembered, connected to another address, or an unknown format.

### Fixed

- The dashboard opens without a key in CPAMP 1.x when "Remember credential" is selected. CPAMP 1.x saves its sign-in in a slightly different format, so the dashboard always asked to sign in to CPA first.
- Settings can still be saved after CPA removes its own endpoints under `/v0/management`, planned for 2027-01-01. The dashboard then uses `/v8/management/config`.

## 2.0.1 (2026-12-23)

### Fixed

- ID mapping (`id_mapping`) now also covers the tool ID in Claude Code's task notifications (`<tool-use-id>` in user and system messages). Before, the upstream saw an ID there that matched no tool call in the conversation.
- Creating the ID mapping key is atomic. Two CPA processes that first used the same state directory at the same moment could read a half-written key and refuse a request.

## 2.0.0 (2026-12-23)

The first release of this fork under its own plugin ID. It can be installed next to `kpatdev-quota-router`; see [the README](https://github.com/sheyestherrr/quota-pilot/blob/main/README.en.md#running-next-to-kpatdev-quota-router).

### Breaking

- **Plugin ID is now `quota-pilot`** (was `kpatdev-quota-router`). This renames the config key, library file, release zip, management and resource paths, and default state directory.
- **Requires CPA v8.1.30 or later.** The plugin now uses plugin ABI v2 and schema 16 and no longer loads in CPA v7 or v8.1.29 and older. Update CPA before the plugin. The 16 MB limit per plugin call is gone.
- **The dashboard no longer has a sign-in page.** It uses the key that CPA's management page saves with "Remember password" on.

### Added

- **Network errors are retried on the same account** before a request moves to another one (`network_retries`, default 2). This needs CPA's `request-retry` to be at least as high.
- The dashboard is available in Simplified Chinese (default) and English. The setting descriptions in CPA are in Chinese, and the main README is in Chinese.
- **ID mapping for Claude conversations** (`id_mapping`, off by default). The client and the upstream see different tool, message, and container IDs with the same prefix and length. The upstream gets its own IDs back in the next turn. No database is needed; the key is `idmap.key` in the state directory.
- `id_mapping_per_account` (default on): each account sees its own IDs for the same conversation.
- The dashboard shows an error while the ID mapping key cannot be used. Claude requests are refused until then.

### Fixed

- Accounts are known within seconds after CPA starts instead of after about 30 s. Until then, a restart showed every account as removed, and a session whose account was briefly unavailable could move to another account for good.

### Security

- Built with Go 1.26.12 and `golang.org/x/net` v0.64.0, which fix GO-2026-6859, GO-2026-7049, GO-2026-7051, and GO-2026-7052.

### Tests

- The host smoke test checks ID mapping across turns, streaming, and a CPA restart.
- `make native-test` loads the library through the SDK's ABI v2 client (`tests/native`, Go) instead of Python `ctypes`.
- CI also runs on `dev`, checks the dashboard's accessibility, reports known vulnerabilities in Go dependencies, and checks versions and links before building a release. A release no longer waits for macOS runners that GitHub cannot provide.

## 1.1.1 (2026-12-16)

### Fixed

- A response header that still describes an ended window no longer undoes a reset the post-reset poll already confirmed. Claude can send the old five-hour reset time for a few seconds after the reset. The account was then skipped as `five_hour_reset_passed` until the next regular poll, and new sessions went to other accounts.

- Codex 429 responses still honor `Retry-After` when their only quota headers describe a window that has already ended.

### Tests

- The host smoke test can select a supported Codex model on newer CLIProxyAPI releases. The default remains `gpt-5.5`.

## 1.1.0 (2026-10-20)

### Added

- Claude's Fable weekly limit is read from the usage `limits[]` list and the `7d_oi` headers, so Fable requests avoid accounts that have used it up.
- Regular polls align to the clock. Extra polls run 30 s before and after each known reset.
- A scheduled poll is skipped when response headers updated the account within `passive_skip` (default 1 m), until the last poll is older than `passive_skip_max` (default 30 m).
- Polls use the account `proxy_url`, then environment proxies, then direct. A malformed proxy fails the poll instead of connecting directly.
- A CPA cooldown that outlasts fresh, available quota is flagged on the dashboard and in skip reasons. It is never cleared automatically.
- A Codex window of unfamiliar length is skipped instead of failing the poll.
- New settings `passive_skip` (default `1m`) and `passive_skip_max` (default `30m`).

### Fixed

- **Claude quota polls failed on every account** once the usage response gained `seven_day_breakdown`, which was parsed as a model window (`invalid_model_window`). Claude accounts then went stale and could not take sessions. Only `seven_day_*` objects that report utilization are now treated as windows.
- Claude polls send a Claude Code `User-Agent`.
- The account table shows a failing poll (`Poll failing: <code>`) even after an earlier successful poll.

### Changed

- Polls run on clock boundaries instead of every `poll_interval` with jitter, and a provider `Retry-After` longer than 30 minutes is honoured in full.
- Quota polls now honour proxy environment variables (`HTTPS_PROXY` and so on); they were ignored before.

## 1.0.0 (2026-10-13)

A rewrite of the original quota-reset-router 0.2.1 scheduler into a session-aware, quota-aware scheduler with a dashboard. Existing configuration keeps working after the [plugin ID migration](README.en.md#migrating-from-quota-reset-router).

### Breaking

- **Plugin ID is now `kpatdev-quota-router`** (was `quota-reset-router`). This renames the config key, library file, release zip, management and resource paths, and default state directory. It avoids colliding with upstream in the CPA plugin store.
- **Built against the CPA v8.0.27 SDK.** ABI 1 and schema 6 are unchanged, and the same library loads in CPA v7.3.15.
- **New sessions skip nearly empty accounts** while another is ready (`new_session_min_remaining`, default 5 %). Set it to `0` for the original behaviour.

### Added

- **Session affinity.**
  - Sessions are identified from Claude Code, Codex CLI, and generic session headers, using CPA's own precedence. A test checks parity with CPA's extractor.
  - The session ID is hashed with the client's key scope, so clients never share a session.
  - A session stays on its account while that account is usable.
  - Subagents inherit their parent session's account.
  - Bindings expire after `affinity_ttl` and are capped at `affinity_max_sessions` with LRU eviction.
  - Binding scope is per model or per provider.
- **Failure handling from usage records.**
  - 401/403: account marked auth-failed until fresh evidence.
  - 429: window exhausted when the provider headers say so, otherwise a rate-limit cooldown.
  - 5xx and timeouts: circuit breaker (3 within 5 min; 1 min doubling to 10 min).
  - 404 on a model: model-scoped block for 10 minutes. (400 is not classified, because it usually means a malformed client request.)
  - Temporary failures fail over for one request and keep the binding. Lasting failures rebind, per `rebind_policy` (`conservative`, `eager`, `never`).
- **Policies:** `quota_pressure` (remaining ÷ hours to reset), `balanced` (five-hour soft limit), and `manual_priority` (`account_priority`, then a base policy), alongside the original `reset_first`.
- **Quota model.**
  - Five-hour, weekly, monthly, and per-model weekly windows, with explicit states (`ready`, `exhausted`, `reset_pending`, `stale`, `unknown`).
  - Passive updates from rate-limit headers on normal traffic (`passive_quota`).
  - A poll shortly after each reset, per-account backoff, and rate-limited manual refresh.
  - A passed reset time is never treated as a reset until fresh data confirms it.
- **Persistence:** bindings, account health, and quota cache survive restarts, plugin reloads, and Docker container recreation. Atomic JSON writes, corruption quarantine, and an advisory lock against two instances sharing a directory.
- **Dashboard** at `/v0/resource/plugins/kpatdev-quota-router/index.html`, embedded in the library.
  - Overview with the next account for new sessions.
  - Accounts & Quotas with burn-rate estimates.
  - Sessions with subagent lineage.
  - Activity with a decision explorer.
  - Usage charts (requests, tokens, cache, affinity, switches).
  - Settings with validation, a policy simulator, and redacted export.
  - Dark and light themes, desktop and mobile.
- **Management API:** `overview`, `accounts`, `sessions`, `activity`, `decision`, `usage`, `settings`, `settings/validate`, `refresh`, `simulate`, `sessions/clear`, `export`.
- **Configuration keys:** `strategy`, `manual_priority_base`, `account_priority`, `account_alias`, `new_session_min_remaining`, `pressure_min_hours`, `balanced_five_hour_soft_limit`, `schedule_across_priorities`, `affinity_*`, `rebind_policy`, `passive_quota`, `state_dir`, `activity_retention`, `history_retention`.
- **Capabilities** `usage_plugin` and `scheduler_across_priorities`.
- **Docker:** `deploy/docker-compose.yml` and `deploy/config.example.yaml` for the official CPA image, and a persistence test against it.
- **Tests:**
  - Router and plugin acceptance tests for both providers.
  - The CPA host scenario on v8.0.27 (Claude and Codex) and v7.3.15 (Claude).
  - The Docker persistence test.
  - Dashboard unit tests.
  - CI checks that the committed dashboard bundle matches its sources.
- Documentation: spec, architecture, ADRs, glossary, [compatibility matrix](docs/compatibility.md), [limitations](docs/limitations.md).

### Changed

- **Ranking:** CPA priority, then plugin priority (`manual_priority` only), then the policy score, then remaining quota, then ID. The original ranked by weekly reset, then ID.
- **Settings reload keeps state.** The original rebuilt its engine on every reconfigure, discarding cached quota; bindings, quota, and history now persist across reloads.
- **The status route** keeps every original field and value (`selection_policy` is still `weekly_reset_first` under the default policy). It adds `strategy`, `sessions`, and `counters`.

### Security

- No OAuth tokens, refresh tokens, authorization headers, API keys, request bodies, or prompt text are stored, logged, exported, or returned. Every management route and the state file are checked for this in tests.
- Session IDs are persisted only as truncated SHA-256 hashes.
- The dashboard holds the management key in memory only and serves static assets under a strict CSP with no third-party origins.

## 0.2.1 and earlier

See the [upstream repository](https://github.com/WebDevCaptain/quota-reset-router) history: a weekly-reset-first scheduler for Claude and Codex with background quota polling, shadow and active modes, and a status route.
