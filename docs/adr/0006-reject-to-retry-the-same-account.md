# 6. Reject a pick to retry the same account

Date: 2026-12-23. Status: accepted.

CPA excludes an account from the current selection round after one failed attempt
and asks the scheduler again at once, so a short network fault moved a request to
another account and lost its prompt cache. A scheduler cannot choose an account
that is not offered, but it can reject the pick. That ends the round, and CPA's
`request-retry` starts another one that offers every account again.

The plugin rejects only when all of this holds: active mode, the failed account is
the request's first one, CPA reported a network error for that attempt, the attempt
took at most 10 s, and `network_retries` is not used up. CPA starts another round
only for errors it treats as retryable. Rejecting after a 401 or 529, or more often
than `request-retry`, fails the request.

Consequences:

- Requests carry no ID across picks. The plugin identifies them by a hash of their
  headers, kept in memory for at most 30 s.
- The failure report arrives asynchronously. A pick waits up to 250 ms for it and
  moves on without a retry if it does not come.
- CPA does not tell plugins its `request-retry`. The settings page compares the two
  values. The router also lowers the number of retries when CPA leaves two
  rejections in a row unanswered, for 30 minutes or until settings are saved.
- Retries of one request count as one failure towards pausing the account.

Rejected: `max-retry-credentials: 1` in CPA. It retries the same account without
plugin changes, but also ends requests on errors that CPA does not retry in another
round (401, 404, 529), which now move to another account.
