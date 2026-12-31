# Architecture

quota-pilot is a native CLIProxyAPI (CPA) plugin. It schedules Claude and Codex
subscription accounts by quota, keeps agent threads on one upstream account, and
serves an operator dashboard. It runs entirely through the public plugin SDK; CPA
core is not modified.

Facts below were verified against CPA v8.0.27 (2026-10-12) source; the host contract
against v8.1.36 (2026-12-23).
File references are to the CPA repository.

## Host contract

| Item | Value | Consequence |
|---|---|---|
| Native ABI | v2 (`cliproxy_plugin_init_v2`) | Requires CPA v8.1.30. ABI 1 is not exported (ADR 0007). |
| RPC schema (`pluginabi.SchemaVersion`) | 16 | CPA rejects plugins whose schema is newer than its own. |
| Encoding | protobuf fields plus separate byte segments | Bodies are not copied into JSON or base64. Borrowed segments are valid only until the call returns. |

`abi.go` is the whole boundary: the SDK's `native` package owns the C side, and
`plugin.Runtime.Handle` answers each method with a typed value. CPA hands out a host
client with every call; the plugin keeps the one from registration for its background
work.

Capabilities used (declared in `plugin.register`):

- `scheduler` + `scheduler_across_priorities` — `scheduler.pick`.
- `usage_plugin` — `usage.handle`, one record per upstream attempt.
- `management_api` — authenticated JSON routes plus unauthenticated static resources.
- Only while `id_mapping` is on: `request_interceptor`, `response_interceptor`,
  `response_stream_interceptor`, and `request_lifecycle_plugin`, with the options that
  leave out request bodies the plugin does not need. CPA registers a plugin again after
  each settings change, so the switch takes effect without a restart, and the plugin
  costs nothing per request while it is off.

Host callbacks used: `host.auth.list`, `host.auth.get`.

Not used: `quota.*` provider (management-only display), `host.affinity.lookup`
(returns `unsupported` whenever any plugin scheduler is active —
`sdk/cliproxy/auth/conductor_selection.go` `LookupSessionAffinity`).

## What the scheduler actually receives

`scheduler.pick` is called from `pickViaPluginScheduler`
(`sdk/cliproxy/auth/conductor_selection.go`). The request carries:

- `Provider`/`Providers`, `Model` (route model, thinking suffix stripped for matching), `Stream`.
- `Candidates`: ID, provider, host priority, status, and **safe** attributes
  (keys containing token/secret/cookie/credential/... are stripped). Candidate
  `Metadata` is **not** sent. Candidates are already filtered by the host for
  provider, model support, disabled state, cooldown/availability, credential
  policy, pinned auth, and auths already tried in this request.
- `Options.Headers`: the full inbound client headers, **including the client's
  proxy API key** (`Authorization`). The plugin reads session headers only and
  never stores, logs, or echoes headers.
- `Options.Metadata`: `requested_model`, `request_path`, `idempotency_key`,
  `pinned_auth_id`, `execution_session_id` (WebSocket), `caller_scope`,
  `session_affinity_provider`/`_model`, and others.

`canonical_session_id` and `parent_session_id` are **not** reliably present at
pick time: the host writes them later (after selection, in
`ensureCanonicalSessionMetadata`) or only inside its own
`SessionAffinitySelector`, which a plugin scheduler bypasses. The request body
is not sent to schedulers.

Therefore session identity at pick time comes from **headers**, using the same
precedence as CPA's `session.ExtractSessionInfo(headers, nil, metadata)`
(`sdk/cliproxy/session/info.go`):

