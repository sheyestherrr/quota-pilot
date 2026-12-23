# Compatibility matrix

What has actually been run against the plugin, and how. The linux/amd64 rows were run on 2026-12-23 with version 2.1.0. "Pass" means the named test passed end to end. Everything else is marked as not run, with a reason.

All integration tests use synthetic credentials and local TLS fixtures that stand in for `api.anthropic.com` and `chatgpt.com`. Networking is disabled where the platform allows. No test contacts a real provider or spends real quota.

## CLIProxyAPI host

The plugin needs CPA v8.1.30 or later, the first release with plugin ABI v2 and schema 16. Only v8.1.36 has been tested. `kpatdev-quota-router` up to 1.1.1 uses ABI 1 and also runs on v7.3.15 and older v8 releases.

| CPA release | Platform | Test | Result |
|---|---|---|---|
| v8.1.36 (official release binary) | linux/amd64 | host scenario of `make host-test`, same isolation and memory limit, library built on the host | Pass |
| v8.1.36 (official release binary) | linux/amd64 | `make load-test` | Pass |
| v8.1.36 (official Docker image `eceasy/cli-proxy-api:v8.1.36`) | linux/amd64 | `tests/docker_persistence.py` | Pass |
| v8.1.36 | linux/amd64 | loaded together with the released `kpatdev-quota-router` 1.1.1: shadow above active, both directions of the switch without a CPA restart, bindings kept per plugin (run by hand with 2.0.0) | Pass |
| v8.1.36 behind CPAMP 1.14.14 (official Docker image) | linux/amd64 | in Chromium: opening from CPAMP's menu with and without "Remember credential", entering the key once, switching pages, reloading, saving settings (run by hand) | Pass |
| v8.1.36, its v0 configuration endpoints blocked in the browser | linux/amd64 | saving through `/v8/management/config`, including the removal of an account alias (run by hand) | Pass |
| v8.1.36 | windows/amd64 | `make load-test` | Pass in CI |
| v8.1.36 | darwin/arm64, darwin/amd64 | `make load-test`, `make host-test` on macOS | Pass in CI with 2.1.0; runs only when CI is started by hand |
| CPA Home dispatch (`home.enabled`) | — | — | Not supported: the host bypasses plugin schedulers |

`host-test` scenario steps (official binary, plugin loaded from `plugins.dir`):
- Claude and Codex accounts are discovered and their quota is polled.
- Shadow mode, then active mode.
- A session stays on its account when the ranking changes; a new session goes to the new first-ranked account.
- A 429 with exhausted-window headers rebinds the session.
- A connection closed without a response is retried on the same account.
- A 503 fails over for one request and keeps the binding; the account is used again after recovery.
- A Claude Code subagent inherits its parent session's account.
- ID mapping is off by default. When it is on, the client receives other tool IDs, and the upstream gets its own IDs back in the next turn, also after a CPA restart and for streaming requests. The upstream sees other session, subagent, prompt, and request IDs, and the client no header that names the request or the organization. Failover, rebinding, retries, and subagent inheritance work as without mapping. The dashboard lists these IDs under their session, and the export contains none.
- Bindings survive a CPA restart.
- Streaming requests work.
- Settings are changed through CPA's `PATCH …/config` and the plugin reloads them.
- Dashboard assets are served, management routes require authentication, and no secrets appear in any response.
- Disabling the plugin returns routing to CPA.

`docker_persistence.py` covers routing and affinity, `docker restart`, and container removal and recreation with the state directory in the `plugins` bind mount. It also checks that the state file contains no secrets.

## Plugin ABI

| Check | Platform | Result |
|---|---|---|
| `make native-test`: loads the release `.so` through the SDK's ABI v2 client, which CPA also uses. Covers registration, capabilities, TLS quota reads, shadow/active routing, reset rollover, exhaustion, manual refresh, 500 picks, quiesce and resume, and close. | linux/amd64 | Pass |
| same | linux/arm64 | Runs in CI; not yet run for this branch |

## Builds

| Target | Built | Notes |
|---|---|---|
| linux_amd64 | yes (`file`: ELF x86-64) | host Go 1.26.12; the pinned `golang:1.26.12-bookworm` image runs in CI |
| linux_arm64 | CI | pinned image |
| darwin_arm64 | CI, by hand | Go 1.26.12; not part of releases |
| darwin_amd64 | CI, by hand | not part of releases; patched Go toolchain (TSD slot 11), checked by `otool` |
| windows_amd64 | CI | MinGW-w64 10.0.0-3 in the pinned image |

The dashboard bundle (`web/` → `internal/mgmt/dist`) builds reproducibly: rebuilding from the lockfile produces byte-identical assets, and CI fails if the committed bundle is stale.

## Unit and component tests

| Suite | Result |
|---|---|
| `go test -race ./...` | Pass. Covers session extraction parity with CPA's `ExtractSessionInfo`, quota parsers and assessment, router policies, affinity, failover and rebind, persistence (atomic writes, corruption quarantine, lock), telemetry, ID mapping (NIST samples, restoring, malformed bodies, failures), management routes, a no-secrets check across every route and the state file, and concurrency. |
| `cd web && pnpm test` (Vitest) | Pass: 73 tests (formatting, durations, reasons, quota meter, retries, sign-in, translations) |

## Clients

Session identity follows CPA's header precedence, and a unit test compares it with CPA's own extractor.

| Client | Headers used | Tested with |
|---|---|---|
| Claude Code | `X-Claude-Code-Session-Id`, `X-Claude-Code-Agent-Id`, `X-Claude-Code-Parent-Agent-Id` | synthetic requests in `host-test`, unit tests |
| Codex CLI | `Session-Id`, `Thread-Id`, `X-Codex-Turn-Metadata`, `X-Codex-Parent-Thread-Id`, `X-Openai-Subagent` | synthetic requests in `host-test`, unit tests |
| Generic clients | `X-Session-ID`, `X-Conversation-Id`, `X-Thread-Id`, … | unit tests |

Real Claude Code and Codex CLI binaries were not run against the proxy in this work.

## Dashboard

| Browser | Viewports | Themes | Result |
|---|---|---|---|
| Chromium (Playwright 1.64) | 1440×960, 390×844 (mobile emulation) | dark, light | all six pages render with no console errors (`web/scripts/screenshots.mjs`) |
| Chromium (Playwright 1.64) + axe-core | 1440×960, 390×844 | dark, light | no WCAG 2.1 A/AA violations on any page (`pnpm a11y`, also run in CI) |

All rows and controls are reachable by keyboard and show a visible focus ring. Scrollable tables are focusable regions. Screen-reader labels are set for icon-only controls.

Other browsers were not tested. The bundle targets current evergreen browsers and needs no polyfills.
