---
title: Remove teams, noticeboard events and resources
summary: Circuit keeps one database per copy of an app; an organisation that needs separate records runs a separate copy for each group.
status: accepted
date: 2026-12-15
decided-by: The owner, on 14 and 15 December 2026, with the removal plan approved on 15 December 2026
lastmod: 2026-12-15
---

The owner decided on 14 December 2026 to remove the team concept from
Backbar, and on 15 December 2026 approved the removal plan, which takes
noticeboard events and their resources with it and completes the removal
before the release candidate. Machine and Interlock removed their halves
first: Machine no longer sets `GATEWAY_SENDS_TEAM`, and Interlock no longer
signs a `team` or `tenant` claim.

Circuit removes package `teams`, package `teamstore`, both team storage
layouts (a team column on each table, and one SQLite file for each team),
the `teams`, `team`, `baseline` and `scope` keys in `app.yaml`, the team
route binding, the team claim, the team lifecycle listener, kitmutate's
team arm and the snippet's team marker. It also removes package `events`
and the `events` and `resources` keys. An app keeps one database.

Each removed key and setting is refused at start with a message that says
what has been removed and what to do instead: run a separate copy of the app
for each group that needs its own records, or, for events, send an ordinary
HTTP POST to an address read from a setting. The router still deletes any
`Remote-Team` or `Remote-Tenant` header on every route, so an app never
reads a forged one.

Access levels, per-record ownership, assignment, role checks, parent checks,
signed-identity verification, the word filter and the capture transport keep
their behaviour. Assignment, which ran only in team files, now runs in the
app's one database. The `kit_jobs.tenant` column stays in the schema and is
never written, so that the previous release survives a rollback.

The tests that proved one team cannot read another's records are deleted,
because no such boundary exists. Every other access test is kept on a fixture
with one database.