| Client | Session | Parent / subagent |
|---|---|---|
| Claude Code | `X-Claude-Code-Session-Id` | `X-Claude-Code-Agent-Id`, `X-Claude-Code-Parent-Agent-Id` → `claude:<sid>:agent:<id>` with parent `claude:<sid>` |
| Codex CLI | `Session-Id`/`Session_id`, `Thread-Id`, `X-Codex-Turn-Metadata` (`session_id`, `thread_id`) | `X-Codex-Parent-Thread-Id`, turn-metadata `parent_thread_id`, `forked_from_thread_id`, `subagent_kind`, `X-Openai-Subagent` |
| Generic | `X-Session-ID`, `X-Session-Affinity`, `X-Slot-Session-Id`, `X-Task-ID`, `X-Conversation-Id`, `X-Thread-Id` | `X-Parent-*` variants |
| WebSocket | `execution_session_id` metadata | — |

`X-Client-Request-Id` is deliberately excluded: it is a per-request ID for
several clients. Request IDs are never treated as conversation IDs. Session IDs
derived only from the request body (Claude `metadata.user_id`, Codex
`prompt_cache_key`) cannot be used at pick time; those requests get quota-aware
selection without persistent affinity.

A unit test compares the plugin's extractor against CPA's own
`ExtractSessionInfo` on a fixture corpus so drift is caught on SDK upgrades.

## Feedback

`usage.handle` delivers a `UsageRecord` for every upstream attempt, successful
or failed (`internal/runtime/executor/helps/usage_helpers.go`). Used fields:

- `AuthID`, `Provider`, `Model`, `SessionID`, `ParentSessionID` (same
  `claude:`/`codex:` strings as header extraction when headers were present).
- `Failed`, `Failure.StatusCode` → failure classification.
- `Detail` token counts including cache read/creation → usage and cache metrics.
- `ResponseHeaders` → passive quota observation (`Anthropic-Ratelimit-Unified-*`,
  `X-Codex-Primary-*`/`Secondary-*`).

Never stored: `APIKey`, `Failure.Body`, other headers. `Failure.Body` is only
matched against known network error texts.

There is no correlation ID between a pick and its usage record. Results are
attributed by (provider, session key, auth ID). Requests without a session are
counted per account but not joined to a specific decision.

## Selection pipeline

```
pick(req)
  provider ∉ {claude, codex} or mixed → not handled (host decides)
  the request's first account just failed with a network error
      and network_retries is not used up → reject; the host offers the account again (ADR 0006)
  key := session(headers, metadata, caller_scope)          # may be empty
  pinned_auth_id present → choose that candidate, never rebind against it
  binding(key) exists:
      bound account offered and usable      → keep (reason: affinity)
      bound account permanently unusable    → choose new, rebind (reason: rebind:<cause>)
      bound account temporarily unusable    → choose new for this request, keep binding (failover)
  no binding:
      parent binding usable and inheritance on → inherit
      else rank usable candidates by policy    → bind
  nothing usable with trustworthy quota → not handled (host built-in scheduler)
mode = shadow → record decision, return not handled
```

"Usable" requires: offered by the host; not disabled; not auth-failed; not
confirmed exhausted for the requested model's windows; circuit not open.
Unknown or stale quota does **not** break an existing binding (staleness is not
evidence of failure) but does exclude the account from new-session ranking.

Rankings respect host priority first (higher tier wins while any account in it
is usable), then optional plugin priority (`manual_priority`), then the policy:

