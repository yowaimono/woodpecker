# Team activity in this fork

The Team page counts merged GitHub pull requests and commits on each selected repository's default branch. Its scope is configured for the whole server in **Admin settings → Team activity**, or through **Configure repositories** on the Team page when signed in as an administrator.

Select up to eight active GitHub repositories, then save. New installations and upgrades begin with an empty selection; activating another CI repository does not automatically include it in Team statistics. An empty selection disables collection. Members only receive the intersection of this list and their active repositories with push or admin permission on their own forge. Selecting a repository never grants additional access.

## Incremental collection

The first visit to an included repository collects up to 90 days of activity. Subsequent visits reuse the saved records for the 7, 30 and 90 day views. Changing the view, timezone or bot filter does not start a new historical scan.

After 15 minutes, a visit updates each repository from separate commit and pull request watermarks. **Update activity** bypasses that interval, while preserving the incremental watermarks. A 24-hour overlap and stable event IDs prevent duplicate counts and accommodate delayed visibility. Repeated records update their metadata. Commit requests use `since`/`until`; pull requests are read in descending update time until the previous cutoff is reached.

Each endpoint has a fixed scan window and a budget of 20 pages per update. An unfinished scan saves its continuation page; it resumes on the next update without advancing that endpoint's watermark. Provider errors and timeouts preserve the previous snapshot and mark coverage incomplete. Three repositories can update concurrently, with a 12-second budget per repository and a 45-second request deadline. The page keeps existing results visible during refresh and reports the last complete synchronization time.

Sanitized events and watermarks are stored in `team_activity_cache` in the existing Woodpecker database. The normal server schema sync creates this table on upgrade. The admin repository list remains in server configuration. Cached events are pruned to the rolling 90-day window when refreshed. Tokens and private author emails are not saved in the activity cache. Collection uses the requesting member's refreshed OAuth token; authorization and the configured scope are evaluated on every request, including cache hits. A repository rename, provider change or default-branch change starts a fresh snapshot for that source.

## Boundaries

The collector runs when the page is visited or explicitly refreshed; it is not an independent scheduler. The overlap does not guarantee detection of arbitrary backdated commits or rewritten Git history outside its window. An interrupted or limited scan remains visibly incomplete until a later update finishes it. Repository selection controls the Team page, not CI triggers, agent routing or repository permissions.
