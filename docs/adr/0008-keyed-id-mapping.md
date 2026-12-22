# 8. Map protocol IDs with keyed encryption

Date: 2026-12-23. Status: accepted.

With `id_mapping` on, clients and upstreams see different tool, message, and
container IDs. A mapped ID has the prefix, length, and alphabet of the original.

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
upstream both use the Anthropic Messages format. Identity fields (`metadata.user_id`,
session headers) stay CPA's business: it replaces the device and account per credential
after this plugin has run.

Rejected: a table of random IDs in SQLite or bbolt. It must be written before each new
ID is used, and an expired or lost row breaks the conversation it belongs to.