- `reset_first` (default): earliest long-window reset (weekly, or monthly when
  that is the account's long window).
- `quota_pressure`: remaining long-window % ÷ max(hours to reset, 0.5)
  (Jeffery Zhang's formula).
- `balanced`: reset-first, but accounts above the five-hour soft limit are
  ranked after accounts below it.

Ties break by remaining percentage, then auth ID.

New sessions skip accounts whose most constrained window has less than
`new_session_min_remaining` percent left (default 5, reason `low_headroom`),
unless nothing else is usable. Reset-first would otherwise start long
conversations on an account that is nearly empty because it resets soonest.
Bound sessions are not affected: they stay until the account is actually
exhausted.

## Quota model

Each account has a snapshot of windows with explicit semantics:

| Window | Claude source | Codex source |
|---|---|---|
| five-hour | `five_hour` | window with `limit_window_seconds = 18000` |
| weekly | `seven_day` | `604800` |
| monthly | — | `2419200–2678400` |
| model weekly | `seven_day_<family>` (sonnet, opus, fable, …) | — |

All values are stored as **used percent 0–100**. Claude passive headers report
utilization as a 0–1 fraction and are scaled; Codex headers already report
percent. Remaining = 100 − used is computed in one place.

Evidence rules:

- A window past its reset time is `reset_pending` until fresh data arrives; the
  plugin schedules a poll shortly after each reset. It assumes a reset only with
  `exclusive_accounts` (ADR 0009).
- Snapshots older than `max_age` are `stale`.
- Passive observations update windows only when the header set is complete.
- A 429 that the provider headers attribute to a window marks it exhausted
  until that window's reset (verified by the next poll).

Polling uses read-only `GET` usage endpoints, never inference, with per-account
exponential error backoff and jitter, clock-aligned regular polls, probes 30
seconds before and after each reset, bounded passive skip, and a
rate-limited manual refresh.

With `exclusive_accounts`, `Snapshot.Settle` restates the stored snapshot whenever
it is read: ended windows count as unused, Claude's weekly windows get their next
weekly reset time, and windows stay current until a request uses them without
reporting them (`Window.UsedSince`). The stored snapshot is not changed, so the
setting can be turned off at any time. `neededPoll` replaces regular polls, reset
probes, and passive skip.

## ID mapping

Off by default (`id_mapping`). When on, the client and the upstream see different IDs in
Claude conversations (ADR 0008). It is independent of
`mode`: requests are mapped in shadow mode too. The code is in `internal/idmap`
(algorithm, key file, locating IDs) and `internal/plugin/mapping.go` (CPA's hooks).

```
client → CPA → scheduler.pick → plugin: encrypt IDs → CPA executor → upstream
client ← CPA ←───────────────── plugin: decrypt IDs ← CPA executor ← upstream
```

| Hook | What is mapped |
|---|---|
| `request.intercept_after` | in `messages[].content[]`: `id` of blocks whose type ends in `tool_use`, `tool_use_id`, `caller.tool_id`; `thread.previous_message_id`; `diagnostics.previous_message_id`; `container`; `<tool-use-id>…</tool-use-id>` in the text of user and system messages; ID members of `metadata.user_id`; `cc_*_id` and `cc_prev_req` in the billing line of `system`; the headers `X-Claude-*-Id` and `X-Client-Request-Id` |
| `response.intercept_after` | the message `id`, `container.id`, and the same fields in `content[]`; `request_id` of an error. Headers that name the request or the account are removed |
| `response.intercept_stream_chunk` | the same fields in `message_start`, `content_block_start`, and `message_delta` events; `request_id` of `error` events; the headers, before the first event |

- **One direction each way.** Requests are always encrypted, responses always decrypted.
  The plugin never has to know whether it has seen an ID before.
- **The request hook runs after CPA chose the account and before its executor.** Every
  attempt starts from the client's request, so a retry or failover never maps an ID
  twice. The account's auth ID is part of the encryption (`id_mapping_per_account`), so
  accounts see different IDs for the same conversation.
- **Only the bytes of the IDs change.** The scanner walks the JSON structure and returns
  byte-range edits (`BodyEdits`); it does not enter tool input, tool output, or tool
  definitions. In text it maps only the tool ID of Claude Code's task notifications,
  which names a call of the same conversation. Text the model wrote is never changed. A body it cannot parse is passed on, and CPA reports the error.
- **A response uses the key and account of its request**, recorded by CPA's request ID
  until `request.complete`, or for an hour without activity. Changing the settings does
  not affect how a running request is restored, except that CPA stops calling the hooks
  once `id_mapping` is off.
- **Usage records name the mapped session.** CPA reads the session from the headers that
  the hook returned. The plugin keeps a map from each mapped session identity to the
  client's for 24 hours and translates it back before it attributes the result.
- **The dashboard shows what happened to each ID.** `idmap.Log` keeps the IDs of the last
  100 sessions per account in memory, up to 200 per type, and `GET …/sessions/ids`
  returns them. The scanner also reports members whose name looks like an ID but that it
  does not map, so new API fields become visible. The log is not needed for the mapping.
- **Failures end the request.** CPA ignores interceptor errors and would send the
  client's IDs. If the key cannot be used, or the account or request ID is missing, the
  plugin terminates the request with a 500. The dashboard shows why a key cannot be used;
  the file is read again on the next request, so repairing it is enough.
- **Only requests whose client and upstream both use the Anthropic Messages format** are
  mapped. Codex and translated formats pass unchanged.

Measured with CPA v8.1.36 on linux/amd64: a 25 MB request with 2,000 IDs takes about
0.05 s longer than without mapping (1.0 s in total), and CPA's peak memory grows by about
16 MB. Up to 1,000 IDs take about 20 ms the first time; later turns read them from an
in-memory cache in well under a millisecond.

## Persistence

State lives in `state_dir` (default `plugins/quota-pilot-data`, which the
stock compose file already mounts as a volume):

- `state.json`: bindings, account health, quota snapshots, quota history, settings
  generation. Written atomically (temp file, fsync, rename, fsync dir), debounced
  to at most once per second and on shutdown. Corrupt files are moved aside and
  the plugin starts empty.
- `idmap.key`: the key of the ID mapping, 64 hexadecimal characters, mode 0600. Created
  when `id_mapping` is first turned on and never replaced.
- `state.lock`: advisory `flock`. A second process sharing the directory runs
  without persistence and reports it on the dashboard.

Session keys are stored as SHA-256 hashes of (caller scope, session ID). No
credentials, tokens, prompts, request bodies, or API keys are persisted.

JSON was chosen over SQLite: the state is small and bounded, writes are
whole-document, and a pure-Go SQLite would add several MB and cgo-free build
complexity for no integrity gain over atomic rename (ADR 0003).

## Dashboard

- Static React + TypeScript bundle embedded in the plugin binary and served as
  plugin resources under `/v0/resource/plugins/quota-pilot/`. Resources
  are unauthenticated, so they contain no data.
- All data comes from management routes under
  `/v0/management/plugins/quota-pilot/`, which CPA authenticates with the
  management key. The dashboard reads the key that the management page (the
  official panel or CPAMP) remembers in `localStorage` (same origin;
  `web/src/cpaSession.ts`). If there is none or CPA rejects it, the dashboard asks
  for the key once and remembers it in `localStorage` as well.
- Settings are written through CPA's own `PATCH
  /v0/management/plugins/quota-pilot/config`, so `config.yaml` stays the
  single source of truth and CPA hot-reloads the plugin. The plugin validates
  first via its own endpoint. CPA plans to remove its own endpoints under
  `/v0/management` on 2027-01-01; plugin routes stay. The dashboard then writes the
  section through `/v8/management/config/plugins/configs/quota-pilot`. It does not
  use v8 earlier, because a v8 write converts the whole `config.yaml` to the v8 layout.

## Compatibility boundaries and gaps

- **CPA Home dispatch** (`home.enabled: true`): local plugin schedulers and
  plugin resources are bypassed by the host. The plugin stays loaded but receives no
  picks, so the Activity page shows no new decisions. The plugin cannot detect
  Home mode itself because it never sees CPA's configuration.
- **WebSocket**: CPA pins a Responses WebSocket connection to one account
  (`pinned_auth_id`); the plugin only ever sees that candidate and records it.
  Affinity across connections works through the session headers.
- **Mixed-provider routes** are left to the host.
- **Body-only session IDs** get no persistent affinity (see above).
- **Multiple proxy instances** sharing one state directory: only the lock holder
  persists. Bindings are per instance; a load balancer in front of several
  proxies must itself be sticky.
- **Credential proxies**: polls use the account `proxy_url`, then environment
  proxies, then direct; a malformed `proxy_url` fails the poll. Accounts with
  `base_url` are not polled; passive observation still applies.
