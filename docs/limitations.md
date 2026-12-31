# Limitations

Known limits of quota-pilot 2.1.3, grouped by cause. Each item says what happens and what to do about it.

## Imposed by CPA's plugin interface

- **No request body at pick time.** Session identity comes from headers only. Clients whose session ID appears only in the body (Claude `metadata.user_id`, Codex `prompt_cache_key`) get quota-aware routing per request but no persistent affinity. Claude Code and Codex CLI send session headers, so they are unaffected.
- **No canonical session ID at pick time.** CPA computes `canonical_session_id` after selection. The plugin re-derives the session from headers with the same precedence. A unit test pins this to CPA's extractor, so drift will surface on SDK upgrades, but a future CPA change to header handling needs a plugin update.
- **CPA Home dispatch** (`home.enabled: true`) bypasses plugin schedulers entirely. The plugin stays loaded and its dashboard works, but it routes nothing. The plugin cannot detect Home mode.
- **Mixed-provider requests** (one request whose candidates span Claude and Codex) are left to CPA's own routing.
- **WebSocket connections** are pinned by CPA to one account for their lifetime (`pinned_auth_id`). The plugin records the choice but cannot move the connection. Affinity across connections still works through session headers.
- **Candidate filtering happens first.** CPA removes cooled-down, disabled, model-ineligible, and already-tried accounts before the plugin sees the list. Two consequences:
  - After a 5xx, CPA applies its own cooldown (about 60 s, shorter with `Retry-After`) on top of the plugin's circuit breaker.
  - A bound account in CPA cooldown simply isn't offered. The plugin fails over for that request and keeps the binding.
- **Usage records arrive asynchronously**, one per upstream attempt, after the response. Health changes (429, 401, 5xx) take effect from the next pick, not the attempt in flight. CPA's own retry covers the attempt in flight.
- **Same-account retries depend on CPA's `request-retry`**, which plugins cannot read. If it is lower than `network_retries`, up to two requests fail on a network error before the plugin stops retrying. The settings page shows a warning.
  - An HTTP proxy that refuses a connection with an error status (such as 502) is not retried: CPA does not treat it as a network error. SOCKS5 proxies are not affected.
  - An attempt that takes longer than 10 s to fail is not retried, and neither is a response that has already started.
- **Native plugins run in CPA's process** with access to its credentials and traffic. Expected errors and panics in `pick` fall back to CPA routing. A crash in native code can still take CPA down.

## Quota data

- **The quota endpoints are undocumented** (`/api/oauth/usage`, `/backend-api/wham/usage`) and can change without notice:
  - Parsers ignore unknown fields.
  - If a required window is missing, the account is marked unknown, which means it takes no new sessions.
  - If every account is unknown, routing falls back to CPA.
- **Polling cadence bounds freshness.** Between polls (default 5 min) the plugin relies on rate-limit headers from normal traffic (`passive_quota`). An idle account changes only at the next poll. Quota older than `max_age` (default 10 min) is stale:
  - Stale data does not move existing bindings.
  - Stale accounts take no new sessions.
- **Resets are not assumed.** A window whose reset time has passed stays `reset_pending` until a poll confirms fresh quota. The plugin polls shortly after each reset, so the gap is usually under a minute. During it, a bound session on that account keeps its binding, but the account is not used for new sessions.
- **`exclusive_accounts` trusts reset times and this CPA's traffic** (ADR 0009). While it is on:
  - Usage outside this CPA is not seen until the account's next request here.
  - An early reset or a plan change is not noticed on an exhausted account, because it gets no traffic. Refresh it in the dashboard.
  - Claude's weekly limits are expected to reset at the same time every week. If the provider moves an account's reset time, the next request's headers correct it.
  - After a Codex weekly or monthly reset, the next reset time is unknown until the account's next request. `reset_first` and `balanced` rank such an account last.
  - If a window did not reset on time, the next request gets a 429. Its headers correct the data, and CPA retries on another account.
  - A model limit that the quota endpoint did not list at the last poll stays unknown until a manual refresh or a 429.
