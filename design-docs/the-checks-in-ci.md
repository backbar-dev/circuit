---
title: The checks in CI
summary: What kitlint and kitgate check before an app's image is published, the rest of the shared workflow, and how a kit release keeps every app on the current rules.
weight: 5
lastmod: 2026-12-06
---

## The shared workflow

Every app made from the template runs one shared CI workflow, which lives in
the kit's repository. An app calls it from its own workflow, pinned to an
exact commit of the kit. Publishing waits for Checks, Container and every
enabled browser, standalone and brand parity check. A skipped check blocks
publishing unless the caller explicitly disabled it. Explicitly disabled
optional jobs do not block verification or promotion.

| Job | What it checks | When it runs |
|---|---|---|
| Checks | Formatting, Go's own checks, the tests with the race detector, a static analyser, a check for known vulnerabilities in the app's dependencies, kitlint across the whole repository, and a search of the history for committed secrets | Every push and pull request |
| Container | Builds the image, compares `/app -data-definition` with `deploy/data.json` when present, confirms that it holds no development stand-in and does not run as root, runs it locked down, sends forged identity headers to every guarded page, confirms that an app with a guarded page does not start without `BACKBAR_PROXY_ADDRESS`, and then runs kitgate | Every push and pull request |
| Publish | Any `provisional: HARD:` line blocks publishing. Otherwise `publish` pushes only the `sha-<commit>` tag with a software bill of materials, both data labels and the declaration label when available. | Pushes to the default branch only |

The app owns its definition. The container job asks the built binary for
it in a temporary directory without a network connection. The publish job
sets `org.vps-app-kit.declaration` from `deploy/declaration.json`. If the
file is absent, the job omits the label and verification rejects any
nonempty inherited value. The job hashes the exact bytes of `deploy/data.json`
with SHA-256 and stores the result in `run.backbar.data` with the `sha256:`
prefix. `run.backbar.data-changes` contains only migrations with declared
targets. An empty list (`[]`) means a
definition exists with no declared changes. If `deploy/data.json` is
absent, the job sets both data labels to empty, overriding inherited values.

With read-only package access, `verify-image` reads the exact published
digest for each platform. The image revision must match the build commit.
It compares the declaration and data labels with the checked-in files.
If `deploy/data.json` exists, it also compares each platform's
`/app -data-definition` output with that file byte for byte. Duplicate
platforms, oversized label sets or any failed comparison stop the workflow
and leave `main` unchanged.

Promotions run one at a time with a ten-minute limit per job. For public repositories `promote` first
attests the verified digest. Then it compares the candidate commit with
the revision of the current `main` image. For a first image or an older
image with no revision label, it uses the default branch head. A stale
candidate leaves `main` unchanged and skips Renovate. If the comparison
fails or the histories diverge, the job fails. After moving `main`,
the job confirms its digest before any Renovate request.
A failed request only produces a warning.

## kitlint

kitlint checks an app for the mistakes that the kit cannot prevent by
construction. Each finding fails the run.

| Rule | What kitlint refuses |
|---|---|
| Network clients | Any way of making a connection outside the kit's outbound client, such as Go's default client, a new client or transport, a raw network or TLS connection, a reverse proxy, or remote procedure calls |
| Cookies | Reading or writing a cookie with Go's own calls, or touching the cookie headers directly, anywhere outside the kit |
| Programs | Running another program, or loading code while the app runs |
| Escaping | Marking text as safe so that the page template skips escaping it |
| Markup | Inline event handlers, style attributes, style blocks, script without the response's random value, scripts or styles loaded from another site, and the htmx and Alpine features that run or insert unescaped content |

The cookie rule exists so that every cookie an app keeps goes through the
device package, which signs it and sets its protections, as [Pages, forms and
cookies](pages-forms-and-cookies.md) describes. kitlint ignores test files,
which run only in CI and need their own clients to drive the app from outside.

Run across the whole repository, kitlint adds the checks below.

