# 9. Settle quota locally for exclusive accounts

Date: 2026-12-31. Status: accepted.

The plugin polled every account at least once an hour and around each reset, even
when the account had no traffic for days. Such an account sent nothing but quota
queries. Longer intervals alone do not help: `max_age` makes the data stale, and a
passed reset time needs a poll as confirmation.

If an account is used only through this CPA, its quota changes in two ways: a
request uses it, and response headers report that, or a window resets at a time
that is already known. `exclusive_accounts` lets the operator declare this. The
plugin then

- treats a window as unused one minute after its reset time;
- keeps data current until a successful request uses a window that its response
  headers do not report;
- polls only for what it cannot know: a new account, a rejected credential, or such
  an unreported window, at most once per `poll_interval`.

This is the only exception to the rule that a passed reset time is not a reset. It
is off by default, because the plugin cannot tell whether an account is also used
elsewhere.

Consequences:

- Settling happens when the snapshot is read. The stored snapshot keeps what the
  provider reported, so turning the setting off restores the old behaviour.
- A wrong assumption costs one failed attempt: the 429's headers replace the data.
- Early resets and plan changes on an exhausted account need a manual refresh.
- Claude's weekly limits reset [at a fixed time each week](https://support.claude.com/en/articles/11647753-how-do-usage-and-length-limits-work),
  so their next reset is computed. Without it, an idle account would rank last although
  its quota may expire first (added in 2.1.3).
- For other windows, the next reset time is unknown until the first request after a
  reset. Claude's five-hour window starts with that request. The rule for Codex has
  not been confirmed.
- CPA still refreshes the tokens of idle accounts. Plugins do not control that.

Rejected: polling idle accounts at a low rate as a safety net. It keeps the pattern
this setting is meant to remove, and a manual refresh covers the same cases.
