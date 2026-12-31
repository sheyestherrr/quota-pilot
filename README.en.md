# quota-pilot

[简体中文](README.md) | English

A [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) (CPA) scheduler plugin for Claude and Codex OAuth accounts. It keeps each conversation on one account and sends new conversations to the account whose quota is most at risk of expiring unused. It ships with a built-in dashboard.

- **Quota-aware:** it reads each account's five-hour, weekly, monthly, and per-model (Sonnet/Opus/…) windows. New sessions go to the account whose weekly quota resets soonest, or to another policy you choose.
- **Session-aware:** requests from the same Claude Code or Codex session (and its subagents) stay on the same account, so prompt caches stay warm and a quota change never moves an active conversation.
- **Failure-aware:** handles 401/403, 429, 5xx, and removed or disabled credentials. Network errors are retried on the same account first. Temporary failures fail over for one request; only confirmed, lasting failures move a session.
- **ID mapping (optional):** clients and Claude see different IDs of the same form (tools, messages, sessions, devices, requests, and more), restored automatically in the next turn. Off by default.
- **No core fork:** a native CPA plugin (ABI v2, schema 16), loaded by stock CPA v8.1.30 and later.

- **Author:** sheyestherrr (fork of [kpatdev/quota-router](https://github.com/kpatdev/quota-router), itself a fork of Shreyash/[webdevcaptain](https://github.com/webdevcaptain)'s quota-reset-router)
- **License:** [MIT](LICENSE)

> Not affiliated with or endorsed by Anthropic, OpenAI, or CLIProxyAPI. Check each provider's terms before routing subscription credentials through a proxy.

![Overview](docs/screenshots/overview-desktop-dark.png)

## Contents

- [How routing works](#how-routing-works)
- [Install](#install)
- [Docker](#docker)
- [Dashboard](#dashboard)
- [Configuration](#configuration)
- [Running next to kpatdev-quota-router](#running-next-to-kpatdev-quota-router)
- [Migrating from quota-reset-router](#migrating-from-quota-reset-router)
- [Security and privacy](#security-and-privacy)
- [Compatibility](#compatibility)
- [Limitations](#limitations)
- [Development](#development)

## How routing works

For every Claude or Codex request CPA offers the plugin its eligible accounts. The plugin answers from memory, without network calls:

1. **Session.** It derives a session from the request headers, using the same precedence CPA uses: `X-Claude-Code-Session-Id`, Codex `Session-Id` / thread headers, and generic session headers. The ID is hashed together with the client's API key, so two clients never share a session. Per-request IDs are ignored.
2. **Affinity.** If the session is bound to an account that is still usable, that account is chosen. A Claude Code subagent with no binding of its own inherits its parent session's account.
3. **Failures.**
   - After a network error (connection refused, reset, or closed; proxy unavailable) the request is retried on the same account `network_retries` times (default 2, after 0.5 s and 1 s). Only then does it fail over, and the binding is kept. Errors with an HTTP status are not retried.
   - The binding is kept and only this request fails over when the bound account is temporarily unusable: rate-limited, a circuit is open after 5xx or network errors, or a reset is awaiting confirmation.
   - The session is rebound when the account is exhausted, rejected (401/403), removed, disabled, or unable to serve the model. `rebind_policy` tunes this.
4. **New sessions.** The account is chosen by policy among accounts with fresh quota data:

   | Policy | Chooses |
   |---|---|
   | `reset_first` (default) | the account whose weekly (or monthly) quota resets soonest, so it gets used before it expires |
   | `quota_pressure` | highest remaining % ÷ hours to reset: spends quota at the rate it expires |
   | `balanced` | reset-first, but accounts above the five-hour soft limit go last |
   | `manual_priority` | your `account_priority` first, then one of the above |

   CPA's own credential `priority` tiers always come first. Accounts with less than `new_session_min_remaining` % left (default 5) are skipped for new sessions while others are ready.
5. **Delegation.** The request goes back to CPA's own routing when the plugin has nothing trustworthy to choose from: no fresh quota yet, mixed providers, or a WebSocket pinned by CPA. The plugin never makes a worse choice than CPA would.

Quota data comes from:
- A background poller making read-only `GET` requests to `api.anthropic.com/api/oauth/usage` and `chatgpt.com/backend-api/wham/usage`. It polls every `poll_interval`, around each reset, and on demand. With `exclusive_accounts`, it polls only when needed; see [below](#exclusive_accounts).
- Rate-limit headers on normal responses (`passive_quota`).

It never sends inference requests to measure quota and never refreshes or writes credentials. A passed reset time is not treated as a reset until fresh data confirms it, except with `exclusive_accounts`.

[docs/architecture.md](docs/architecture.md) has the full pipeline. The decision explorer on the Activity page shows, for each request, why an account was chosen and why the others were skipped.

## Install

1. Download `quota-pilot_<version>_<os>_<arch>.zip` for your platform from the [latest release](https://github.com/sheyestherrr/quota-pilot/releases/latest) and check it against `checksums.txt`. Releases are for Linux and Windows; for macOS, build the plugin as described under [macOS](#macos). Optionally verify build provenance: `gh attestation verify <zip> --repo sheyestherrr/quota-pilot`.
2. Extract `quota-pilot.so` (Linux), `.dylib` (macOS), or `.dll` (Windows) into CPA's plugin directory (`plugins.dir`) as a regular file. Symlinks are not loaded.
3. Merge into `config.yaml`:

   ```yaml
   plugins:
     enabled: true
     dir: plugins
     configs:
       quota-pilot:
         enabled: true
         priority: 10
         mode: shadow      # record decisions only; switch to active after review
   ```

4. Restart CPA and open the [dashboard](#dashboard). In `shadow` mode the Activity page shows what the plugin *would* have chosen. When it looks right, set `mode: active` (in the dashboard's Settings or `config.yaml`).

`priority` orders plugins, not accounts. CPA asks scheduler plugins from the highest priority to the lowest and uses the first one that returns a result.

## Docker

### Install through a custom store

Once this repository has a published release containing the platform ZIPs and
`checksums.txt`, add this custom store URL in CLIProxyAPI's plugin store:

```text
https://raw.githubusercontent.com/sheyestherrr/quota-pilot/main/registry.json
```

Alternatively, merge these settings into your existing Docker deployment's
`config.yaml` (preserve any existing store sources and plugin configs):

```yaml
plugins:
  enabled: true
  dir: /CLIProxyAPI/plugins
  store-sources:
    - https://raw.githubusercontent.com/sheyestherrr/quota-pilot/main/registry.json
  configs:
    quota-pilot:
      enabled: true
      priority: 10
      mode: shadow
```

Keep `/CLIProxyAPI/plugins` mounted to a persistent host directory or Docker
volume. Restart CPA after changing its deployment configuration, then install
**Quota Pilot** from the store. Open the dashboard below, review Activity while
using your CLI normally, and switch Settings to `active` when ready.

The registry must be pushed to `main` before that URL works. A registry alone
does not make an unpublished plugin installable; the store downloads binaries
from this repository's latest published GitHub release.

### Manual installation

[`deploy/docker-compose.yml`](deploy/docker-compose.yml) runs the official `eceasy/cli-proxy-api` image with the plugin:

```sh
mkdir -p plugins auths
cp quota-pilot.so plugins/          # linux_amd64 or linux_arm64 build
cp deploy/config.example.yaml config.yaml    # set api-keys and the management secret
docker compose -f deploy/docker-compose.yml up -d
```

Plugin state (session bindings, quota cache, usage history, ID mapping key) is written to `plugins/quota-pilot-data/`, inside the `plugins` volume the compose file already mounts. Bindings survive `docker restart`, `docker compose down`/`up`, and image upgrades. `tests/docker_persistence.py` checks this against the official image. To keep state elsewhere, set `state_dir` and mount that path. Two CPA containers must not share one state directory: the second runs without persistence and the dashboard says so.

## Dashboard

Sign in to CPA's management page (`http://<cpa-host>:8317/management.html`), then open **Quota Pilot** from its menu. You can also open `http://<cpa-host>:8317/v0/resource/plugins/quota-pilot/index.html` directly. With [CPAMP](https://github.com/cpamp-hq/cpamp), use CPAMP's address instead.

CPA requires the management key for plugin data. The dashboard gets it in this order:
1. **Automatically.** Sign in to the management page with "Remember password" ("Remember credential" in CPAMP) selected, and the dashboard opens by itself. This works with CPA's official panel and with CPAMP.
2. **Entered once.** Otherwise the dashboard tells why and asks for the key. Once accepted, the key is saved in this browser and not asked for again. Enter the password of the management page at the same address: through CPAMP that is CPAMP's admin key, not CPA's management key.

The key has to be entered again in another browser, at another address, after clearing browser data, and after the key has changed. The Settings page can remove the saved key.

The dashboard is available in Simplified Chinese (default) and English. Switch at the bottom of the sidebar; the choice is stored in the browser.

| Page | Shows |
|---|---|
| Overview | per-provider account health, the account the **next new session** will use and why, active sessions, next reset |
| Accounts & Quotas | every window with reset times, burn-rate estimates (time to exhaustion at the current pace), per-account refresh, details drawer |
| Sessions | bound sessions (hashed IDs), account, client, subagent lineage, last outcome; clear bindings; see the ID mapping of each session |
| Activity | routing decisions with filters; the decision explorer lists the ranking and every skipped account with its reason |
| Usage | requests, failures, tokens, cache reads, affinity hits and account switches over 6 h / 24 h / 7 d, by account |
| Settings | every option with validation, policy simulator, export of redacted state |

Light and dark themes, following CPAMP inside its panel; desktop and mobile:

| | |
|---|---|
| ![Accounts](docs/screenshots/accounts-desktop-light.png) | ![Activity](docs/screenshots/activity-desktop-dark.png) |
| ![Usage](docs/screenshots/usage-desktop-dark.png) | ![Settings](docs/screenshots/settings-desktop-light.png) |

<p>
<img src="docs/screenshots/overview-mobile-dark.png" width="200" alt="Overview on mobile">
<img src="docs/screenshots/accounts-mobile-light.png" width="200" alt="Accounts on mobile">
<img src="docs/screenshots/sessions-mobile-dark.png" width="200" alt="Sessions on mobile">
</p>

Settings are saved through CPA's own `PATCH /v0/management/plugins/quota-pilot/config`, so `config.yaml` remains the single source of truth. Once CPA removes that endpoint, `/v8/management/config` is used instead. CPA reloads the plugin without a restart. Session bindings and quota data are kept across the reload.

## Configuration

Quota polls use the account `proxy_url` first (`http`, `https`, `socks5`, or `socks5h`; CPA also supports `direct` and `none`), then `http.ProxyFromEnvironment`, then direct. Invalid account proxy settings fail with `invalid_proxy_url`. CPA's global `proxy-url` is not available separately through the native scheduler API. Its `host.http.do` callback follows redirects without a disable option, so the poller cannot use it while preserving bearer-token redirect protection. Set account proxies or process environment proxies for polling. Accounts with `base_url` remain unpolled.

All keys go under `plugins.configs.quota-pilot`. `enabled` and `priority` belong to CPA.

| Key | Default | Allowed | Purpose |
|---|---|---|---|
| `mode` | `shadow` | `shadow`, `active` | `shadow` records decisions only; `active` routes |
| `strategy` | `reset_first` | `reset_first`, `quota_pressure`, `balanced`, `manual_priority` | new-session policy |
| `manual_priority_base` | `reset_first` | `reset_first`, `quota_pressure`, `balanced` | tie-break policy under `manual_priority` |
| `account_priority` | `{}` | auth ID → −1000..1000 | plugin priority per account (higher first; `manual_priority` only) |
| `account_alias` | `{}` | auth ID → ≤ 40 chars | display name in the dashboard |
| `new_session_min_remaining` | `5` | 0–50 | % left below which an account takes no new sessions while others are ready |
| `pressure_min_hours` | `0.5` | 0.1–24 | floor on hours-to-reset in `quota_pressure` |
| `balanced_five_hour_soft_limit` | `85` | 50–100 | five-hour used % above which `balanced` ranks an account last |
| `network_retries` | `2` | 0–5 | retries on the same account after a network error, see below; `0` disables |
| `schedule_across_priorities` | `true` | bool | let CPA offer accounts from lower priority tiers so the plugin can fail over to them |
| `affinity_enabled` | `true` | bool | keep sessions on one account |
| `affinity_ttl` | `3h` | 5m–168h | idle time after which a binding expires |
| `affinity_scope` | `model` | `model`, `provider` | bind per model, or one account per session for all models |
| `affinity_inherit_parent` | `true` | bool | subagents start on their parent session's account |
| `affinity_max_sessions` | `20000` | 100–200000 | binding cap; least recently used are evicted |
| `rebind_policy` | `conservative` | `conservative`, `eager`, `never` | when a session moves; see below |
| `passive_quota` | `true` | bool | learn quota from response headers between polls |
| `exclusive_accounts` | `false` | bool | the accounts are used only through this CPA; idle accounts are not polled, see below |
| `poll_interval` | `5m` | 1m–24h | quota refresh interval |
| `passive_skip` | `1m` | 0s–1h | skip a regular poll when response headers updated the account this recently; `0` disables |
| `passive_skip_max` | `30m` | 1m–24h | poll anyway once the last successful poll is this old |
| `max_age` | `10m` | `poll_interval`–168h | how long quota data stays valid; an account with stale data usually gets no new sessions until the data is updated |
| `request_timeout` | `10s` | 1s–30s | timeout per quota request |
| `id_mapping` | `false` | bool | map the IDs of Claude conversations; see below |
| `id_mapping_per_account` | `true` | bool | each account sees its own IDs for the same conversation; only with `id_mapping` |
| `state_dir` | `plugins/quota-pilot-data` | path | persistent state directory |
| `activity_retention` | `1000` | 100–20000 | routing decisions kept for the Activity page |
| `history_retention` | `168h` | 1h–720h | usage and quota history kept for charts and burn rates |

`rebind_policy`:
- `conservative` moves a session only on confirmed exhaustion, a credential rejection, removal, disablement, or the account losing the model.
- `eager` also moves it after a temporary failover succeeds on another account.
- `never` fails over per request but keeps the binding unless the account is removed.

<a id="exclusive_accounts"></a>
`exclusive_accounts` is for accounts used only through this CPA. Their quota does not change without a request, so regular polls are unnecessary:

```yaml
exclusive_accounts: true
passive_quota: true
poll_interval: 6h
max_age: 24h
```

- Quota comes from response headers. One minute after its reset time, a window counts as unused.
- Claude's weekly limits reset at a fixed time each week, so the plugin computes their next reset. Claude's five-hour window and all Codex windows get a new reset time with the next request.
- The plugin still polls:
  - a new account, or a credential that now belongs to another upstream account;
  - when a used window is missing from response headers, such as the separate Sonnet and Opus limits, at most once per `poll_interval`;
  - to verify a credential that was rejected;
  - when you refresh in the dashboard.
- After a failed poll, the retry delay grows up to `poll_interval`.
- The data of idle accounts does not become stale. It does only if quota was used and the data could not be updated within `max_age`.
- `passive_skip` and `passive_skip_max` have no effect.
- Leave it off if the accounts are also used elsewhere.
- Refresh in the plugin's dashboard after the provider resets quota early or the plan changes. The plugin does not see refreshes made in CPA's or CPAMP's own panel.

`network_retries` is carried out by CPA's retry rounds, so CPA's `request-retry` must be at least this value:

```yaml
request-retry: 3
```

- If `request-retry` is lower, a network error fails the request instead of moving it to another account. The settings page shows a warning, and the plugin lowers the number of retries after CPA leaves two of them undone in a row.
- An attempt that takes longer than 10 s to fail, such as a connection timeout, is not retried.
- An HTTP proxy that refuses a connection with an error status, such as 502, is not retried, because CPA does not treat it as a network error. SOCKS5 proxies are not affected.
- All attempts of one request count as one failure. After 3 failures within 5 minutes the account is paused for 1 minute, longer if it happens again, up to 10 minutes.

`id_mapping` gives the client and the upstream different IDs, so that records on both sides cannot be matched by an ID, and several accounts cannot be linked by the same session or device ID. IDs that the upstream issued are restored in the next turn:

| Step | Client | Upstream |
|---|---|---|
| The upstream returns a tool call | receives `toolu_01roLg1HNrPF1Q6BghqKWqry` | sends `toolu_01D7FLrfh4GYq7yT1ULFeyMV` |
| The client returns it in the next turn | sends `toolu_01roLg1HNrPF1Q6BghqKWqry` | receives `toolu_01D7FLrfh4GYq7yT1ULFeyMV` |

What is covered:

| ID | Where | Treatment |
|---|---|---|
| tool, message, container | request and response bodies | mapped, restored in the next turn |
| session, subagent, remote session, remote container | request headers `X-Claude-*-Id`, `metadata.user_id` | mapped |
| device, account | `metadata.user_id` | mapped; for OAuth accounts CPA then puts in the account's own values |
| prompt, client request | `X-Claude-Code-Prompt-Id`, `X-Client-Request-Id`, billing tag `cc_prompt_id` | mapped |
| upstream request | `request_id` of error events, billing tag `cc_prev_req` | mapped |
| upstream request, organization, workspace, user profile | response headers `request-id`, `x-request-id`, `x-amzn-requestid`, `cf-ray`, `anthropic-organization-id`, `anthropic-workspace-id`, `anthropic-user-profile-id` | removed |

- Everything else in requests and responses stays unchanged. Codex is not affected.
- IDs in conversation text, tool input, and tool output are left alone, such as a session ID in a file path. The tool ID in Claude Code's task notifications is the exception.
- CPA's usage records show the mapped session IDs. The plugin's session affinity and activity view are not affected.

On the Sessions page, "ID mapping" shows what the client and the upstream see for each ID of a session, and where it occurs:
- **Mapped:** the two sides see different values. The list says which side issued the ID.
- **Removed from the response:** response headers that the client does not get.
- **Not mapped:** the session ID and similar IDs inside the conversation, IDs that are too short, and fields that the plugin does not know but whose name looks like an ID.

A session that has used several accounts is listed once for each. The records are kept in memory only, the latest 200 per type.

- Start new conversations after changing `id_mapping` or `id_mapping_per_account`. Running ones may fail with a 400.
- The mapping uses the key file `idmap.key` in the state directory, created when the mapping is first turned on. Back it up: without it, running conversations cannot continue.
- While the key file cannot be used, the plugin refuses Claude requests and the dashboard shows the reason.
- After a session moves to another account, that account sees other IDs in the earlier messages. If sessions fail because of this, set `id_mapping_per_account` to `false`.

Change settings without a restart from the dashboard, or with CPA's API:

```text
PATCH /v0/management/plugins/quota-pilot/config
{"mode": "active", "strategy": "quota_pressure"}
```

Invalid values are rejected field by field. `POST /v0/management/plugins/quota-pilot/settings/validate` checks a change without applying it.

### Management API

All routes are under `/v0/management/plugins/quota-pilot/` and require CPA's management key (`Authorization: Bearer …` or `X-Management-Key`):

`GET status` · `GET overview` · `GET accounts` · `GET sessions` · `GET activity` · `GET decision?id=` · `GET usage?range=6h|24h|7d` · `GET settings` · `POST settings/validate` · `POST refresh` · `POST simulate` · `POST sessions/clear` · `GET export`

`status` keeps the fields of the original plugin's status route.

### Disable

```text
PATCH /v0/management/plugins/quota-pilot/enabled
{"enabled": false}
```

CPA's configured routing resumes after it reloads; state is kept on disk for when the plugin is enabled again.

## Running next to kpatdev-quota-router

This plugin is a fork of [kpatdev-quota-router](https://github.com/kpatdev/quota-router). The two have separate plugin IDs, settings, state directories, and paths, so you can install both and switch at any time.

1. Keep `kpatdev-quota-router` and install this plugin. Give this plugin the higher `priority` and use `mode: shadow`. It then only records decisions; `kpatdev-quota-router` still chooses the account.
2. When the decisions on the Activity page look right, set this plugin to `mode: active` and disable `kpatdev-quota-router`.
3. To switch back, disable this plugin and enable `kpatdev-quota-router`. No reinstall or CPA restart is needed.

- The plugins do not share session bindings. Running conversations can change accounts after a switch.
- While both are enabled, each polls quota on its own.
- If `id_mapping` was on, start new conversations after a switch.
- **kpatdev Quota Router** in the official plugin store is the upstream plugin, without this repository's features.

## Migrating from quota-reset-router

This plugin is a drop-in replacement for quota-reset-router. The plugin IDs differ, so they do not collide in the plugin store.

1. Stop CPA.
2. Remove `quota-reset-router.so` / `.dylib` / `.dll` from the plugin directory and add `quota-pilot.*`.
3. Rename the config block from `plugins.configs.quota-reset-router` to `plugins.configs.quota-pilot`. All existing keys (`mode`, `poll_interval`, `max_age`, `request_timeout`) keep their meaning; every new key has a default.
4. Optional: move `plugins/quota-reset-router-data` to `plugins/quota-pilot-data`, or set `state_dir` to the old directory. The original plugin kept no session state, so starting fresh loses nothing but cached quota, which refreshes within a minute.
5. Update any scripts that call `/v0/management/plugins/quota-reset-router/…` to the new ID. `status` keeps its original fields.
6. Start CPA. With the default `reset_first` policy, a request without session headers is routed exactly as before, with one exception: an account with less than 5 % left no longer takes new sessions while another account is ready (`new_session_min_remaining: 0` restores the old behaviour).

[CHANGELOG.md](CHANGELOG.md) lists every change from the original.

## Security and privacy

- **No secrets leave the plugin.** OAuth tokens, refresh tokens, authorization headers, API keys, credential files, request bodies, and prompt text never appear in dashboard responses, logs, exports, or the state file. The plugin test suite checks every management route and the state file for synthetic secrets.
- **Identifiers are minimized.** The state file holds session IDs only as truncated SHA-256 hashes of (client key scope, session ID). With `id_mapping` on, the original and mapped IDs of recent sessions are kept in memory for the dashboard. They are never written to disk, logs, or exports, and are dropped after 24 hours without a request. Account IDs are credential file names and often contain an email address. The dashboard displays them shortened (`claude-w•••@•••.example.json`) unless you set an `account_alias`. Exports replace them with opaque handles. Management API responses include full IDs, because actions such as refresh need them.
- **ID mapping key.** `idmap.key` is kept only in the state directory with mode `0600`. It never appears in the dashboard, logs, or exports. Whoever has the file can restore mapped IDs.
- **Management key.** The dashboard uses the key that the management page keeps in the browser's `localStorage`, or the key entered in the dashboard, and only for the management API at the same address. It never puts the key in URLs. An entered key is also kept in `localStorage` once accepted, never on the server. Both are obfuscated, not encrypted, so do not save the key on a shared device.
- **Static assets carry no data** and are served with a strict CSP (`default-src 'self'`, no inline scripts, no third-party origins, no analytics).
- **Quota polling** uses account proxies, then environment proxies, then direct, and never follows redirects. Credentials with `base_url` are not polled. See the configuration reference for the global proxy limitation.
- **Mutating routes** require JSON, cap bodies at 64 KiB, and the destructive one (clear sessions) requires an explicit confirmation string.

The plugin runs inside the CPA process, like every native plugin, with access to CPA's credentials and traffic. Install it only from releases you can verify.

## Compatibility

| CPA | Platform | Tested |
|---|---|---|
| v8.1.36 | linux/amd64 | full host scenario with the official release binary: Claude + Codex routing, affinity, subagents, network error retries, 429/503/401 handling, ID mapping, restart persistence, streaming, settings reload, dashboard, auth, disable |
| v8.1.36 | official Docker image (linux/amd64) | bindings survive `docker restart` and container recreation |
| v8.1.36 | windows/amd64 | load test in CI (plugin loads, registers, serves routes) |
| v8.1.36 | darwin/arm64, darwin/amd64 | load test and host scenario, only when CI is started by hand; last passed with 2.1.0 |

See [docs/compatibility.md](docs/compatibility.md) for the full matrix and how each row was produced.

Requirements: CPA v8.1.30 or later (plugin ABI v2, schema 16). Linux needs glibc 2.34+. macOS 12+. The Intel macOS build uses a patched Go toolchain (see [macOS](#macos)).

## Limitations

The short list:
- Session affinity needs session headers. Claude Code and Codex send them; clients that put the session ID only in the request body get per-request routing.
- CPA Home dispatch bypasses plugin schedulers.
- Bindings are per CPA instance.
- The quota endpoints are not public APIs.
- ID mapping has not been verified with real accounts. It does not cover IDs in conversation text, tool input, and tool output, or 4xx and 5xx error responses.

[docs/limitations.md](docs/limitations.md) has the full report.

## Development

```sh
make test         # gofmt, go vet, Go tests with the race detector
make linux-test   # same, in the pinned Linux container
make web          # build the dashboard into internal/mgmt/dist (committed; CI checks it is current)
make build        # dist/<target>/quota-pilot.<so|dylib|dll>
make native-test  # Linux: load the library through plugin ABI v2
make host-test    # run the official CPA release with the plugin against local TLS fixtures
make zip          # dist/release/quota-pilot_<version>_<target>.zip
make release-check # check that plugin ID, version, and repository links agree
make load-test    # load the zip into the official CPA; TARGET must match this machine
make demo         # CPA + plugin + synthetic accounts and traffic on :18318 (management key: demo-management-key)
cd web && pnpm test                          # dashboard unit tests
cd web && pnpm a11y                          # axe WCAG 2.1 AA audit of every page against make demo
python3 tests/docker_persistence.py <lib.so> # official Docker image persistence test
```

- Build and test targets take `TARGET`: `linux_amd64` (default), `linux_arm64`, `darwin_amd64`, `darwin_arm64`, or `windows_amd64`. Linux and Windows builds run in a pinned Docker image; macOS builds need a macOS host. `CPA_VERSION` selects the CPA release the host tests download (default 8.1.36); checksums are verified.
- The host test uses the Codex model `gpt-6.3-astra`. If the catalog of the tested CPA version does not include it, select another one with `CPA_TEST_CODEX_MODEL`.
- All integration tests use synthetic credentials and local TLS fixtures with networking disabled; they never contact real providers. `make demo` and the dashboard screenshots (`cd web && node scripts/screenshots.mjs`) use the same fixtures.
- Start the front-end dev server with `VITE_MANAGEMENT_KEY=demo-management-key pnpm dev`. It runs on another address than CPA and cannot read CPA's sign-in, so the variable supplies the key. Production builds ignore it.
- Dashboard texts are keyed by their English source text. The Chinese translations are in `web/src/locales/zh-CN.ts`, those of the setting descriptions in `internal/config/zh-CN.json`. Tests fail when a translation is missing; the dashboard then shows the English text.
- Design: [spec](docs/spec/quota-session-scheduler.md), [architecture](docs/architecture.md), [ADRs](docs/adr), [glossary](GLOSSARY.md).

### macOS

GitHub's macOS runners are slow and often not available, so pushes and releases do not build for macOS. You can build the plugin on GitHub when you need it:

1. Fork this repository and enable workflows on the fork's Actions page.
2. Select "CI", then "Run workflow", and choose a branch or a version tag.
3. When the run has finished, download `plugin-darwin_arm64` (Apple silicon) or `plugin-darwin_amd64` (Intel) from its artifacts.

Or run `make build zip TARGET=darwin_arm64` (or `darwin_amd64`) on a Mac with that architecture; the file is written to `dist/release/`.

Stock Go on macOS amd64 keeps each thread's current goroutine in one fixed thread-local slot, slot 6, which every Go runtime in a process shares. CPA is itself a Go program, so a plugin built with stock Go crashes it at startup (`fatal error: addspecial on invalid pointer`). Linux, Windows, and Apple silicon give each runtime its own slot.

The `darwin_amd64` library is built with Go 1.26.12 plus [`scripts/go-tls-slot.patch`](scripts/go-tls-slot.patch), which moves the plugin's runtime to slot 11 (also reserved by Apple, otherwise unused). The toolchain is built from checksum-verified upstream source, and the build fails if any goroutine access in the library still uses slot 6.

## Release

Each release contains `checksums.txt` and one `quota-pilot_<version>_<os>_<arch>.zip` per target, holding the plugin, `LICENSE`, and `THIRD_PARTY_NOTICES.md`. Releases have no macOS files; see [macOS](#macos).

1. Set the version in `internal/plugin/runtime.go` and `web/package.json`, and add a `## <version> (YYYY-MM-DD)` section to `CHANGELOG.md`. Check with `make release-check TAG=v<version>`, then merge to `main`.
2. Push the tag `v<version>`. CI builds and tests the Linux and Windows targets, attests build provenance, and creates a draft release. Its notes come from the `CHANGELOG.md` section.
3. Review the draft and publish it.

## Third-party notices

Binary releases link the CLIProxyAPI plugin SDK (MIT), `gopkg.in/yaml.v3` (MIT and Apache-2.0), React (MIT, in the embedded dashboard), and the Go standard library (BSD-3-Clause; patched on `darwin_amd64`). Windows builds also statically link parts of the MinGW-w64 runtime. See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