| Area | What kitlint requires |
|---|---|
| Manifest | A valid `app.yaml`, and a declaration there for every third-party library the app requires directly |
| Kit version | The kit itself, unreplaced, at a version no older than the workflow's minimum |
| Container | The server's container rules on every service: a non-root user, every capability dropped and none added back, no privilege escalation, a read-only file system, memory and process limits and a health check. No service may publish a port, join the host's network or turn off a protection, and the app's networks come from the server repository. |
| Settings | An example settings file in which every secret is left blank or as a placeholder, and no development sign-in setting anywhere in the deployment |
| Design docs | The docs site's contract: a front page with its required fields, a title on every page, links only to pages that exist, and nothing shaped like a secret setting's name or an internal identifier |
| Vendored scripts | Each vendored script listed with its exact version and fingerprint, downloaded again and compared with the published copy |
| Schema history | No edit to, or deletion of, a schema change that has already been merged |
| Generated files | The Caddy snippet, connections page and declaration identical to a fresh generation |
| Dockerfile | Base images pinned by digest, and no build with the development flag |
| Workflows | Every action pinned to an exact commit, a declared permissions block, and none of the triggers that run untrusted code with secrets |
| Privacy | For an app holding personal or health information, a privacy page in its design docs and a public privacy page in the app |

An app that holds health information, and has not recorded that the
health-information safeguards are in place on its server, receives a warning
on every run and shows a banner. The warning never fails the run.

kitlint also warns about records within a page, and these warnings never fail
the run either. It warns about SQL that reaches a table declared under
`records` without a grant or scope for that table, about a
call to `Unrestricted` inside a function, whose reason the records page would
miss, about a migration that adds an owner-like column, such as one named
`created_by` or ending in `_email`, to a table that is not declared, about an
app that declares records without an access matrix, and about a records page
that differs from a fresh generation.

kitlint judges each SQL statement by the table it reaches. A statement is
covered when its function takes a grant or a scope, or takes a condition for
that same table from `Where`, `WhereAs`, `Owner` or `Record`. The scope of an
`Unrestricted` variable covers a statement that only reads its table, never
one that adds or changes a record. A call about another table, or a mention
of `ownership.ErrNotFound`, covers nothing.

## The mutation run

An app that declares records runs a second shared workflow weekly and on each
release. It runs the app's tests once for each declared table, with the kit's
checks on that table switched off, and each run must fail the access matrix.
A run that passes means the matrix would not notice if the app forgot its
checks on that table, and the workflow fails. With the `ops` input, the
workflow also switches off each operation on each table in turn: showing one
record, a list or an export, a change or a deletion, adding a record, and the
role a mode names. [Records within a page](records-within-a-page.md)
describes the matrix.

One further run switches off the check on the signed identity's signature,
so that the app accepts a token anyone signed. An app whose matrix runs with
signed identity sends every admitted request again with a forged signature,
so the run must fail. An app whose matrix runs on the headers alone never
reaches the check, and the run reports it as unused.

A run is not counted as missed when the checks were reached but switching
them off let nobody reach a record they would have refused. That happens
when a page's route already guards it with the role the table's modes name,
so the router refuses everyone before the checks are reached. The run
reports such a check as guarded and passes, because there is nothing for the
matrix to catch.

A child table's list read through `VisibleUnder`, under one parent record
whose grant came from `Check`, holds the parent's key in its own condition.
When switching off a check on the child would have widened the list over the
whole table but not under that parent, the parent's check is what confines
the list. The run reports the check as guarded by parent and passes, but only
when the run that switches off the parent's own check is caught. Otherwise
the run is missed, and the message names the parent's run. A list built from
`Visible` with the app's own `AND request_id = ?` proves nothing about the
parent, so it is reported as missed.

An app can also ask its ordinary CI to run the mutation on a pull request
that changes the access rules, by passing `mutation-on-access-changes: true`
to the shared workflow. A change to `app.yaml`, to the access matrix, to
anything under `internal/store/`, or to a Go line that names package
`ownership` or package `access` then runs it, and a matrix too weak to notice
a missing check fails the pull request rather than the next weekly run.

## kitcompat

The app author keeps numbered migrations immutable, generates a readable
`deploy/data.json` definition from the app's schema, allowed values and
migrations, and maintains `internal/store/release_data_test.go` with
`TestReleaseData` for representative existing records and state changes.
Update the fixture when the business meaning of existing records changes.
Equal fingerprints cover only the generated definition. Test changed JSON
or text formats, undeclared values, tables created later and any second
database file with representative old data.

For intentional data changes, put `-- destroys-data: <reason>` in the new
migration and add a separate `-- changes-data: table.column` line for each
target. Use names from before the migration. Use `table.*` to remove rows
or a populated table, or to change primary keys. Record the same reason and
migration name in the decisions log. A `provisional: HARD:` entry blocks
publication until confirmed. Leave merged files unchanged and name new
ones to sort after the last merged file.