- **Refreshes in CPA's or CPAMP's own panel do not reach the plugin.** Those panels query the provider through CPA's `api-call` endpoint, which plugins cannot observe. Use the refresh buttons in the plugin's dashboard.
- **Burn-rate estimates** (time to exhaustion) are a least-squares fit over recent quota samples within the current window. They need several samples, so they appear about 15 minutes after start or a reset. They assume the recent pace continues.
- **Codex windows** are classified by `limit_window_seconds` (5 h, 7 d, 28–31 d); passive headers use the equivalent `Window-Minutes` values. Unfamiliar lengths are skipped with a debug log while recognized windows are retained. Missing lengths default to five-hour for the primary window and weekly for the secondary window. If skipping an unfamiliar long window leaves no recognized long window, the account assesses as unknown for new sessions.
- **Credentials with `base_url`** are not polled. Passive headers still update them. Account `proxy_url` is supported; malformed settings fail closed with `invalid_proxy_url`. Poll transports are cached per proxy URL and released on shutdown.
- **Global CPA `proxy-url` is unavailable separately to native scheduler plugins.** CPA v8.0.27 exposes it through provider contexts, but not this plugin's lifecycle/auth callbacks. `host.http.do` applies the global proxy but follows redirects without a disable option. To preserve bearer-token redirect protection, quota polls instead use account `proxy_url`, then `http.ProxyFromEnvironment`, then direct. Configure an account proxy or process environment proxy when polling must use a proxy.
- **Token counts are not costs.** The Usage page reports what CPA reports per attempt (requests, input, output, cache reads and writes). It does not estimate money.

## Routing behaviour

- **Affinity is per model by default** (`affinity_scope: model`). A session that uses Opus for the main thread and Haiku for subagents can hold one binding per model, possibly on different accounts. Set `affinity_scope: provider` to keep a session on one account for all models of a provider.
- **The new-session minimum** (`new_session_min_remaining`, default 5 %) keeps new sessions off nearly empty accounts while another account is ready. When every ready account is below it, the plugin still chooses among them by policy. Bound sessions keep using an account until it is actually exhausted.
- **Reset-first concentrates load.** By design, every new session goes to the soonest-resetting account until it runs low. Use `balanced` to spread five-hour usage, or `quota_pressure` to pace by remaining quota per hour.
- **Bindings expire after `affinity_ttl` of inactivity** (default 3 h). A session resumed after that is routed as new, possibly to a different account. Its prompt cache would have expired anyway for most providers.

## ID mapping

These apply only when `id_mapping` is on. It is off by default.

- **Start new conversations after a change.** Turning the mapping on or off, changing `id_mapping_per_account`, replacing the key, or renaming an auth file changes the IDs in running conversations. Models that check earlier messages may answer those with a 400.
- **Moving to another account changes the IDs that account sees** (`id_mapping_per_account: true`). Two consequences:
  - Models with preserved thinking (such as Opus 5.5 and Fable 5.1) may reject the conversation after the move. This has not been checked with real accounts.
  - CPA remembers which account produced each advisor result by its tool ID. After a move it no longer recognizes them and sends results to an account that cannot decrypt them. Conversations that never used the advisor tool are unaffected. Set `id_mapping_per_account: false` to avoid both.
