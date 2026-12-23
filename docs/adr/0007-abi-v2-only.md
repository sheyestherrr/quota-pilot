# 7. ABI v2 only

Date: 2026-12-23. Status: accepted. Supersedes ADR 0005.

CPA v8.1.30 added plugin ABI v2: protobuf metadata with separate byte segments
instead of one JSON document with base64 bodies. The plugin now exports only
`cliproxy_plugin_init_v2` and builds against the v8.1.36 SDK (schema 16).

Intercepting requests, which ID mapping needs, passes every request and response
body through the plugin. Under ABI 1 that would encode bodies of up to 20 MB as
base64 inside JSON, and the plugin capped a call at 16 MB.

Consequences:

- CPA v8.1.29 and older, including v7, do not load the plugin. CPA reports that the
  ABI 1 entry point is missing or that the schema is not supported.
- Calls are typed. `Runtime.Handle` decodes requests through a `Request` interface,
  so tests can use JSON in place of the binary encoding.
- The SDK's `native` package owns the C boundary; the plugin has no C code.
- The SDK requires Go 1.26.10 or later.

Rejected: exporting both entry points. CPA picks v2 when it is present, so the ABI 1
path would only run on hosts that nobody here uses or tests.