The checks do not infer table renames. Removing a populated `orders` table needs
`-- changes-data: orders.*` even if another table has identical keys.
An empty table that disappears loses no rows. If `testkit.Migrations`
cannot generate rows, provide a seed or declare the intended removal.
Only the rehearsal sees the real contents.

If a merged `UPDATE` fails the stronger value checks on upgrade, keep the
SQL unchanged and verify the result on representative old records. Set or
advance `testkit.MigrationOptions.From` once to the first new migration.
Keep that boundary fixed.

`kitcompat` rejects a new reason without a target. When migrations are added
to an existing migration folder, it runs the previous app's own suite with
the candidate migrations and decision log, keeping the previous app's
original tests and fixtures.

For an existing store with a data definition or fixture in either version,
a Go test overlay supplies the candidate `TestReleaseData` scenario for
four opens of one disposable database. The previous release seeds it, the
candidate updates it, the previous release reads and writes it, and the
candidate reopens it. The scenario must compile on both releases and pass
every step. The runner checks the opening version's allowed values when its
definition supplies them. This also runs when SQL is unchanged or the
candidate removes both artifacts. The candidate still needs a scenario as
long as the trial applies. A first installation with no prior migrations,
definition or fixture has no rollback trial.

To retire data, ship its replacement while the previous version can still
read and write what it needs. Move readers and writers to the replacement
before removing the old data in a later release. Exercise seed and rollback
writes at each stage, including code-only stages. Keep the definition and
scenario from the first release so the next candidate can rehearse against it.

The local Go tests provide build and CI evidence.

## kitgate

kitgate tests an app's access rules through the real sign-in chain rather
than by reading the code. It starts the production Caddy with the gateway's
guard snippets, the published gateway image and the app's own image. It
renders the app's generated snippet with the scaffold's route renderer, as a
server would, so a snippet the server would refuse fails here first.

Before anything starts, kitgate compares the level each route declares with
the app's access matrix. Each row of the matrix names the route its action
requests, and kitgate fails a route whose level refuses someone the matrix
allows, or admits someone the matrix refuses when a narrower level would do.
The rest of kitgate proves that the gateway enforces each declared level, so
this comparison is what catches a level declared for the wrong role.

An administrator then signs in, sets up an authenticator with the gateway's
setup code, and gives each role the app uses to its own test person, as the
gateway's admin pages do on a server. kitgate signs in as
the holder of each role, as a signed-in person with no role in the app, and
as nobody, each time reading the one-time code from the gateway's log. Where
the app has pages open to a network or a card, kitgate also sends requests
through a stand-in for the organisation's network and signs in with a
break-glass card.

Each person requests every page, and each page must admit exactly the people
its level names. kitgate also confirms that the refusals come from the gateway
itself, and that every guarded page refuses forged identity headers, altered
spellings of its path, and that every page which accepts writes refuses one
sent from another site. The altered
spellings include a change of case, a doubled slash, dot segments, a trailing
slash and percent-encoded characters, which are the usual ways to slip past a
guard that matches paths too literally.

The gateway in kitgate signs every identity it sends, and the app runs with
the signed identity check in enforce mode, so every admitted request also
proves that the app accepts the real gateway's tokens. As on a server, the
app shares a proxy network with Caddy alone, Caddy has a fixed address on it,
and the app is given that address as `BACKBAR_PROXY_ADDRESS`. kitgate then
goes round Caddy's routes, straight to the app's container from Caddy's
address, and confirms that the app refuses forged identity headers with no
token, a token issued for another app, a forged signature, a key the server
does not publish and an expired token. It also sends one token made with the
published key, which the app must admit, so that the refusals are known to
be the app's own. The same token sent from any other container on the proxy
network is refused, because the app believes identity headers only from its
proxy's address. An app on a kit older than
the check is tested on its headers alone, and kitgate says so.

## Which version of the checks runs

The workflow, not the app, decides which kitlint and kitgate run. The
workflow names one release of the tools, which every step runs, and the
oldest kit an app may build with. An app therefore cannot choose a weaker or
forked checker, and an app that pins an older kit than the minimum fails until
it updates.

The kit follows semantic versioning. Apps take patch releases automatically,
and a person merges each minor or major release. Each release raises the
tools' version in the workflow, and raises the minimum only when every app
must move. The kit's release guard checks each release tag against the tools'
version that the workflow names, and a mismatch turns the tag's run red, so
the next patch release corrects it. Every change to the kit is
reviewed before it merges. A release is a GitHub release on a GitHub-signed
squash-merge commit, cut with `gh release create`, so no maintainer's own
key is needed; the README's "Cutting a release" gives the steps.
