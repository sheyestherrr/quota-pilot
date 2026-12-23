# 8. Map protocol IDs with keyed encryption

Date: 2026-12-23. Status: accepted. Widened in 2.1.0 to the IDs that identify the client.

With `id_mapping` on, clients and upstreams see different IDs, so that neither side's
records can be matched with the other's, and accounts cannot be linked by a shared ID.
A mapped ID has the prefix, length, and alphabet of the original.

IDs are encrypted on their way upstream and decrypted on their way to the client,
with format-preserving mode FF1 (NIST SP 800-38G) and AES-256. When the upstream
returns `ccc`, the client gets `ddd = decrypt(ccc)`; when the client sends `ddd` back
in the next turn, the upstream gets `encrypt(ddd) = ccc`. The key is a random file in
the state directory, `idmap.key`.

Exact restoration matters: models with preserved thinking check that earlier messages
are unchanged and may answer 400 otherwise.

Consequences:

- There is no mapping table, so nothing expires, grows, or has to be written per
  request. Recent results are cached in memory only to save time.
- Turning the mapping on or off, changing `id_mapping_per_account`, losing the key, or
  renaming an auth file changes the IDs of running conversations. Users should start
  new ones. An existing key file is never replaced, even if it is invalid.
- FF1 keeps the alphabet but not every property of an ID. Encryption repeats until
  the result has the same prefix, smallest alphabet, and UUID range as the input;
  otherwise the inverse would use other parameters.
- Bodies shorter than 8 characters and IDs with unusual characters stay unchanged.

The mapping edits byte ranges instead of re-encoding JSON, so everything except the IDs
reaches the upstream as the client sent it. It covers conversations whose client and
upstream both use the Anthropic Messages format.

IDs that the client issues (session, subagent, device, account, prompt, client request)
are mapped too, in `metadata.user_id`, request headers, and the billing line. At first
they were left to CPA, but CPA replaces only the device and account, and only for OAuth
accounts. It forwards the session of native Claude Code, and everything for API keys.

- These IDs share one kind, because the header, the metadata, and the parent fields name
  the same session, and CPA compares them. UUIDs keep their version and variant digits;
  CPA recognizes native Claude Code by these formats and rewrites the requests of other
  clients.
- CPA's usage records then name the session as the upstream got it. The plugin remembers
  which client session that is for 24 hours; otherwise results would not reach their
  session.

Response headers that name the request or the account at the provider are removed, not
mapped. By default CPA keeps upstream headers to itself, but it always forwards those that
a plugin changed, so mapping them would expose more than before.

IDs inside conversation text, tool input, and tool output stay as they are. The model
copies them into commands and paths, so a mapping would have to rewrite streamed tool
input as well, and thinking blocks are signed.

Rejected: a table of random IDs in SQLite or bbolt. It must be written before each new
ID is used, and an expired or lost row breaks the conversation it belongs to.