- **The key cannot be recovered.** Without `idmap.key`, running conversations cannot be restored; start new ones. Back the file up with the state directory. The plugin never replaces an existing file, even a damaged one: it refuses Claude requests and the dashboard shows the reason.
- **Several CPA instances need the same key** and the same auth file names if a conversation can reach more than one of them. Copy `idmap.key` into each state directory.
- **Only Claude conversations are mapped**, and only when the client itself uses the Anthropic Messages format. Codex and translated formats pass unchanged.
- **IDs in the conversation stay as they are:** in tool input, tool results, and message text, except for the `<tool-use-id>` of Claude Code's task notifications. This includes the session ID in the paths of Claude Code's temporary files, subagent IDs, and background command IDs. File and batch IDs are not mapped either.
- **Error responses are not mapped.** CPA does not pass 4xx and 5xx responses to plugins. An ID quoted in an error message is the upstream's. With `passthrough-headers: true`, CPA also forwards the upstream's headers of such a response, including `request-id` and `anthropic-organization-id`. Leave `passthrough-headers` off (the default) to avoid this.
- **The accounts can still be linked by other means.** The conversation text is the same after a move, and so are the IDs in it. With `id_mapping_per_account: false`, all accounts also see the same session ID, and accounts with an API key the same device ID.
- **CPA's own views show mapped sessions.** Its usage records name the session as the upstream got it. The plugin's dashboard shows the client's sessions.
- **The list of a session's IDs shows what the plugin did, not the final request.** CPA changes the request afterwards; for OAuth accounts it replaces the device and account IDs. Only the client's own IDs are looked for in the conversation text, and only in requests. The list is empty after a restart until the session's next request.
- **Clients that rely on a response's request ID do not get it.** The request ID headers are removed, so a support request to the provider needs the ID from CPA's request log, which is off by default.
- **Message threads** (`thread.previous_message_id`): CPA looks up the thread's account with the client's ID and does not find it. The plugin's session binding then chooses the account, which is the same one as long as the session is bound. After a move, or without session headers, the upstream reports that the thread does not exist and the client has to send the whole conversation.
- **IDs with fewer than 8 characters after the prefix** or with unusual characters are not mapped.

## Deployment

- **One CPA instance per state directory.** The state file is protected by an advisory lock. A second instance pointed at the same directory runs without persistence and the dashboard shows a warning. Bindings are not shared across instances, so a load balancer in front of several proxies must itself be sticky by session.
- **Persistence is debounced** (at most once per second, plus on shutdown). A hard kill (`SIGKILL`, power loss) can lose up to about a second of new bindings. The state file is never left half-written: writes go to a temp file and are atomically renamed.
- **Docker:** state is persisted only if `state_dir` is inside a mounted volume. The default (`plugins/quota-pilot-data`) is inside the `plugins` mount of the provided compose file.
- **Clock:** reset countdowns and TTLs use the host clock. A badly skewed clock shows wrong countdowns. Ranking is affected only when the skew is comparable to the time left until reset.

## Dashboard

- **Opening without a key depends on the management page's storage.** The dashboard reads what CPA's official panel and CPAMP save with "Remember password" ("Remember credential" in CPAMP). That format is not a public interface and can change with a panel update. The dashboard then asks for the key once and remembers it itself.
- **The saved key belongs to one browser and one address.** Another browser or address asks for it again. It is obfuscated, not encrypted.
- **Saving settings through CPAMP 1.x needs a CPA with `/v0/management`.** CPA plans to remove its own endpoints there on 2027-01-01, and CPAMP 1.x does not forward the v8 ones. With such a CPA, use CPA's own address or edit `config.yaml`. The dashboard's other pages do not use these endpoints.
- **Account IDs appear in management API responses** because actions such as refresh need them. The UI displays them shortened, or uses your `account_alias`; exports replace them with opaque handles. Anyone with the management key can see full IDs.
- **Data is polled**, not pushed: every 5 s for activity, 10 s for the overview, accounts, and sessions, 30 s for usage. The UI can be that far behind.
- **Tested in Chromium only** (desktop and mobile emulation). Other evergreen browsers are expected to work but were not tested.

## Testing

- All automated tests use synthetic accounts and local TLS fixtures. The provider response and header formats come from the original plugin's parsers and CPA's own handling of these providers. They have not been verified against live endpoints in this work.
- ID mapping was tested with a synthetic upstream that checks that it gets its own IDs back. Whether real models accept mapped conversations has not been verified.
- Real Claude Code and Codex CLI binaries were not run against the proxy. Their session headers are taken from CPA's extractor.
