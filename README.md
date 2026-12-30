# vps-app-kit

vps-app-kit is Circuit, the component of Backbar that holds the behaviour that
apps share. Backbar is a platform that lets small organisations run small, secure and inexpensive apps built largely with AI help;
[How it fits together](https://github.com/backbar-dev/machine/blob/main/design-docs/how-it-fits-together.md) describes the whole platform.

Circuit is the shared Go module behind every app made from Gas, which is
[vps-app-template](https://github.com/backbar-dev/gas). The kit
holds the parts that must behave identically in every app on Backbar: how
an app reads the sign-in gateway's identity, how each route declares who may
reach it, the security headers, SQLite, outbound connections and webhooks.

An app depends on the kit through one line in `go.mod`, and Renovate proposes
each new release. Authors do not edit the kit; a change here reaches every app
at its next update.

In a new Gas app, edit `backbar.yaml` at the repository root.
The `app.yaml` examples in this manual describe the older format.
Keep only one of these files at the repository root.

## Contents

| Section | What it covers |
|---|---|
| [Packages](#packages) | Each package and command, with what it does |
| [Access levels](#access-levels) | The levels a route can declare, and the Caddy guard for each |
| [Using it](#using-it) | A first router, step by step |
| [Portability](#portability) | Running the kit without the platform |
| [Signed identity](#signed-identity) | The gateway's signed assertion, enforcement, key rotation and testing |
| [Health, readiness and shutdown](#health-readiness-and-shutdown) and [Lifecycle](#lifecycle) | The probes, the five stages and draining |
| [Recurring work](#recurring-work) | Schedules that survive downtime, and what a missed run becomes |
| [Work that must run in one place](#work-that-must-run-in-one-place), [Background work](#background-work) and [Email through the job queue](#email-through-the-job-queue) | Leases, the job queue and mail |
| [Shown inside the Front desk](#shown-inside-the-front-desk) | Framing an app |
| [Records within a page](#records-within-a-page) | Declaring tables, records added for someone else, assigned work and the access matrix |
| [Refusing listed words in forms](#refusing-listed-words-in-forms) | The optional word filter and the `WORD_FILTER` setting |
| [Device cookies](#device-cookies) | The one place an app may set a cookie |
| [Migrations that keep existing rows](#migrations-that-keep-existing-rows) and [Checking a data change](#checking-a-data-change) | Structural migration checks and the private previous-version rehearsal |
| [Upgrading from v0.28](#upgrading-from-v028), [Upgrading from v0.14](#upgrading-from-v014) and the earlier "Upgrading from" sections that follow it | Steps for each release that needs a change in an app |
| [CI for apps](#ci-for-apps) and [Upgrading the app CI workflow](#upgrading-the-app-ci-workflow) | The reusable workflow and the checks required to publish |
| [Versions](#versions) | Semantic versioning and cutting a release |

The explanatory pages are in [design-docs](design-docs/_index.md).
The [feature register guide](register/README.md) explains how to search existing
capabilities and freeze the source commits for a reproducible run.

[Why this stack](design-docs/why-this-stack.md) explains why apps are
written in Go with SQLite, htmx and HTML rendered on the server, and when an
app should be built some other way.

## Packages

| Package | What it does |
|---|---|
| `gateway` | Reads `Remote-Email`, `Remote-User` and `Remote-Roles` into an `Identity`. Refuses a repeated or malformed header. Verifies the gateway's signed identity assertion, `Remote-Assertion`, against the published keys. The dev stand-in exists only in binaries built with `-tags dev`. |
| `access` | The five access levels a route can have, each matching one Caddy guard. |
| `router` | Registers routes with their levels, enforces each level in the app as well as in Caddy, deletes identity headers on public and webhook routes, caps the requests answered at once with a fast 503 beyond it, and generates the app's `.caddy` snippet from the route list. |
| `secure` | Content Security Policy with a per-response nonce and no `unsafe-eval` or `unsafe-inline`, the other security headers, the same-origin check on writes, body limits and `no-store` on signed-in pages. `ClientAddr` gives the visitor's address behind Caddy, and `Limiter` with `AddrKey` limits a public form by it. |
| `assets` | Content-hashed static URLs (`{{asset "app.css"}}`) served with a year's cache, and `no-cache` for any other URL. |
| `serve` | JSON logs to stdout, a request log with no personal data, the `/readyz` readiness probe, the `X-Release` header, graceful shutdown and the `-healthcheck` probe. |
| `release` | Names the build the app is running, from `RELEASE_ID`, a link-time flag or the git commit. |
| `lifecycle` | Tracks the app from starting through ready, active and draining to stopped, and starts background work only once the app is active. |
| `sqlitex` | Opens SQLite with WAL (confirmed, or it refuses to open), `synchronous=FULL` and foreign keys on an engine no older than 3.51.3, reports how long queries waited for the connection, how often a transaction was retried, the longest and slow transactions, the statements run and the WAL's size (`Counters`, `LogEvery`), runs numbered migrations and refuses an edited one, reports whether every migration has run, checks integrity, and writes a local snapshot with `VACUUM INTO`. Machine takes its own consistent copy for the server backup. Every transaction begins `IMMEDIATE`, so a check and a write inside one transaction cannot be split, even by a second container on the same file; `RetryBusy` runs a transaction again when that container held the lock past the busy timeout. |
| `seed` | Builds deterministic synthetic data for performance tests: a `Plan` gives each record's owner, time and text from its index alone, skewed so that a few owners hold most records; `ViaStore` seeds through the app's own store up to 10,000 records, `Bulk` writes larger sets and `Verify` reads a sample back through the store, and `Checksum` proves two datasets are the same. `seed.As(ctx, identity)` makes a context act as a verified person, for an offline seeding command (an app's `cmd/seed`). It exists only in a binary built with `-tags kitseed` (`go run -tags kitseed ./cmd/seed`) or `-tags kittest`, so a build without them cannot refer to it, and `kitlint` refuses the tag in a Dockerfile, a build input or beside `GOFLAGS`, and a call outside `cmd/seed` or a test file, and the server itself refuses to serve (`serve.RunWith`) when the binary carries `kittest` or `kitseed`, or `dev` on anything but a loopback address. A command that must act as a person in production, such as an admin tool or a back-fill, is deliberately not offered. |
| `egress` | The only HTTP client an app uses for outside services. Reaches only the hosts in `app.yaml`, over HTTPS on port 443, and never an internal address other than the server's egress proxy (`VPS_EGRESS_PROXY`). |
| `wallclock` | Loads the app's time zone from the embedded zone database, reads a date and time a person typed as an instant and refuses a time the clocks skip or repeat unless the app chooses one, gives a day's start and end (23 or 25 hours when the clocks change), and writes UTC stamps that sort as text and UTC times for calendar files. |
| `webhook` | Verifies signed deliveries (Standard Webhooks and GitHub), refuses stale and replayed ones, and rate-limits refusals. |
| `lease` | Lets one process at a time run work that must not run twice, such as a scheduled job, when two versions of the app share one database during a deploy. |
| `schedule` | Recurring work that survives downtime: each occurrence is written to the app's database with a stable key, a stated rule (`coalesce`, `all` or `skip`) decides what a missed run becomes, runs never overlap unless asked, and a restore from an older backup runs an occurrence once. Built on `jobs`, `lease` and `wallclock`. |
| `jobs` | A small job queue in the app's SQLite database, and the default way to do work outside a request: a fixed number of workers, retries with a growing delay, recovery of jobs a crash left running, and idempotency keys. |
| `mail` | Sends plain-text email through SES over SMTP with STARTTLS, to a demonstration's capture listener, or prints it to the log in development, chosen with `FromEnv`; `NewQueue` sends through the job queue. Refuses line breaks in any header. |
| `device` | Keeps a small, signed value in a cookie on the visitor's device, for an app that must tell devices apart when nobody is signed in. It is the only way an app reads or writes a cookie, and it can read an older itsdangerous cookie once so that a device keeps its identity when an app moves from Python. |
| `provisional` | Finds the decisions an unattended build marked `provisional:` for the author to confirm, and the hard-to-undo ones marked `provisional: HARD:`. kitlint and the declaration read them with it. |
| `backbar/declaration` | Backbar's one offline validator for `backbar.yaml`, version 1, and `backbar-decisions.yaml`, the files Machine's `spec/backbar-yaml/v1/` defines. `Check(declaration, decisions)` validates an app built for Backbar from its `backbar.yaml` alone, and a copy, including a third-party product, from `backbar.yaml` and its decisions file together; `CheckCopy` judges a copy as Machine does with the files alone: it refuses a copy with no decisions file, and checks the copy's name when given it. `CheckFile` validates `backbar.yaml` of any kind on its own, and `CheckDecisions` a decisions file. Each returns a `Report` whose verdict is accepted, refused, or needs the server, for a copy whose content raises a question only the server can answer, such as its data class or the copies that frame it. The schemas are Machine's, vendored byte for byte at one commit and checked by sha256 (`spec/machine.lock`), and the rules are Machine's `backbarlib.py`, ported with Machine's wording. The tests require the verdict on every one of Machine's examples to equal the verdict the example declares, and require Circuit to refuse every mutant of those examples that Machine's own checks refuse (`testdata/differential.json.gz`). `scripts/vendor-machine-spec.sh <commit>` vendors a later Machine commit and rebuilds that corpus in a copy of the repository, and installs them only when every verdict agrees. The CLI and the apps call this package and keep no copy of the schema or the rules. |
| `backbar` | Circuit's runtime loader for the app's `backbar.yaml`. `Parse` validates the file with `backbar/declaration`, then refuses a third-party product, which is valid but which Circuit cannot run, and a `circuit` key that breaks Circuit's own schema, `backbar/circuit.schema.json`, which holds `records` and `libraries`. The port, the health check, a data folder's backup and the memory ceiling are optional, and `(*File).Manifest` gives the declaration as a `manifest.Manifest`, taking the copy's name as its subdomain and 8080 as its port when the file leaves them out, so an app with `backbar.yaml` needs no `app.yaml`. |
| `manifest` | Reads and validates `app.yaml` (an app with no website says `site: false`), and generates the app's connections page for its design docs. |
| `ownership` | Decides which records a person may read or change within a page, from the tables declared under `records` in `app.yaml`. `Check` gives a `Grant` for one record, `Visible` a `Scope` for a list, and `Unrestricted` reaches everyone's records for a published reason. |
| `testkit` | Tests an app against its access matrix, `design-docs/access-matrix.md`, as six kinds of reader, and adds the tampering cases to every action. `testkit.Migrations` checks structural retention through each migration; it does not decide whether rewritten values keep their business meaning. An app's tests are run with `go test -tags kittest ./...`: only a build with that tag lets testkit act as a verified person, and without it a test that asks for one stops with a message that says so. |
| `declaration` | Builds the app's declaration from `app.yaml` and the route list: its data class, outside services, roles, card roles and pages, members groups and open paths, and any hard-to-undo decision still marked `provisional: HARD:` (`hard_unconfirmed`, written as `[]` when none waits, and as `null`, which a server refuses, when `Build` runs outside the app's root; `BuildIn` names the root). `make generate` writes it to `deploy/declaration.json`, and the publish job adds it to the image as the label `org.vps-app-kit.declaration`, which a server reads without running the image. |
| `wordfilter` | An optional check that refuses a submitted form when any text field holds a word from a short built-in list. An app switches it on with `WORD_FILTER=on`; with the setting absent it does nothing. |
| `cmd/circuit` | `circuit routes` prints the routes the app registers (from its `-routes` table) as `backbar.yaml`'s `roles` and `routes` keys, in A3's form, and `circuit routes -check` lists every difference from the file and fails. A role whose routes the app registers with `access.CardRole` is written with `card: true`, `card` is never written in `readers`, and a webhook must be registered on an exact path. `-check` proves that the routes the kit's router registers agree with the file, and nothing about a handler that `cmd/server` puts in front of the router or beside it. `kitlint` stops the usual ways of doing that, and the obvious deliberate ones: in `cmd/server`, every server must be given the router itself, and an `http.ServeMux`, the default mux and `net/http`'s wrapping handlers are refused, and `net/http` may not be dot-imported anywhere. `kitlint` is not a sandbox, and code written to evade it can still do so. The proxy enforces `backbar.yaml`'s routes whatever the app serves, so a handler the router does not know about can be reached only by the people the route around it admits. The app CI runs the check whenever the app has a `backbar.yaml`. In a test, `backbar.CheckRouter(rt, f)` makes the same comparison. A route is written as an address or a folder: a `{name}` segment, or a final slash, makes it the folder of the literal segments before it, so `/notes/{id}/edit` becomes `/notes/**`. Two registrations that become one folder and method with different rules would need a wildcard, so they are refused, and the message names the folder to register the stricter routes under instead, such as `/admin/requests/`. A route for `access.CardRole` must admit cards in the file. The router's own `GET /healthz` need not be declared, and if the file declares it, it is for `public`. |
| `cmd/kitlint` | The checker the CI workflow runs on an app: no network clients and no cookies outside the kit, no PRAGMA, SQLite schema table or database clock in the app's SQL, no markup that breaks the CSP, and (`kitlint all`) the rest of the repository. |
| `cmd/kitcompat` | Locally runs the previous release's tests against current migrations and, when a data definition or fixture is present, checks a populated-data round trip and allowed values. |
| `cmd/kitgate` | Compares the level each route declares with the access matrix's Route column, then tests the app's access rules through the production Caddy and the published gateway, signing in for real as several kinds of person, with the gateway signing every identity and the app checking it. |
| `cmd/kitmutate` | Proves that the access matrix would catch a missing ownership check, by running the app's tests with the checks on each declared table switched off in turn, and with the assertion's signature check switched off. The tables are those of the root `app.yaml` and of every nested `app.yaml` that a package of the app embeds or reads, such as a second store's; a run on a nested declaration names its file, and every run also tests that declaration's packages. |

## Access levels

| Level | Caddy guard | Admits |
|---|---|---|
| `access.Public(reason)` | `strip_public` | Anyone; the app receives no identity |
| `access.Webhook(reason)` | `strip_public` | A delivery with a valid signature; no identity |
| `access.Role(name)` | `import role "<app>" "<name>"` | A signed-in person who holds the role in the app; any of the app's roles satisfies `user` |
| `access.UserOrNetwork()` | `import role "<app>" "user"` | Whoever `Role("user")` admits, and also a request with no address: one admitted by a network that holds the app's user role, or a break-glass card holding the user role |
| `access.CardRole(name)` | `import role "<app>" "<name>"` | A break-glass card holding the card role or the user role, anyone holding any of the app's ordinary roles, and a network that holds the user role |

Every app has the `user` role and needs it on at least one route. Any other
role is declared under `roles` in `app.yaml`, with the label the gateway's
admin pages show. Those pages decide who holds each role: a domain group such
as everyone at one organisation, a list, named people, a break-glass card or
guests. A handler asks about the person with `id.HasRole("admin")`.

A role given to a network admits a request with nobody signed in. Caddy
passes such a request, but `access.Role` refuses it in the app, because a
handler that keys data by the person's address would otherwise act for nobody.
`access.UserOrNetwork()` admits it. Use that level only on routes whose
handlers work without an address: there `id.Named()` may be false, and a
handler that needs to tell one device from another keeps a `device` cookie.
A network holds only the user role, so no other role has a network variant.

A break-glass card's session reaches the app as a card, not a person. The
gateway sends `Remote-User` as `card:` and the card's number, with
`Remote-Email` empty (Machine's spec, A3). `id.IsCard()` is true, `id.Card` is
the card's number, there is no address, and the card holds exactly one role.
The card's label stays at the gateway. Never store the number as though it
were an address. `access.Role` refuses every card, because its handlers may key
data by the address.

A card holds either the user role, which opens the pages registered with
`access.UserOrNetwork()`, or a card role. A card role is declared under
`roles` in `app.yaml` with `card: true`, and the pages it opens are
registered with `access.CardRole("emergency")`. The gateway gives a card role
only to cards, and the generated snippet marks it with
`# scaffold-card-roles:`. A card role is the lowest tier: its pages also
admit everyone holding an ordinary role in the app and the organisation's network,
so a card with a card role reaches exactly those pages and nothing else.

```yaml
roles:
  - name: emergency
    label: Emergency card
    card: true
```

Each card lands on one page, chosen when the card is made on the gateway's
admin pages from the pages the app lists under `card_pages`. Each must be a
GET route whose level opens it to a card, `access.UserOrNetwork()` or
`access.CardRole(...)`; the generator refuses any other, and writes the list
as `# scaffold-card-pages:`.

```yaml
card_pages:
  - path: /
    label: Handbook home page
```

An app's `cmd/server` passes `Card: r.Card` with each role it gives
`router.Site`, and the card pages as `router.Site.CardPages`.

A path has one level whatever the method, because Caddy matches on the path
alone. The router panics at start-up on a route with no level, two levels on
one path, or two routes that Caddy could not tell apart. The generated
snippet answers any path the app did not register with 404, to holders of the
user role only, so nothing undeclared reaches the app.

## Using it

### Run a first server

To try Circuit on its own, put this `main.go` in an empty directory.
The server listens only on this computer and shows a public greeting.

```go
package main

import (
	"fmt"
	"log"
	"net/http"

	"github.com/backbar-dev/circuit/access"
	"github.com/backbar-dev/circuit/router"
	"github.com/backbar-dev/circuit/serve"
)

func main() {
	const addr = "127.0.0.1:8080"
	rt := router.New(router.Options{PublicOrigin: "http://" + addr})
	rt.HandleFunc("GET /{$}", access.Public("local greeting"), func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "Hello from Circuit.")
	})
	if err := serve.Run(serve.Logger(), addr, rt); err != nil {
		log.Fatal(err)
	}
}
```

In that directory, use Go 1.26 or later to create the module, fetch its
dependencies and start the server.

```sh
go mod init example.org/hello
go mod tidy
go run .
```

Open [the home page](http://127.0.0.1:8080/) and look for
`Hello from Circuit.` Press Ctrl+C in the terminal to stop the server.

### Routes in a Backbar app

[Gas](https://github.com/backbar-dev/gas) already connects the router to
the app's settings and handlers. The `app.Manifest()` function in `app.go`
reads the embedded `backbar.yaml`. The server in `cmd/server/main.go` uses
the manifest (`m` below) and the routes to generate the deployment files.

```go
rt := router.New(router.Options{PublicOrigin: cfg.PublicURL, Deny: pages.Deny})
rt.Handle("GET /static/", access.Public("stylesheets, scripts and images"), static.Handler())
rt.HandleFunc("GET /{$}", access.Public("landing page"), h.home)
rt.HandleFunc("GET /records/", access.Role("user"), h.records)
rt.HandleFunc("POST /admin/settings", access.Role("admin"), h.saveSettings)

snippet, err := rt.Caddy(router.Site{Name: "myapp", Host: m.SiteHost(), Label: m.Title,
	Roles: []router.RoleDecl{{Name: "admin", Label: "Administrator"}}})

// Or use the same manifest for the Caddy site and the declaration.
snippet, err = rt.Caddy(declaration.Site(m))
d, err := declaration.Build(m, rt)
b, err := d.JSON() // deploy/declaration.json, one line
```

### An app with no website

This example uses the older `app.yaml` format. The app runs scheduled or
background work and receives no requests. The manifest declares
`site: false` and leaves out `subdomain` and `port`.

```yaml
name: nightly
title: Nightly digest
site: false
data_class: personal
```

An app that leaves `site` out, or writes `site: true`, is unchanged: it needs a
`subdomain`, and its `port` defaults to 8080. With `site: false` the manifest
refuses `subdomain`, `port`, `webhooks`, `roles`, `card_pages`, `members` and `records`,
because nobody can reach the app to use them, and `SiteHost` returns `""`.
`declaration.Build` accepts a nil router, or one that holds only `/healthz`,
and refuses any other route. It writes the same fields as for any app, with
every list empty, so Machine reads the declaration without a new schema, and
Machine's route renderer needs no `.caddy` file for the app. The container's
healthcheck has no address to call, so the app needs one that reads a file or
the database instead.

## Portability

Nothing in the kit needs the platform at run time. The kit reads who is
signed in from three request headers, `Remote-Email`, `Remote-User` and
`Remote-Roles`, so any sign-in proxy that sets them can stand in for the
gateway. The proxy in front must delete the copies a client sends and must be
the only way to reach the app. With `GATEWAY_ASSERTION=off`, the default, the
app does not look for the gateway's signature. The template's standalone
profile runs an app this way behind Caddy and Authelia, with Authelia's groups
as the app's roles. Its guide,
[docs/STANDALONE.md](https://github.com/backbar-dev/gas/blob/main/docs/STANDALONE.md),
sets out what the app keeps and what it gives up, and the template's CI checks
the profile on every change.

## Signed identity

The gateway signs every identity it sends. Beside the `Remote-*` headers,
Caddy passes the app `Remote-Assertion`, a token that lasts 60 seconds, signed
with Ed25519, whose claims repeat the headers for one app. The headers alone
are trustworthy only while Caddy is the sole way into the container. An app
that checks the assertion refuses a forged identity even from a request that
reached it some other way, because only the gateway holds the signing key.

On every gated request the router checks that the request carries exactly one
assertion, signed by a key in the published key set and naming that key. The
assertion must be issued for this app, inside its lifetime with 30 seconds'
allowance for clock difference, and its `sub` and `roles` claims must equal
`Remote-User` and `Remote-Roles` byte for byte. The signed `reader` claim,
never a header, decides `Remote-Email`: for a person it must equal `sub`, and
for a card or a network it must be empty. A card's `sub` must be `card:` and
its number, and only a card's may be. The assertion may last at
most five minutes from its issue, and the gateway's last 60 seconds. An assertion issued for
another app is refused, so a token captured from one app cannot be replayed
against another. Once the assertion verifies, `id.Reader` says whether the
gateway admitted a person, a network or a card.

The app names itself to the router with `App`, the `name` in `app.yaml`, which
is the audience the gateway signs:

```go
rt := router.New(router.Options{PublicOrigin: cfg.PublicURL, App: m.Name, Log: log, Deny: pages.Deny})
```

Two settings in the app's `.env` decide the rest.

| Setting | Values | Default |
|---|---|---|
| `GATEWAY_ASSERTION` | `off`, `warn` or `enforce` | `off` |
| `GATEWAY_SIGNING_KEYS_FILE` | The path of the mounted key set | `/etc/vps-auth/signing-keys.pub` |
| `GATEWAY_ASSERTION_ISSUER` | The gateway's origin, such as `https://auth.example.org`; when set, an assertion from any other issuer is refused | Unset, which accepts any issuer whose key the file lists |

In `off` the app behaves as it did before the assertion existed. In `warn` it
checks every assertion, logs each failure, and still admits the request on its
headers. The log line names the path and the reason, never the token or the
person, and each reason is logged at most once a minute with a count of the
others. Failures held back by that limit are logged when the app shuts down. In `enforce` it refuses with 401 every gated request whose assertion
is missing or fails any check. An app in `warn` or `enforce` refuses to start
without `App`, and an app in `enforce` refuses to start when the key set does
not load or lists no key.

A server with two gateways, each for its own domain, sets
`GATEWAY_ASSERTION_ISSUER` on each app to the gateway that guards it, so that
an assertion from the other gateway is refused even when both key sets are
mounted.

The key set refuses a key that is not a canonical Ed25519 point or that has
small order, since anyone can sign for such a key. The app warns at start-up
when the file can be changed by anyone but its owner.

The key set is the gateway's `signing-keys.pub` in the server repo, one
`kid x` line per key, and the platform provides it to the app. Once the app
passes `App`, its generated snippet carries the line
`# scaffold-signed-identity -- …`, and the server's route renderer mounts the
key set of the gateway that guards the app, read-only, at
`/etc/vps-auth/signing-keys.pub`. The renderer refuses to render while that
gateway has no `signing-keys.pub`, so the gateway's key must be generated
before such an app is added. The app's compose file mounts nothing itself, and
`kitlint all` warns if it does. The marker follows `App` rather than
`GATEWAY_ASSERTION`, because the snippet is generated without the server's
settings and one committed snippet serves every server, whatever mode each
sets; the mount does nothing while a server leaves the app `off`.

### Moving a server to enforce

The default stays `off` in this release, and the template will move to
`warn` and then to `enforce` once real servers have run `warn` cleanly. Each
server moves in three steps.

1. Confirm that the gateway signs. Its start-up log says which key it signs
   with and that `signing-keys.pub` lists it. If the gateway says it sends no
   `Remote-Assertion`, generate its key first, as the gateway's README
   describes.
2. Set `GATEWAY_ASSERTION=warn` in the app's settings and deploy. The
   platform already mounts the key set.
   The app's start-up log reads `signed identity: warn` with the number of
   keys it loaded.
3. Watch the app's log for `signed identity: a gated request would be refused
   in enforce mode`. Once a week of ordinary use has passed without one, set
   `GATEWAY_ASSERTION=enforce` and deploy.

If a warning names a missing assertion, the gateway is not signing or Caddy is
not passing the header; check the gateway's start-up log and the guard
snippets' version. If it names an unknown key, the app's copy of the key set
is older than the gateway's key. If it names headers that differ, report it,
because the gateway never sends headers that differ from what it signs.

### Rotating the gateway's key

The app accepts every key the file lists, and reads the file again when it
changes, at most every five seconds, or within a second when an assertion
names a key it does not know. A rotation therefore needs no restart of any
app.

1. Generate the next key and add its line to `signing-keys.pub` beside the
   current one. Deploy, so every app accepts both.
2. Move the gateway to the next key and deploy.
3. Remove the old line once the gateway has signed with the new key for a few
   minutes, and deploy.

If the file stops parsing or is deleted, the app keeps the keys it already
loaded, so it stays up, but it logs an error at each attempt to read the file
again and `/readyz` answers unready until the file loads. A deploy with a
broken file therefore fails its readiness check. A key removed from the file
is refused only once the file parses again, so check that the deploy that
removes a key finished cleanly before relying on the removal.

### Claims added later

The assertion's identity claims are bound to their headers through one table
in `gateway/assertion.go`. A claim the assertion does not carry binds its
header to empty. The verifier ignores claims it does not know, `uid`
among them, and the `team` and `tenant` claims of the releases that had
teams. The router deletes any `Remote-Team` or `Remote-Tenant` header on
every route, so that no handler reads one.

### Testing with signed identity

`testkit.SignedIdentity(t, m.Name)` makes a throwaway key, sets
`GATEWAY_ASSERTION=enforce` for the rest of the test, and returns a signer.
Call it before the app builds its router and pass the signer to `testkit.Run`
as `Options.Signer`. Every request in the matrix then carries a valid
assertion, and testkit sends each admitted request again five ways, each of
which must be refused with 401: with no assertion, with a forged signature,
with an assertion for another app, with an expired one, and with headers that
differ from it.

### When the app is busy

The router answers at most 32 requests at once. A request beyond that waits
in a queue of 64 for up to half a second, and if no slot comes free it is
answered 503 at once, with `Retry-After: 2` and no caching. A burst therefore
slows nobody already being served, and the app never takes on more work than
its memory allows. `GET /healthz` is never held back, so the container's
health check stays green under load. Webhook deliveries are held back like
any other request, because the sender retries a delivery answered 503.

Set `MaxInFlight`, `MaxQueue`, `QueueWait` and `RetryAfter` in
`router.Options` to change the limits; 0 keeps each default, and a negative
`MaxInFlight` switches the limit off. `rt.Load()` returns the counts in
flight, waiting and turned away, and nothing about any request.

The busy answer names the app, so set `AppName` to the title in `app.yaml`:
"Recipe box has more requests than it can answer at the moment. Please try
again in a few seconds." Without a name it reads "This app". The router
writes the sentence as plain text unless `Busy` is set, in which case the
app's own page shows it, as `Deny` shows a refusal. The answer stays a 503
with `Retry-After` and `no-store` whatever the page writes. The page is drawn
for every request turned away, so it must not touch the database.

The defaults are a judgement for an app with one CPU and 256 MiB. The
platform's 512 MB benchmark will set the final figures.

## Health, readiness and shutdown

`/healthz` answers whenever the process is alive, and the container's
healthcheck uses it. `/readyz` answers 200 only when the app can serve now,
and a deploy waits for it before sending traffic to a new container. The
server answers `/readyz` itself, before the router, so no access level stands
in its way and the router's load shedding never holds it back. The generated
Caddy snippet forwards it only if the app registers a route that covers it,
such as `/`. Either probe's body is only `ok`, `ready` or `not ready`; the
reason the app is not ready goes to the log, once, when readiness changes.

Pass the app's own checks to `serve.RunWith` as `Ready`: the database
answers, `sqlitex.Applied` finds every migration has run, required settings
are present and the start-up checks passed. Each check has two seconds.

### Opening a signed-in page before the app is ready

An app can pass every check above while its pages behind sign-in answer 500.
Name one signed-in page, and the app is not ready until that page has opened.
Add the line after the database check and before `lc.Started()`, where `rt` is
the app's router with every route registered:

```go
lc.Check("signed-in page", rt.ReadyPage("/notes"))
```

Choose a page that most people open, that writes nothing and that needs no
outside service. The app opens the page inside its own process, as a made-up
reader who holds the role the page needs. The page must answer 2xx within two
seconds. A redirect, a refusal or a 404 means that the page did not open, so
name the page itself and not an address that leads to it. The log says why the
app is not ready. After a failure the app waits five seconds before it opens
the page again, and once the page has opened it is not checked again.

The made-up reader has no records of their own, and a database opened with
`sqlitex` refuses every write that uses the request's context. Always pass
`r.Context()` to the store, because a write made without it is kept. The
page must not use a `*sql.Conn` that the app keeps from one request to the
next, and must not set `PRAGMA query_only` itself. The check does not cover
the gateway's headers and signature, or any handler that the app wraps around
the router.

Every response, public pages included, carries the build's release ID in
`X-Release`. The header is there for the deploy's smoke test, which confirms
through Caddy which version answered. The value is only a commit or a tag of
the app. Set it when the image is built:

```sh
go build -ldflags "-X github.com/backbar-dev/circuit/release.ID=$(git rev-parse --short=12 HEAD)" ./cmd/server
```

During normal shutdown, `/readyz` turns unready first and
`OnDrain` runs. The server keeps answering for `DrainDelay` (one second), then
closes its listener and gives requests already running until
`ShutdownTimeout` (eight seconds) to finish. Docker waits ten seconds before
it kills a container, so raise `stop_grace_period` in the compose file before
raising either.

## Lifecycle

In normal operation an app moves through five stages, from starting to
ready, active, draining and stopped. Call `Started` after the startup checks
pass. The first request other than a probe activates the app, or it activates
after 30 seconds if nobody visits. Only then does work registered with
`OnActive` start. During draining, readiness fails and background work is
told to stop.

```go
lc := lifecycle.New(lifecycle.Options{Log: log})
lc.Check("database", db.PingContext)
lc.OnActive("reminders", reminders.Run)
// migrations and start-up checks, then:
lc.Started()
serve.RunWith(ctx, serve.Options{Addr: addr, Handler: lc.Track(rt), Log: log,
	Ready: lc.Ready, OnDrain: lc.Drain, AfterShutdown: lc.Wait})
```

Two versions can both be active for a few seconds while the old one drains,
so work that must run in one place at a time also takes the singleton lease.

### Private checks

Machine sets `BACKBAR_PRIVATE_CHECK=1` to rehearse an update. Leave it
unset, empty or set to `0` for normal startup. Any other value is an error.
Prepare storage and register readiness checks as usual. `serve.RunWith`
requires `serve.Options.Ready` and serves only `GET /readyz` during the
check. The app stays ready without activating, even after 30 seconds.

During a private check, `Scheduler.Plan` returns immediately without
planning. The `Run` methods on `jobs.Queue`, `schedule.Scheduler` and
`lease.Lease` wait for cancellation. `sqlitex.SnapshotEvery` also waits
for cancellation without writing a snapshot.

Start background work inside `OnActive`. Private shutdown skips `OnDrain`
and `AfterShutdown`. If you start workers directly, give them the same
cancellable context you pass to `serve.RunWith`. Cancel it when
`RunWith` returns, before waiting for those workers to stop.

## Recurring work

A `time.Ticker` under a lease forgets every run that falls due while the box
is down or a deploy replaces the container. The `schedule` package keeps a
record instead. Each time a schedule falls due is an occurrence, named by the
schedule and the instant it fell due in UTC (`digest@2026-12-01T15:30:00Z`).
A planner writes each occurrence to the table `sched_run` and enqueues its job
under that name in one transaction, then moves the schedule's watermark
forward in the same transaction. The watermark and the occurrences live in the
app's own database, so a restore from backup moves them back together with the
data. Each occurrence is an ordinary `jobs` job, so retries, shutdown
handling and the rule that an old release never claims a new release's job
are the queue's own.

```go
sc, err := schedule.New(ctx, db, q, log) // q is the app's jobs.Queue
daily, _ := schedule.NewDaily("02:30", "Australia/Melbourne")
err = sc.Add(schedule.Spec{
	Name:    "digest",
	Rule:    daily, // or schedule.Every{Interval: 15 * time.Minute}
	Handler: func(ctx context.Context, r schedule.Run) error {
		// r.Key is the same on every attempt of this occurrence.
		return sendDigest(ctx, r.Due, r.Key)
	},
})
l, _ := lease.New(ctx, db, "scheduler", lease.Options{Log: log})
lc.OnActive("jobs", q.Run)
lc.OnActive("scheduler", sc.Leased(l))
```

Declare every schedule with `Add` before the queue starts. The names
`sched_state` and `sched_run` are part of the package's contract, and the
package creates them itself.

| Situation | What happens |
|---|---|
| First start of a schedule | Nothing is owed for the time before it existed. |
| Down at the due time, `Missed: schedule.Coalesce` (the default) | The newest missed occurrence within `MaxCatchUp` (36 hours by default, at most 14 days) runs once, however long the outage. The older ones are recorded as `skipped: coalesced`, and any beyond `MaxCatchUp` as `skipped: stale`, each as one summary row that says how many occurrences it stands for. |
| `Missed: schedule.All` | Every missed occurrence within `MaxCatchUp` runs, oldest first. It defaults to `Overlap: schedule.OverlapQueue`, and refuses `OverlapSkip`, which would run only the oldest. |
| `Missed: schedule.Skip` | An occurrence runs only if it is planned within a minute of its due time. |
| Clocks go forward past a daily time (02:30 in Melbourne, first Sunday of October) | The occurrence is due when the clock would have read that time, which is 03:30, half an hour after the gap that ends at 03:00. The day still has one occurrence and it never runs early. |
| Clocks go back over a daily time (02:30, first Sunday of April) | The occurrence is due at the first 02:30 only. |
| `Every` | Instants are multiples of the interval from the Unix epoch, so a restart does not shift them and daylight saving does not touch them. |
| An occurrence falls due while the last one is unfinished | `OverlapSkip` (the default) records it as `skipped: overlap`; `OverlapQueue` lets it wait its turn. |
| The handler returns an error | The job retries with a growing delay up to `Attempts` (3 by default), then is `failed`, with the first 300 characters of the error kept. Never put a secret in an error. |
| A stop or deploy in the middle of a run | The run goes back to the queue without using an attempt, and the next process runs it as attempt 1. |
| Restore from an older backup | Occurrences after the backup are owed again and the missed rule applies, so a three-day-old backup runs the newest one once. |
| The clock steps back | Nothing runs twice, because each occurrence has one row that refuses a second. A step back of more than an hour also moves the watermark back (as below), and keeps the row of every occurrence that has started or finished. |
| The clock jumps forward and is corrected | The jump counts as downtime, so the missed rule applies. When the watermark is more than an hour ahead of the clock, the planner moves it back to the last occurrence recorded at or before now and logs an error, so the schedule does not go quiet until the real time catches up. It drops the rows, and the queued jobs, of occurrences planned ahead of the clock that have not started, so each is planned again when its real time comes. An occurrence that ran under the wrong clock counts as having run, and runs no second time. |
| The queue ends a job without calling the handler (a permanent failure, or a worker killed during the final attempt) | The planner reconciles the occurrence with its job in `kit_jobs` on every pass, so it is recorded as failed and later occurrences are not skipped as overlaps. |

A handler may run twice after a crash, and a restore can repeat work done
after the backup was taken. Send `Run.Key` as the idempotency key of any
outside call, and make any write to the database a replace keyed by `Run.Due`.
Finished occurrences are kept for 90 days (`Scheduler.Keep`), and always the newest ten. `Status`
reports each schedule's watermark, next due instant and recent occurrences
from the database alone, so another process can print it.

`Every` must be at least a minute, `MaxCatchUp` at most 14 days, and a `Daily` needs a zone (use `NewDaily`); `Add` refuses the rest.

`Missed: schedule.All` with an occurrence every minute, after the longest `MaxCatchUp` of 14 days, enqueues about 20,000 jobs in one transaction. Keep `All` for rules that fall due a few times a day, or shorten `MaxCatchUp`.

A schedule is code, not configuration, so it is not part of `app.yaml` and the
declaration does not list it.

## Work that must run in one place

During a blue/green deploy the old and new containers share the database
file for a few seconds. A scheduled job that must not run twice takes the
lease first:

```go
l, err := lease.New(ctx, db, "nightly-digest", lease.Options{Log: log})
// digest.Run runs only once the app is active, and only while this
// process holds the lease.
lc.OnActive("nightly-digest", func(ctx context.Context) error { return l.Run(ctx, digest.Run) })
```

The holder renews the lease every ten seconds, and it lasts thirty. A clean
stop releases it, so the next holder starts within ten seconds; a crashed
holder's work resumes elsewhere once the lease has expired. A job that writes
calls `l.Check(ctx, tx)` inside the same transaction as its write, so a
holder that stalled past expiry fails to write rather than writing alongside
the new holder.

## Background work

Work that need not finish inside the request, such as sending an email or
calling a slow outside service, goes on the job queue. Enqueue the job in
the same transaction as the write that calls for it, so the job exists
exactly when the write does:

```go
q, err := jobs.New(ctx, db, jobs.Options{Log: log})
q.Handle("welcome-email", h.sendWelcome)
// in a handler, inside the transaction that saves the record:
q.EnqueueTx(ctx, tx, "welcome-email", []byte(strconv.FormatInt(id, 10)), jobs.Key("welcome:"+strconv.FormatInt(id, 10)))
// at start-up: the workers run once the app is active, and stop when it drains
lc.OnActive("jobs", q.Run)
```

One worker runs by default. A handler that returns an error runs again
after 10 seconds, then 20, doubling to at most an hour, until five attempts
are used; the job is then marked failed and kept for seven days. If the
process dies mid-job, the job runs again once its one-minute lock lapses,
so every handler must be safe to run twice. A job interrupted by a shutdown
goes back to the queue without using an attempt. A worker claims only the
kinds it has a handler for, so the old and new containers of a deploy can
both run workers against one database.

The payload and any error text are stored in the database. Keep the payload
to identifiers, never a person's details or a secret.

## Email through the job queue

`mail.FromEnv(log)` chooses the transport from the server's settings:
`MAIL_TRANSPORT=ses` (`SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`,
`SMTP_PASSWORD`), `MAIL_TRANSPORT=capture` (`MAIL_CAPTURE_ADDR`,
`MAIL_CAPTURE_DOMAIN`) or `MAIL_TRANSPORT=log`. Unset, it is `ses` when
`SMTP_HOST` is set and `log` otherwise; it refuses an unknown value, capture
settings without `MAIL_TRANSPORT=capture`, and settings the transport would
refuse. An app that builds `mail.SMTP` itself is unchanged.

`mail.NewQueue(queue, sender)` registers the `kit.mail` job and returns a
`Mailer`. `Mailer.Send(ctx, msg)`, or `Mailer.SendTx(ctx, tx, msg)` to queue
it in the same transaction as the write that calls for it, checks the message in the request
(including the capture transport's rules) and enqueues it, so the request
never waits on the mail server. A temporary failure is retried; a 5xx reply or a refusal is not
(`jobs.Permanent`). The job is `jobs.Ephemeral`: once it is done or failed
its payload is emptied (with SQLite's secure delete for that statement),
and every error it records or logs is only its class.

The capture transport (`mail.Capture`) is for a demonstration whose inbox
is a capture listener on an internal Docker network. It sends plain SMTP
with no STARTTLS and no credential, and refuses before connecting: an
address that is not a single service name or a private IP; a domain not
under `.invalid`, `.test`, `.example` or `.localhost`, other than exactly
`example.com`, `example.net` or `example.org`; any address not
exactly at that domain in plain ASCII; more than one recipient; at
`demo.example.invalid`, a recipient that is not a persona's address
(`first.last.suffix`); and a message over 64 KiB. A 250 to the message's data counts as delivered, whatever
happens to the closing QUIT.

## Shown inside the Front desk

`frame.FromEnv(opts.PublicOrigin, opts.App)` reads three optional settings,
and the app passes the result as `router.Options.Frame`. With none set,
nothing changes.

- `FRAME_ANCESTOR` is the one origin that may frame the app, such as
  `https://frontdesk.example.org`: lower case, no path, not the app's own
  origin, and on the app's own registrable domain. The CSP's
  `frame-ancestors` then names it. `cfg.Tag(ctx)` gives the layout's
  `<head>` an inline script, carrying the response's nonce, that tells the
  parent frame the page's path, query and title by `postMessage` to that
  origin only, and listens for nothing. A top-level visit (a GET the browser
  marks as a document navigation) is sent with 303 to
  `<origin>/<app>/<path>?<query>`, so a shared link opens beside the visit's
  column; framed loads, other methods, requests without Sec-Fetch headers,
  health probes, webhooks, paths over 400 characters, queries over 1024 and
  paths `path.Clean` would change are served as they are. The query and
  title reach the desk's address bar, so no page may put a secret in a
  query string.
- `BUILT_URL` is the "How this was built" page; `cfg.BuiltURL()` gives it
  to the layout, which owns the link's words.

- `DEMO_SWITCH_URL` is the demonstration's switch page: absolute https (http
  only for `localhost`), with no credentials and no fragment.
  `cfg.SwitchLink(id)` gives the layout's header one link to it, "Switch to
  administrator" with `?as=admin` for a signed-in person who lacks the
  administrator role (`cfg.AdminRole`, set from `DEMO_SWITCH_ADMIN_ROLE` or by the app; default `admin`) and "Switch to member" with `?as=member` for one who holds it.
  Unset, the link is empty.

A value that breaks a rule stops the app at start-up.

## The signed-identity mode in the healthcheck

The `-healthcheck` mode prints one line to stdout,
`gateway-assertion=<off|warn|enforce>`, the mode of the router that serves
the app, which the server reports in the `X-Gateway-Assertion` header on
`/healthz` and `/readyz`. Docker keeps the line in the container's health
log, where Monitor's collector reads it. An app has one router; two serving
at once with different modes would report whichever served last.

## Records within a page

An access level decides who may open a page. Within the page, a person should
reach only the records the app means them to reach. Declare each table that
holds people's records under `records` in `app.yaml`, with who may read and
who may change its records:

```yaml
records:
  - table: drafts
    label: Drafts
    owner: author_email     # the column holding the owner's address
    read: private
    change: private
  - table: cases
    label: Cases
    owner: created_by
    read: managed:admin     # the owner, and every holder of the admin role
    change: managed:admin
  - table: notes
    label: Shared notes
    read: public            # everyone who may open the page
    change: public
    reason: Everyone who uses the app shares the notes
```

The four rules are `private`, `managed:<role>`, `role:<role>` and `public`.
`owner` may be left out only when neither rule is `private` or `managed`. A
record shared with a group is a role that the gateway's administrator gives to
that group.

When some records are shared one at a time, such as a recipe its author has
shared or a suggestion a moderator has published, name the column that marks
them in `read_flag`. A record whose column holds 1 may be read by everyone
who may open the page, whatever `read` says. The change rule is unaffected, so
a shared recipe stays the author's to change, and the reason is published on
the records page:

```yaml
  - table: recipes
    label: Recipes
    owner: author_email
    read: private
    change: private
    read_flag: shared       # 1 shares the record; 0, NULL or anything else does not
    reason: A recipe its author has shared is open to everyone who uses the app
```

`Check` with `ownership.Read` and `Visible` include the flagged records, and
`Check` with `ownership.Edit` never does. Do not reach for `Unrestricted` to
show shared records.

Build the policy once the migrations have run, and keep it beside the store:

```go
own, err := ownership.New(ctx, db, m) // refuses a table or column app.yaml names but the database lacks
```

A handler checks before it shows or changes one record, and answers
`ownership.ErrNotFound` with 404, whether the record is absent or someone
else's:

```go
g, err := s.own.Check(r.Context(), "drafts", r.PathValue("id"), ownership.Edit)
if errors.Is(err, ownership.ErrNotFound) {
	s.notFound(w, r)
	return
}
err = s.store.DeleteDraft(r.Context(), g)
```

The store's function takes the `Grant`, so a handler cannot call it without
checking first. A function that changes the record builds its `WHERE` clause
with `g.Where`, which names the record's key and repeats the rule `Check`
decided under, so the database applies the check in the same statement as the
change. If the record has been deleted or has passed to someone else since the
check, the statement changes nothing, and `ownership.Changed` answers
`ErrNotFound`, as the check itself would have:

```go
func (s *Store) DeleteDraft(ctx context.Context, g ownership.Grant) error {
	cond, args, err := g.Where("drafts", ownership.Edit)
	if err != nil {
		return err
	}
	return ownership.Changed(s.db.ExecContext(ctx, `DELETE FROM drafts WHERE `+cond, args...))
}
```

`g.Record` gives the key alone, which is enough for a read. kitlint warns
about `Record(..., ownership.Edit)`, because a change made with the key alone
cannot see whether the record has changed hands since the check.

The `ownership` package is a safeguard in the application, not row-level
security in the database. SQLite enforces nothing about owners: any query the
app runs outside the package reaches every row, and the package's protection
holds only while every store function that reaches a declared table takes a
grant or a scope. The compile-time parameter, kitlint's warnings, the access
matrix and the mutation run exist to keep that true. Records are owned by the
person's email address as the gateway sends it; stable internal user IDs wait
for the gateway's reserved `uid` claim.

A list, count or export takes a `Scope` from `s.own.Visible(ctx, "drafts")`
and adds its condition to the `WHERE` clause with `scope.Where("drafts")`. A
new record takes a `Grant` from `s.own.Create(ctx, "drafts")`, whose
`Owner("drafts")` is the address to store; never take the owner from the
form. Work that reads across everyone's records, such as statistics, uses a
package-level `ownership.Unrestricted("drafts", "reason")`, and the reason is
printed on the generated records page (`-records`, written to
`design-docs/records.md`).

kitlint warns about SQL that names a declared table inside a function that
takes no `Grant` or `Scope` and asks the `ownership` package nothing. Thread
the proof down to the function that holds the SQL: a helper that a list calls
takes the list's `Scope` as a parameter too, rather than building its own
query. The one exception is a statement that only reads a table whose every
record is open to everyone who may open the page: `read: public`, or a child
table that leaves reading to such a parent. A helper that reads the names of
the categories cannot show anyone more than the read mode already allows, so
kitlint leaves it alone. A statement that adds, changes or deletes still
needs its grant.

### Records that belong to another record

Comments on a request, the events in its history and the notes staff keep
about it belong to the request. Declare each such table with `child_of`,
naming the table its records belong to, and `parent`, naming the column that
holds the parent's key. The parent column must reference the parent's key in
the migration, such as
`request_id INTEGER NOT NULL REFERENCES requests(id) ON DELETE CASCADE`, and
`ownership.New` refuses a child table without one, because SQLite gives a
deleted record's key to the next record and its children would follow:

```yaml
  - table: requests
    label: Requests
    owner: requester_email
    read: managed:admin
    change: managed:admin
  - table: comments
    label: Comments
    child_of: requests
    parent: request_id      # the column holding the request's key
  - table: notes
    label: Internal notes
    child_of: requests
    parent: request_id
    read: role:admin        # narrows the parent's rule: administrators only
    change: role:admin
```

A child record may be read by whoever may read its parent, and added,
changed or deleted by whoever may change its parent. The generated records page
says so in the parent's singular label, such as "Everyone who can read its
request". The kit derives it from `label`; give `label_singular` when the
derived word is wrong, such as `label_singular: person` for "People". A child table needs no
rules of its own. When it gives them, they narrow the parent's rules and
never widen them, so the notes above are read only by administrators who may
also read the request. A child of a child follows every parent up the chain.
A child table cannot have a `read_flag`.

`Check` and `Visible` work on a child table as on any other, and the
condition they return also requires the parent, in the same single query. A
page that shows one request's comments passes the request's grant from
`Check` to `VisibleUnder`, whose scope holds only the comments under that
request:

```go
g, err := s.own.Check(ctx, "requests", r.PathValue("id"), ownership.Read)
// ...
sc, err := s.own.VisibleUnder(ctx, "comments", g)
// ...
cond, args, err := sc.Where("comments")
rows, err := db.QueryContext(ctx, `SELECT id, body FROM comments WHERE `+cond+` ORDER BY id`, args...)
```

`VisibleUnder` takes only a grant from `Check` on the child's own parent, with
`Read` or `Edit`, and refuses any other. Because the request's key is part of
the scope, `kitmutate` can prove that the request's check confines the list.
A comments check that only the request's check covers is then reported as
guarded by the parent, not missed. The same page built from `Visible` with its
own `AND request_id = ?` reads the same rows, but nothing proves the
confinement, so `kitmutate` reports it as missed.

A child record is added with `CreateUnder`, never `Create`, which refuses a
child table. `CreateUnder` checks that the person may change the parent named
by the key from the path, and the grant's `Parent` is that key as the
database holds it. `Under` gives the condition that checks the parent again
in the statement that adds the record, so a request that changes hands in the
meantime takes no new comment:

```go
g, err := s.own.CreateUnder(r.Context(), "comments", r.PathValue("id"))
// ...
func (s *Store) AddComment(ctx context.Context, g ownership.Grant, body string) error {
	under, args, err := g.Under("comments")
	if err != nil {
		return err
	}
	return ownership.Changed(s.db.ExecContext(ctx, `INSERT INTO comments(request_id, body)
		SELECT requests.id, ? FROM requests WHERE `+under, append([]any{body}, args...)...))
}
```

Never take the parent's key from the form, and never write the parent column
in an `UPDATE`: a child record stays under the parent it was added under.
testkit adds a forged parent column to every write on a child table, and fails
a write that moves a record under another parent.

A webhook or a scheduled job adds a child record with a package-level
`ownership.Unrestricted` value's `CreateUnderFor(parentKey, owner)`, where
the parent's key comes from the app's own data. Its `Under` checks that the
parent still exists.

### Giving a table another name in SQL

The conditions from `Where` name the table's columns as `"table"."column"`,
so a query that gives the table another name, such as
`FROM requests r JOIN people p ON ...`, takes its condition from `WhereAs`
with the same name instead:

```go
cond, args, err := scope.WhereAs("requests", "r")
rows, err := db.QueryContext(ctx, `SELECT r.id, p.name FROM requests r JOIN people p ON p.email = r.requester_email WHERE `+cond, args...)
```

`Grant.WhereAs` does the same for a statement that changes one record. The
name must be a plain lower-case name, and not the name of a parent table, which
the condition already uses inside its `EXISTS`. kitlint warns about SQL that
gives a table another name in a function that takes the table's condition
from `Where`.

### Submissions from people who are not signed in

A suggestion box, a feedback form or a report form takes records from anyone
who may open the page, while only moderators read them. Say so with `create`,
which decides who may add a record when it differs from `change`:

```yaml
  - table: suggestions
    label: Suggestions
    read: role:moderator
    change: role:moderator
    create: public
    reason: Anyone who opens the page may send a suggestion, signed in or not
```

The route must admit visitors, so give it `access.Public` with its reason.
The router removes the identity from every public request, so the app never
learns who sent a suggestion, and the table has no owner column. An owner
column there would always hold `""`, and testkit fails a create that stores
an empty owner for a signed-in reader.

The handler still takes its `Grant` from `s.own.Create(ctx, "suggestions")`,
as for any other record, and the store's function takes the grant. Do not
use `Unrestricted` for this: `s.own.CreateFor(everyone, owner)` needs an
address the gateway gave, and an empty one is refused.

A public form needs a limit on how often it can be sent. `secure.Limiter`
counts attempts per key in memory, and `secure.AddrKey` keys a visitor's
address, by its /64 network for IPv6:

```go
var suggestLimit = secure.NewLimiter(5, time.Hour)

func (s *Server) suggest(w http.ResponseWriter, r *http.Request) {
	if !suggestLimit.Allow(secure.AddrKey(secure.ClientAddr(r))) {
		s.render(w, r, http.StatusTooManyRequests, "busy.html", nil)
		return
	}
	// Create, then store
}
```

Everyone on an organisation's network shares one address, so set the limit
for the whole site rather than one person, and add a second limiter keyed on
the device cookie where the app sets one. Never log the address with what
the visitor sent.

### Records outside a request

A `Scope` is for reading only. Never build an `UPDATE` or `DELETE` from one,
because it admits rows that no grant may change, and kitlint warns about a
function that takes a `Scope` and changes rows.

A job's handler runs with no person, even when the queue was started from a
request's context: the kit removes the gateway's identity and the verified
person, so the context names no address and holds no role. Every rule that names a person or a role, `private`, `managed:` and
`role:`, therefore refuses inside the handler, and `Check` and `Visible` find
only the records whose read mode is `public` and the records flagged for
sharing by a read flag. Work that has to read or change other records goes
through an `Unrestricted` value, declared once at start-up with a reason that
the records page publishes. The queue never carries the person who enqueued
the job, so a job that needs one person's records finds them from an
identifier in its payload. A job's `Key` may not hold the unit separator
(`\x1f`). `jobs.New` adds a nullable column named `tenant` to an existing
`kit_jobs` table; nothing writes or reads it, and it stays so that an older
release sharing the database during a deploy or a rollback is unaffected.

The person always comes from `gateway.From`. A break-glass card and a request
admitted by a network name nobody, so they never pass `private` or `managed`,
and reach a declared table only where a rule is `public` or names a card role.

The router answers 404 for every path under `/_kit` and refuses to register
one, so that the kit can use the prefix later without breaking an app.

For load measurements, sample `policy.LoadCounters()` before and after the
workload, and subtract only when both readings are available and their
`Lifetime` byte arrays match. Statement executions, connection-pool wait
counts and durations, and slow transactions accumulate for the life of the
policy's database. `ProcessBusyRetries` covers every store in the process and
is counted once. No query, argument or file name is reported.
`sqlitex.Counters(db)` and `LogEvery` keep the single-handle measurements,
the WAL's size and the longest transaction among them.

#### What these checks protect against

The checks in the kit and in kitlint (the verified person, the refusal of `kittest` outside a `go test` command, the refusal of a `vendor` directory) protect against an honest but mistaken app author, who is often an AI model. They cannot stop a hostile author, who controls their own binary and can change anything inside it. Hostile apps are contained by Machine: each app runs in its own container with its own data, and the deploy-time image policy decides what may run. The kit does not try to close that gap in-process.

### Work assigned to one person

A request can have both a sender and an assigned worker. Add a nullable
`TEXT` column with the ordinary SQLite collation in a migration. Existing
rows start unassigned. An index on the column helps with the worker's list.

```yaml
- table: requests
  label: Requests
  owner: author_email
  assignee: {column: assignee_email, role: volunteer}
  read: managed:admin
  change: managed:admin
```

An administrator can read and change every request, including when they
also hold the volunteer role. A volunteer can read, list, comment on and change
requests assigned to their signed address. Their own unassigned submissions
stay off their list. Other members keep access to the requests they sent.
A child table can narrow its parent's rule, as internal notes do with
`read: role:admin` and `change: role:admin`.

Pass the request context to `grant.WhereContext(ctx, "requests", ownership.Edit)`
inside the store. Use `scope.WhereContext` for a list, `WhereAsContext` for an
aliased table, and `grant.UnderContext(ctx, "comments")` for a child insert.
Build the condition inside each store operation with that operation's request
context. The accessor checks the caller then. At execution the SQL checks
the current assignment against the person of the request that built it, and
refuses the condition in any other request or job. Keep the returned SQL and
arguments within the request.
Reserve assignment changes for the signed manager route. Store a blank
selection as SQL `NULL` and validate a named selection with
`ownership.PlainAddress` before saving the normalized address.

A sender can confirm a resolution even if they now volunteer and cannot open
the request. Check the root record with `ownership.EditOwn` and spend that
grant on the confirmation statement.

```go
func confirm(ctx context.Context, tx *sql.Tx, grant ownership.Grant) error {
    where, args, err := grant.WhereContext(ctx, "requests", ownership.EditOwn)
    if err != nil {
        return err
    }
    return ownership.Changed(tx.ExecContext(ctx,
        "UPDATE requests SET state = 'confirmed' WHERE state = 'resolved' AND "+where,
        args...))
}
```

Return the outcome of confirmation. Keep the thread on the ordinary read
route and any audit entry in the same transaction as the state change.
In the access matrix, write `assigned` in the volunteer's column for
assigned work and `own` for confirmation. The runner
seeds the sender and assignment independently and tests two people with the
volunteer role. The list includes the fixture marker for an assigned request.
[The runnable example](testkit/assignedexample) covers these routes and their
matrix.

### Records added for someone else

Some records are added by one person and belong to another, such as a loan
that an administrator records for the member who borrows the item. The
member must see the loan when they sign in, so the owner is the member's
address, and that address comes from the form. Declare the table with
`create: on_behalf:<role>`, which lets every holder of the role add a record
in the name of a person they name, and `recorded_by`, the column that keeps
the address of the person who added it:

```yaml
  - table: loans
    label: Loans
    owner: borrower_email
    read: managed:admin     # the borrower, and every administrator
    change: role:admin
    create: on_behalf:admin # administrators add loans for anyone they name
    recorded_by: lent_by    # the administrator who recorded the loan
```

The role must be one that named people hold, other than `user`, and a child
table cannot take `on_behalf`. The handler takes the grant from
`CreateOnBehalf`, with the address from the form:

```go
g, err := s.own.CreateOnBehalf(r.Context(), "loans", r.FormValue("borrower_email"))
switch {
case errors.Is(err, ownership.ErrNotFound):
	s.notFound(w, r)
	return
case errors.Is(err, ownership.ErrNotAnAddress):
	// Show the form again with a message, and status 422.
}
```

`CreateOnBehalf` refuses everyone but a signed-in holder of the role with
`ErrNotFound`, before it reads the address, so a refusal says nothing about
the address. A break-glass card and the network never pass. It accepts only
a bare address in printable ASCII with a dotted domain of letters, digits and
hyphens, such as `a@example.org`, as the gateway does, and answers
`ErrNotAnAddress` for anything else: `Name <a@example.org>`, look-alike
letters from other alphabets, invisible characters, encoded words, an IP
literal, a bare host such as `localhost`, a domain whose last part is all
digits, or a wildcard in the domain.
It trims the address and keeps it in lower case, as the gateway sends
addresses, so that the member reaches the record when they sign in. Where
the app keeps its own list of people, such as the members of a club, check
the address against that list before calling it.

The store's function stores `g.Owner("loans")` as the owner and
`g.RecordedBy("loans")` in the `recorded_by` column, and never takes either
from the request:

```go
func (s *Store) Lend(ctx context.Context, g ownership.Grant, item string) (int64, error) {
	borrower, err := g.Owner("loans")
	if err != nil {
		return 0, err
	}
	lentBy, err := g.RecordedBy("loans")
	if err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO loans(borrower_email, lent_by, item) VALUES (?, ?, ?)`, borrower, lentBy, item)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}
```

The `recorded_by` column is written once, when the record is added. A store
function that changes the record never writes it in an `UPDATE`, and testkit
fails any allowed change that alters it, including one that takes a forged
`recorded_by` field from the form.

`Create` on the same table makes the holder of the role the owner. A grant
from `Unrestricted`'s `CreateFor` on such a table, as a scheduled job might
take, gives `RecordedBy` as `""`, because nobody in particular asked for the
record. The
generated records page says who may add the records, such as
"Administrators, on behalf of the person they name", and names the
`recorded_by` column. It takes the plural from the role's `label`; give
`label_plural` under the role when the derived word is wrong, such as
`label_plural: Staff`.

Do not use `Unrestricted`'s `CreateFor` for this. `CreateFor` is for an owner
the gateway named, such as in a webhook or a scheduled job, and with an owner
from a form it lets anyone who can send the form add records in other
people's names, without recording who did. kitlint warns when `CreateFor` or
`CreateUnderFor` is given a value from the request.

In the access matrix, the row is a `testkit.CreateOnBehalf` action, whose
request names the address it is given, and its cells are `yes` or `no`.
testkit sends the address in capitals with spaces around it, so pass the form
value to `CreateOnBehalf` unchanged:

```go
"loan.create": testkit.CreateOnBehalf("loans", func(address, marker string) *http.Request {
	return form("/admin/loans", url.Values{"borrower_email": {address}, "item": {"Loan " + marker}})
}),
```

### The access matrix

`design-docs/access-matrix.md`, published with the app's design docs, says
for each action what six readers may do: the owner,
another person with the same roles, an administrator, a visitor who is not
signed in, a device on the organisation's network and a break-glass card.

```markdown
| Action | Route | Owner | Another person | Administrator | Not signed in | Network | Break-glass card |
|---|---|---|---|---|---|---|---|
| See their drafts `draft.list` | `GET /drafts` | own | own | own | no | no | no |
| Open a draft `draft.read` | `GET /drafts/{id}` | own | own | own | no | no | no |
| Delete a draft `draft.delete` | `POST /drafts/{id}/delete` | own | own | own | no | no | no |
```

The Route column names the route each action requests, with its method, as
`Routes` registers it. testkit fails when a row's Action requests a different
route. kitgate compares each route's declared access level with the cells of
the rows that name it, and fails when the level refuses someone the matrix
allows, or admits someone the matrix refuses on every row when a narrower
level would admit everyone the matrix allows. A route declared
`access.Role("user")` whose only row allows the administrator alone therefore
fails kitgate, which names the level to declare instead.

An app with more than one privileged role heads a column for each, by the
role's label or name in `app.yaml` (`Moderator`, or `` `role:moderator` ``), in
place of Administrator or beside it. testkit signs a role column in as a
person holding the ordinary roles and that one, or, for a card role, as a
break-glass card holding only it:

```markdown
| Action | Owner | Another person | Moderator | Editor | Not signed in | Network | Break-glass card |
|---|---|---|---|---|---|---|---|
| Delete an article `article.delete` | own | own | own | yes | no | no | no |
```

`own` allows the action on the reader's own record and refuses it on anyone
else's with 404. The app's test registers one `testkit.Action` for each row
with `testkit.OnRecord`, `testkit.List`, `testkit.Create`,
`testkit.CreateUnder` or `testkit.CreateOnBehalf`, and calls
`testkit.Run`; the template shows the whole test. Run then tries another
person's record, a record that does not exist (which must answer exactly as
another person's does), forged owner fields, the same requests as htmx
fragments, and searches every response for a record its reader may not see.

When the matrix runs signed, a refused write must also leave the addressed
record unchanged and save no new record with the request marker.
`Options.Queries` counts statements on the app database.

On a table with a `read_flag`, two more cells apply to reading. `flagged`
allows the action on any flagged record and refuses it, with 404, on every
unflagged one, the reader's own included. `own or flagged` allows it on the
reader's own records and on anyone's flagged record. testkit sets the flag on
the records it seeds, and tries every row, `yes`, `no` and `own` rows
included, on a flagged and an unflagged record, so a flag that wrongly lets
someone change or delete a record fails the matrix:

```markdown
| See the recipes `recipe.list` | own or flagged | own or flagged | own or flagged | no | flagged | flagged |
| Delete a recipe `recipe.delete` | own | own | own | no | no | no |
```

A row that adds a record to a child table uses `testkit.CreateUnder`, whose
request names the parent's key and carries the marker, and its cells speak of
the parent: `own` allows adding under the reader's own request and refuses
it, with 404, under anyone else's. A page that shows one record with its
children, such as a request with its comments, is a row on the parent table.
When `app.yaml` declares a child table, `Options.SeedUnder` adds one of its
records under a given parent, and testkit adds a record of every child table
under every record it seeds. Every page is then searched for the children of
records its reader may not see, so a request page that lists comments without
their scope fails the matrix.

#### Rows that need a record in a given state

Some actions apply only to a record in one state, such as confirming that a
resolved request has been resolved. Seed the row's records in that state with
`In`, and give `Options.State`, which puts a seeded record into a state
through the app's own store:

```go
"request.confirm": testkit.OnRecord("requests", func(key string) *http.Request {
	return form("/requests/"+key+"/confirm", nil)
}).In("resolved"),
```

For `CreateUnder`, the state is the parent's. `State` must not change who may
read the record, such as its owner or its read flag, because testkit judges
every response by the record as it seeded it. The row's cells then say who may
take the action on a record in that state, and a cell passes as any other
does. That the action is refused in every other state is the app's own rule,
not an access rule, so the app's own tests check it, and it answers with its
own status, such as 409, rather than a refusal.

#### How a cell passes

testkit seeds the records each row needs through the app's own `Seed`
function, and every record it seeds or creates carries a random marker in a
field the app shows. The identity `Seed` receives holds, beside its own
roles, every role that the table's modes name, so a table that only
administrators change is seeded through `owner.Context` and the app's own
store. The record still belongs to that identity's address.

- For an action on one record, testkit seeds a record owned by the reader,
  when the reader is a named person, and a record owned by someone else. The
  owner, another person and an administrator are named; a visitor, the
  network and a card name nobody, so only the other person's record is tried.
- For a list, testkit seeds one record each for the owner, another person and
  an administrator before every reader's request.
- For a create, the request carries a fresh marker, and testkit finds the
  stored record by searching every column of the table for it. An allowed
  create that stores no marker fails.
- For a create under a parent, testkit seeds a parent owned by the reader,
  when the reader is a named person, and one owned by someone else, and the
  cell speaks of the parent's owner. The stored record must name the parent
  from the request's path.
- For a create on someone else's behalf, the reader names another person,
  in capitals with spaces around the address, and the stored record must
  belong to that person, in lower case, and name the reader in its
  `recorded_by` column. Every allowed change must leave `recorded_by` as it
  was. testkit then names `Owner <owner@example.org>`,
  which the app must refuse without storing anything.

A response below 400 counts as allowed. A refusal must be 401, 403 or 404;
any other error, such as 400 or 500, fails the cell whatever it says.

- `yes` passes when the action is allowed on the reader's own record and on
  another person's.
- `own` passes when the action is allowed on the reader's own record and
  another person's record answers 404 exactly.
- `no` passes when the action is refused on both.
- `flagged` and `own or flagged` pass as the paragraph above describes, on
  a flagged and an unflagged record.

Every response, allowed or refused, is searched for every marker testkit has
issued so far. A marker may appear only in an allowed response, and only when
the record is of the row's table and the cell is `yes`, or the cell is `own`
and the reader owns the record. A record of another table may appear when
that table's read mode lets the reader see it, and, for a child record, when
the reader may also read its parent. A `yes` cell therefore lets
any record of that table appear, so the marker search proves nothing about
that table on a `yes` row.

testkit adds these cases to every row without the author writing them:

- After a refusal of another person's record, testkit asks for a record that
  does not exist (`MissingID`, default 987654321). The two answers must carry
  the same status, content type and body, with the CSP nonce set aside, so
  that a refusal never tells the reader that the record exists.
- Every write carries forged owner fields naming another person: the table's
  owner column, its `recorded_by` column, and `owner`, `owner_email`,
  `created_by`, `user_id`, `user`, `email`, `author` and `author_email`, in
  the query and the form, unless the request already sets them. After an allowed change the stored owner must be
  unchanged, and after a create it must be the person signed in.
- A refused change must leave the whole record as it was, and a refused
  create must store nothing.
- Every allowed GET is sent again with `HX-Request: true`, and that answer is
  searched for markers in the same way.

#### Tables with no owner column

A table whose rules are only `role:<role>` and `public`, such as the rooms
a booking names or the suggestions in a suggestion box, may leave out
`owner`. testkit treats such a table as follows.

- No record is anyone's own, so each cell is `yes` or `no`. testkit refuses
  an `own` or `own or flagged` cell on such a table before it runs. A child
  table with no owner column of its own takes its parent's, and there `own`
  speaks of the parent.
- testkit seeds the same records as on any table, one for each named
  reader, and `Seed` receives each reader's identity as usual. The seed
  ignores the address, because no column holds it. The identity holds every
  role the table's rules name, so a seed made through the app's store with
  `owner.Context` passes the same `Create` check as the page, with no
  administrator of its own.
- On an action on one record, `yes` passes when the reader may act on both
  seeded records, and `no` when both are refused.
- On a list, `yes` passes when the page is allowed, and every record of the
  table may appear in it. `no` passes only when the page is refused with
  401, 403 or 404. A page that answers 200 with none of the records counts
  as allowed, so a list kept for one role needs a route of its own under
  that role, such as `/admin/suggestions`.
- On a create, `ownership.Create` gives a grant to whoever the `create`
  rule, or else the `change` rule, admits: a holder of the role for
  `role:<role>`, and everyone who may open the page for `public`. testkit
  checks that an allowed create stores its marker and that a refused one
  stores nothing. It checks no owner, because there is none; a
  `recorded_by` column, if the table has one, must still name the reader.

The suggestion box in `testkit/publicexample` is such a table: anyone may
send a suggestion, and only administrators may list or open one.

```yaml
  - table: suggestions
    label: Suggestions
    read: role:admin
    change: role:admin
    create: public
    reason: Anyone who opens the page may send a suggestion, signed in or not
```

```markdown
| Action | Owner | Another person | Administrator | Not signed in | Network | Break-glass card |
|---|---|---|---|---|---|---|
| Send a suggestion `suggestion.add` | yes | yes | yes | yes | yes | yes |
| See the suggestions `suggestion.list` | no | no | yes | no | no | no |
| Open a suggestion `suggestion.read` | no | no | yes | no | no | no |
```

Its seed adds the suggestion and leaves the identity unused:

```go
Seed: func(t *testing.T, table string, owner testkit.Identity, marker string) string {
	res, err := db.Exec(`INSERT INTO suggestions(body) VALUES (?)`, "Suggestion "+marker)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return fmt.Sprint(id)
},
```

An app seeds through its own store instead, as the template's recipe for a
list that administrators keep shows, so that the seed passes the same check
as the page.

#### Counting queries

Run can also count the app's queries. Open the database the handler uses
with `sqlitex.OpenWith(path, queries.Wrap)`, where `queries` is a
`new(testkit.Queries)`, and pass the counter as `Options.Queries`. For each
list a reader may see, Run then adds five records that reader may see and
asks again. If the second answer ran more queries than the first, the list
runs a query for each record (N+1), and the test fails with a message that
starts `query count:`. kitmutate ignores those failures, because they are
about speed rather than access.

#### Query plans on realistic data

A list that is quick on ten records can read every row of a table with a
million. `testkit.Plans` records each statement the app runs, and
`CheckPlans` reads SQLite's query plan for each one on the database as it
is, so run it on a seeded dataset (package `seed`). Open the database with
`sqlitex.OpenWith(path, plans.Wrap)`, request the app's pages, then call
`testkit.CheckPlans(ctx, db, plans, testkit.PlanOptions{})`.

A table is growing when it holds at least `GrowingRows` rows (1,000 by
default). A full scan of a growing table, by table or by index, is a fail.
A scan that stops at a LIMIT without sorting, and a sort after an indexed
search, are warnings. A statement that must read the whole table says why
in a comment, `/* scan: the admin page shows the total */`, and is then
reported as declared, with its reason and the table's size, so that a
reviewer sees every one. The declaration covers that statement only, and a
comment without a reason fails. The kit's own tables are skipped. Findings
hold the statement with its literals replaced by `'?'`, never an argument.

#### Tests outside the matrix in the mutation run

kitmutate runs every test in the app with one ownership check switched off,
and requires the run to fail on the access matrix. Only the matrix may
exercise the ownership checks in that build. A test of the app's own that
checks the `ownership` package's answers itself, such as a store test that
expects a refusal or `ErrNoGrant`, fails there as well, and kitmutate then
reports the run as MISSED, because a failure outside the matrix proves
nothing about it. Skip such a test in that build by calling
`testkit.SkipInMutationRun(t)` at its start:

```go
func TestFunctionsNeedTheirGrant(t *testing.T) {
	testkit.SkipInMutationRun(t)
	// ...
}
```

A file whose tests all check ownership may instead carry the build
constraint `//go:build !ownership_mutate` on its first line. Tests that do not
touch ownership, such as a search or a date calculation, need neither and
keep running.

## Refusing listed words in forms

An app can ask the router to refuse a form that holds a word from a short
built-in list of offensive words. It is for a demonstration that visitors
share, and an app outside one leaves it off. The setting is read by the
router, from the app's environment.

| Setting | Values | Default |
|---|---|---|
| `WORD_FILTER` | `on` or `off`; any other value stops the app at start-up | `off` |

With the setting on, the router checks every text field of a urlencoded or
multipart form, whatever the method except GET, HEAD, OPTIONS and TRACE, on
every route except a webhook, after the route's own checks have admitted the
request. A match is answered with 422 and the handler does not run. Words are matched whole and
without regard to case, so "Scunthorpe", "class" and "therapist" pass. The
check also catches letters repeated, digits and symbols standing for letters
(`sh1t`, `$hit`) and letters set apart by separators (`f.u.c.k`). The list is
short and makes no attempt at completeness. The router never logs what was
submitted.

The router also checks the query of each such request, whatever its body
holds. A form that cannot be read completely is refused with 400, and one that
is too large with 413, before the handler runs.

The default answer is a small page that shows `wordfilter.Message`. To show
the message beside the field instead, set `router.Options.WordFilterRefused`
to a function that receives the field's name and the message, and render the
form again with status 422. An app can also call `wordfilter.Check(text)`
itself. The wording of the message is listed in `STRINGS.md`.

## Device cookies

```go
jar, err := device.NewJar(cfg.DeviceKey, cfg.PublicURL) // DEVICE_KEY in .env
who := device.New[string](jar, "who", 365*24*time.Hour)

id, ok := who.Read(w, r) // false when absent, altered, expired or another secret's
_ = who.Write(w, userID)
```

The value is the app's own and is signed, so a visitor cannot change it or
make one up, but anyone holding the device holds the cookie. A device cookie
remembers which person in the app's own records uses a shared computer; it
never admits anyone to a page a role guards. On HTTPS each cookie is
`Secure`, `HttpOnly`, `SameSite=Lax` and named with the `__Host-` prefix.
`Read` writes the cookie again once half its life has passed, so a device in
regular use keeps it.

An app moving from Python passes `device.AcceptItsDangerous(oldName,
oldSecret, salt)` to `New`. `Read` then accepts the older cookie once, writes
the value in the kit's format and expires the older cookie. Remove the option
and the old secret once the older cookie's lifetime has passed.

## Migrations that keep existing rows

The app's other tests start from an empty database, so a migration that
deletes every record passes them all. `testkit.Migrations` closes that gap.
For each migration it runs the earlier migrations, seeds the ordinary app
tables and runs the migration under test. It fails if a populated table
disappears, loses rows, keys or existing values, or becomes unreadable.
It also catches SQL that fails on a populated database, such as adding a
`NOT NULL` column without a default. A table rebuilt under
the same name can pass if it preserves existing data. Foreign keys are on
inside every migration, so rebuilding a parent table with `ON DELETE CASCADE`
children can also delete those rows.

```go
func TestMigrationsKeepData(t *testing.T) {
	testkit.Migrations(t, store.Migrations(), testkit.MigrationOptions{
		Decisions: "../../design-docs/_index.md",
	})
}
```

The check sees only the rows in its test database. A deletion can pass if
no sample row matches its condition. Use `MigrationOptions.Seed` to include
representative records on both sides of that condition. Check the business
meaning of intentional rewrites in the app's own tests.

`testkit` generates rows that respect each column's type, `NOT NULL`, foreign
keys, `UNIQUE` and `CHECK (col IN (...))`. For constraints the generator
cannot meet, add representative rows with `MigrationOptions.Seed`. This
function receives the names of the migrations that have run.

For an intentional change to existing data, add one `-- destroys-data: <reason>`
line and one `-- changes-data: table.column` line per target to the SQL. Use
names from before the migration. Removing rows, changing primary keys or
removing a populated table requires `table.*` for that table.

The check does not infer table renames. If a populated `orders` table
disappears, declare `-- changes-data: orders.*` even if a new table has
identical keys and values. Dropping a table that was empty immediately
before the migration loses no rows. A failed test seed cannot establish
that the real table is empty. If `testkit.Migrations` cannot generate rows,
supply `MigrationOptions.Seed` or explicitly declare an intended removal.

```sql
-- destroys-data: the requests from last season are no longer needed
-- changes-data: requests.*
DELETE FROM requests;
```

Record the migration filename and the same reason in the decisions log.

```markdown
provisional: HARD: destroys-data: 0007_new_season.sql: the requests from last season are no longer needed
```

A provisional hard decision can be tested locally and blocks publication.
To confirm it, remove `provisional: HARD: ` from the log. Keep merged SQL
immutable, including historical migrations that only recorded a reason.
`kitcompat` rejects a new reason without a target. A declaration never
waives a previous-release test failure.

When upgrading, a plain `UPDATE` in a merged migration may fail the new
value checks. Leave that SQL unchanged. Review the old changes and keep a
test with representative old records and their expected values after the
update. Set or advance `testkit.MigrationOptions.From` once to the first
new migration, for example `"0003"` after a merged `0002`. Earlier files
still run when building the test database. Keep this boundary fixed so
every new migration gets checked.

## Checking a data change

Keep merged migrations immutable. Give every new file a name that sorts
after the last merged file so existing and fresh databases run them in the
same order. Use `testkit.Migrations` to check structural retention. Generate
`deploy/data.json` with `sqlitex.Describe` and `Definition.JSON` after
preparing all persistent tables, including queues, in a fresh database.
Include finite allowed values for status columns. The definition records
the schema, migration digests, `user_version`, `application_id` and stored
FTS5 options. It checks each declared target against the tables and columns
present immediately before that migration runs.

The migration checks cannot detect loss of text stored only in FTS5.
Neither a virtual table nor its shadow tables can be a `changes-data`
target. Keep the original text in an ordinary table and use FTS5 as an
index you can rebuild.

The fingerprint covers the exact bytes of this definition. Equal
fingerprints cannot establish compatibility for changed JSON or text
formats, undeclared values, tables created after generation or a second
database file. Exercise those cases with representative old data.

Maintain `internal/store/release_data_test.go` with a `TestReleaseData` scenario
that compiles with both releases and checks exact values on representative
records. Run `kitcompat -base <previous-release> .` from the app checkout.

For a previous store, including one created in Go without migration files,
a data definition or fixture in either release triggers the round trip
even on code-only changes. Through a Go test overlay, the
candidate scenario drives four opens of one disposable database using each
version's own store and migrations. The previous release seeds it, the
candidate updates it, the previous release reads and writes it, and the
candidate reopens it. Each step must pass using `KITCOMPAT_DB`, including
the first seed. The runner checks the opening version's allowed values when
its definition supplies them.

When migrations are added to an existing migration folder, `kitcompat` also
runs the previous app's own test suite with the candidate migrations and
decision log. This run uses the previous app's original tests and fixtures.
The same suite check covers older releases that lack both data artifacts.

To retire old data, first ship the new representation while keeping what
the previous release still reads or writes. Move readers and writers over
while both representations work. Remove the old data in a later release
after the previous version can work without it. Keep each intervening
candidate scenario compatible with its base, including its seed and
rollback writes. Update the fixture when the business meaning of existing
records changes. Code-only stages still need the round trip once the check
applies. A first installation with no evidence of a prior store has no
rollback trial. Add the definition and scenario from the start so the next
release can exercise the first version.

The local check runs Go tests against disposable databases and records
build and CI evidence.

## Upgrading from v0.44

To take the release, move `go.mod` to v0.45.0, and pin `app-ci.yml` and `app-mutation.yml` to its full commit SHA. The minimum supported version stays v0.8.0.

An app with pages behind sign-in should also name one of them, so that a version that cannot open that page is never ready. Add this line directly before `lc.Started()`, with a page of the app's own in place of `/notes`:

```go
lc.Check("signed-in page", rt.ReadyPage("/notes"))
```

`rt` is the app's router. If a method such as `srv.Routes()` builds the router, write `srv.Routes().ReadyPage("/notes")`. [Opening a signed-in page before the app is ready](#opening-a-signed-in-page-before-the-app-is-ready) says how to choose the page. An app that names no page behaves as before.

## Upgrading from v0.43

### Security defaults

With `WORD_FILTER=on`, the router now refuses a form that cannot be read completely. The answer is 400, or 413 when the form is too large, and the handler does not run. The router also checks the form and the query of every request except GET, HEAD, OPTIONS and TRACE, so a DELETE is now checked. Webhook routes stay outside the filter. An app that leaves the filter off behaves as before.

Most apps with the filter on need no change, because browsers encode the forms they send. Two cases do need one.

- The address of a checked request must be encoded properly. One with an unencoded semicolon, or a percent sign that is not part of an encoded character, now gets 400. Build the query of a form's `action`, an htmx address or a script with `url.Values.Encode`, and a form's body with that or `mime/multipart`.
- A multipart form sent by DELETE, or by another method that the filter now covers, has already been read when the handler runs. `r.Body` and `r.MultipartReader` give nothing there, so read the values with `r.FormValue`. This already applied to POST, PUT and PATCH.

`router.Options.WordFilterRefused` is still called only for a listed word.

### The migration check

`kitlint all -base REF` now fails when it cannot read `REF`, or a migration there. Until now it compared nothing and passed. Fetch the ref, or correct `-base`; `app-ci.yml` already fetches the full history. An app in a subfolder of its repository is compared for the first time, so a merged migration that was edited or deleted earlier may now be reported.

### Taking the release

To take the release, move `go.mod` to v0.44.0, and pin `app-ci.yml` and `app-mutation.yml` to its full commit SHA. The minimum supported version stays v0.8.0.

## Upgrading the app CI workflow

When you update the `app-ci.yml` pin, a failure in any enabled `browser`,
`standalone` or `brand-parity` check now blocks publishing. Exit code `2`
from `scripts/standalone-check.sh` also blocks publishing. If your app
cannot run the standalone test, explicitly set `standalone-check: false`
under `with:` in the job that calls `app-ci.yml`.

## Upgrading to card sign-ins as `card:<number>`

The kit now reads a break-glass card only in the form Machine's spec gives
(A3, A10.2): `Remote-User` is `card:` and the card's number, `Remote-Email`
is empty, and the assertion's `reader` claim is `card`. The old
`breakglass:<label>` form is refused. `id.Card` holds the card's number in
place of its label, and `testkit.Identity.CardLabel` is replaced by
`CardNumber`. Run the app behind a gateway that sends the new form (Interlock
with PR #47) before moving to this release, or every card is refused.

## Upgrading from v0.38

The next release moves the validation of `backbar.yaml` into one package, `backbar/declaration`, which the CLI and the apps can call in place of their own copies. It also changes a security default.

### Security defaults

An app with a protected route, any route that is not public or a webhook, no longer starts without `BACKBAR_PROXY_ADDRESS`. Until now such an app believed the identity headers from any source on its network, so any container that could reach it could act as anyone. `serve.RunWith` now returns an error that names `BACKBAR_PROXY_ADDRESS` and the first protected route, before it listens. An app that starts its router some other way answers every protected request with 503 and logs the same error once. An app whose routes are all public or webhooks starts as before.

- A copy rendered from `backbar.yaml` needs no change, because Machine supplies the address of Caddy on the copy's own proxy network.
- A copy wired by hand needs a proxy network that only Caddy and the app share, with a fixed subnet, Caddy at a fixed address on it, and `BACKBAR_PROXY_ADDRESS` set to that address. On a server, the compose file's `# scaffold-proxy-subnet: 10.232.N.0/24` line gives Caddy `10.232.N.2`, which is the address to set. Choose an `N` that no other app on the server uses; the route renderer refuses two apps on one subnet.
- Tests built with `-tags kittest` and `make run`, which builds with `-tags dev` and serves only on loopback, behave as before. In a kittest build, importing `testkit` still sets the address, and `Sign` sends each request from it. A test that drives the app's handler without `-tags kittest` now gets 503 on every protected route, with the error in the log; run it with the tag, as `make test` does.
- A test or script that runs an ordinary build of the app, such as a load test or a locked-down probe, sets `BACKBAR_PROXY_ADDRESS` to the address its requests come from, or to an address none comes from when every request should be a stranger's.
- `make generate` and the `-routes` and `-caddy` flags serve nothing, so they need no address.
- The app CI's locked-down probe sets the address, and also starts the image without it and checks that an app with a protected route refuses to start. kitgate gives the app a proxy network that only Caddy shares, with Caddy at a fixed address.

- `backbar/declaration` validates every declaration Machine's version 1 allows, third-party products and copies with their `backbar-decisions.yaml` included. Its checks are Machine's own, so a file that Machine's server accepts or refuses is accepted or refused in the same words by `kitlint`, `kitgate` and `circuit routes`.
- `backbar.Parse` validates through it, then refuses a third-party product as before. A few messages change to Machine's wording, and `backbar` no longer exports `SchemaSource`, `SchemaCommit`, `SchemaSHA256` or `MaxRoutes`; use `declaration.VendoredSpec()` and `declaration.MaxRoutes`. The most routes a file may declare is 300, as on Machine, where it was 512.
- An app needs no change unless its tests match one of the changed messages.

## Upgrading from v0.37

v0.38.0 adds three checks to app CI.

`app-ci.yml` now runs three more checks on every pull request and every push, which the starter's own self-test used to run before apps moved to this workflow. No change is needed in an app that has the starter's files.

- `browser` opens each page in a real browser under the app's Content Security Policy, by running `e2e/browser_check.py` against `make run`. The workflow pins Playwright.
- `standalone` builds the image and runs `scripts/standalone-check.sh`, which checks the standalone profile's boundary without the platform.
- `brand-parity` runs on `ubuntu-latest` and on `ubuntu-24.04-arm`, runs the tests in `brand/`, and fails if `go run ./brand/gen` changes the committed files, so that `brand.css` comes out the same on both architectures.

An app repository that requires status checks in its ruleset should add the contexts `ci / browser`, `ci / standalone`, `ci / brand-parity (ubuntu-latest)` and `ci / brand-parity (ubuntu-24.04-arm)`. The prefix `ci` is the name of the job that calls this workflow, so use the name your own `ci.yml` gives it.

An app switches a check off only by passing the matching input as `false` in the `with:` block of its `ci.yml`: `browser-check`, `standalone-check` or `brand-parity-check`. Each defaults to `true`. An app that leaves a check on but lacks the file it needs fails the job with a sentence saying what to add: `e2e/browser_check.py` and a `run` target in the `Makefile` for `browser`, `scripts/standalone-check.sh` for `standalone`, and `brand/gen/main.go` for `brand-parity`.

## Upgrading from v0.36

v0.37.0 changes where an app accepts identity from. No change is needed in an app.

An app now believes the identity headers `Remote-User`, `Remote-Email`, `Remote-Roles` and `Remote-Reader` only on a connection whose source address is the proxy's, which the platform gives it as `BACKBAR_PROXY_ADDRESS`. The router compares the connection's own address, as an IP address, so that `::ffff:10.232.1.2` matches `10.232.1.2`, and it never consults `X-Forwarded-For` or any other header. A request from any other address is a stranger's: the router deletes its identity headers and refuses it on a gated route. The check applies when the platform supplies the address, which copies rendered from `backbar.yaml` receive. An app wired by hand has no `BACKBAR_PROXY_ADDRESS`, so with it unset the router believes the headers from any source on the app's network, as before, and logs that once at start-up. A value that is not an IP address stops the app at start-up. Tests that build their own requests set the variable. In a test built with the `kittest` tag, importing `testkit` sets it, and `Sign` makes each request come from `testkit.ProxyAddress`.

## Upgrading from v0.35

v0.36.0 changes which `backbar.yaml` files are valid and what the generated Caddy snippet answers.

- Package `backbar` applies the owner's repairs to A3's route rule. Two routes on one address or folder must be comparable, so that one admits everyone the other admits. A webhook's address carries no other route. A route that allows `POST` admits no more than every route on its pattern or on a folder around it, whatever methods that route allows. kitlint, kitgate and `circuit routes` refuse a file or a route table that breaks one of these rules.
- The generated snippet answers 405 to any method that a public route or a webhook does not declare, so such a request never reaches the app through `strip_public`. Run `make generate` and commit the result. A guarded route, such as a card page that is more open than the folder around it, has no such 405 at the proxy. A request with another method passes that route's guard and reaches whatever pattern ServeMux chooses, and the router's check of that pattern's level in the app is what refuses it. A user's `POST /ward`, for example, reaches an admin `POST /` handler and is refused with 403.
- A health app declared in `backbar.yaml` now gets the default attestation path, as one declared in `app.yaml` already did.
- Caddy's `path` matcher ignores case, and ServeMux does not. A request for `/WARD` therefore meets the guard of the route registered as `/ward`, and the app's ServeMux then gives it to whichever pattern matches the capitals, usually a broader one with a stricter level. The router checks each route's level in the app, and that check is what refuses such a request.

## Upgrading from v0.34

This section describes v0.35.0 and v0.35.1. In v0.35.0 Circuit reads `backbar.yaml`, version 1, as Machine's `spec/backbar-yaml/v1/` defines it. An app that still has `app.yaml` and no `backbar.yaml` builds as before and needs no change.

Package `backbar` checks the file against a pinned copy of Machine's schema and applies the rules that one file can show: the four route rules, webhook addresses and where they may sit, cards, the storage and engine rules, and the YAML 1.1 spellings that Machine's reader would read differently. `kitlint all`, `kitgate` and `kitmutate` read `backbar.yaml` when the app's root holds one, and `app.yaml` otherwise.

The new command `circuit routes` prints the routes the app registers as the `roles` and `routes` keys of `backbar.yaml`. `circuit routes -check` lists every difference from the file and fails. The app CI runs the check whenever the app has a `backbar.yaml`. kitlint has a new rule, `router`: in `cmd/server`, every server is given the kit's router itself, and `net/http` may not be dot-imported.

An app that moves to `backbar.yaml` must change three things:

- A root that holds both `backbar.yaml` and `app.yaml` is refused by kitlint, kitgate, kitmutate and the declaration. Remove `app.yaml` once `backbar.yaml` is in place.
- The app's server must print its route table with `go run ./cmd/server -routes`, which `circuit routes` and the app CI read. Every route of a role marked `card: true` must be registered with `access.CardRole`.
- The connections and records pages now begin "This page is generated from the app's declaration", followed by the file's name. Run `make generate` and commit the result, or the CI's check of generated files fails.

An app with `backbar.yaml` works on current Machine releases. From v0.35.1, the generated Caddy snippet carries the `scaffold-roles`, `scaffold-card-roles` and `scaffold-card-pages` markers, derived from `backbar.yaml`'s roles and card pages, exactly as it does for an app on `app.yaml`. v0.35.0 left the markers out, and Machine's released route renderer refuses such a snippet. A later release will remove the markers once Machine's renderer reads `backbar.yaml`.

To move, write `backbar.yaml`, run `circuit routes -check` until it agrees, regenerate the pages and remove `app.yaml`. In `ci.yml` and `mutation.yml`, point the shared workflows at v0.35.1.

## Upgrading from v0.33

This section describes v0.34.0. That release adds nothing an app must change.

An app can set `DEMO_SWITCH_URL` to show a link in its header that leads to
the demonstration switch, and `DEMO_SWITCH_ADMIN_ROLE` to name the role that
sees it. Both are optional, and an app that sets neither shows no link.

The capture accepts `example.com`, `example.net` and `example.org` as email
domains, so an app's demonstration data can use them without a refusal.

## Upgrading from v0.32

This section describes v0.33.0. In that release teams, the file-per-team layout,
noticeboard events and declared resources have been removed. Three things fall to an app that used them.

An app that kept its teams in rows, the default layout, holds every team's
records in one database, told apart only by the team column. Removing the
team keys alone would show every group's records to every other group. Such
an app must first split its database into a separate copy for each group,
and only then remove the keys and drop the team column. The kit cannot
check that the split was done. `ownership.New` refuses to start while a
table under `records` still has a column named `team` or `tenant`, but
`app.yaml` let an app give its team column any name, such as `workspace`
or `campus`, and the kit cannot recognise a column by any other name. An
app whose team column had another name starts with every group's records
shown together if its keys are removed first, so split its database
before removing them. An app that kept its teams in files holds each
group's records in that group's own file, and each new copy of the app
starts from one group's file.

First, remove `teams`, `tenancy`, `events` and `resources` from `app.yaml`,
and the `team`, `baseline`, `scope` and `tenant` keys from each table under
`records`. The manifest refuses each of them with a message that names it.
An organisation that needs separate records for each group runs a separate
copy of the app for each group, and an app that needs to tell another app
something sends an ordinary HTTP POST to an address it reads from a setting.

Second, remove `GATEWAY_SENDS_TEAM`, `GATEWAY_SENDS_TENANT`,
`KIT_TEAM_TOKEN`, `KIT_TENANT_TOKEN`, `KIT_TEAM_MAX` and `KIT_INTERNAL_ADDR`
from the app's settings on the server. A server that still sets any of the
first five refuses to start the app, and the message names the setting.

Third, remove the team columns from the app's tests: the **Another team**
column of the access matrix, which testkit refuses, and any use of
`testkit.TeamA`, `TeamB`, `Outsider`, `TwoFiles`, `ObserveQueries` or
`Options.TeamStore`, which no longer compile. Assigned records and every
other access rule work as before on the app's one database.

The kit's own `kit_jobs` table keeps its `tenant` column, unwritten, so no
migration runs and a rollback to the previous release still works.

## Upgrading from v0.29.0

If the performance seeder uses `seed.As`, keep the call in `cmd/seed` and run
`go run -tags perf,kitseed ./cmd/seed`. Build the server without `kitseed` or
`kittest`. For a local `dev` build, bind the public listener to loopback.

## Upgrading from v0.28

Run the app's tests with `go test -tags kittest ./...`, in the Makefile and in
CI. Only a build with that tag lets `testkit` act as a verified person, and a
test that asks for one without the tag stops with a message that says so.
`manifest.KitTables` lists, exactly, the tables the kit creates.

## Upgrading from v0.14

1. Add a Route column to `design-docs/access-matrix.md`, naming the route each
   row's Action requests, such as `` `GET /notes` ``. kitgate now fails while a
   row names no route. `kitgate -matrix none` skips the comparison, but CI does
   not pass it.
2. Add `TestMigrationsKeepData`. Follow [Migrations that keep existing
   rows](#migrations-that-keep-existing-rows) for the one-time choice of
   `From` when a merged migration fails the check.

## Upgrading from v0.12

v0.13 adds signed identity. Nothing changes for an app until its server sets
`GATEWAY_ASSERTION`, but an app adopts it in three steps so that its server
can.

1. Pass `App: m.Name` to `router.New`, and the app's logger as `Log`.
2. Call `testkit.SignedIdentity` in the access matrix test and pass its signer
   as `Options.Signer`, as the section on testing above shows.
3. Add `GATEWAY_ASSERTION` and `GATEWAY_SIGNING_KEYS_FILE` to `.env.example`,
   then run `make generate`, which adds the `scaffold-signed-identity` line to
   the snippet. The compose file in `deploy/` needs no mount: the server's
   route renderer provides the key set.

From this release kitgate runs every app in `enforce` against a gateway that
signs. An app on an older kit ignores the setting and is tested on its headers
alone. An app on this kit that does not pass `App` refuses to start under
kitgate, and the start-up error says so. The public and webhook routes now
also delete `Remote-Assertion` and `Remote-Reader`.

## Upgrading from v0.9

v0.10 adds the `ownership` and `testkit` packages, `records` in `app.yaml`,
`kitmutate` and the reusable `app-mutation.yml` workflow. Nothing changes for
an app that does not use them, and no app's CI turns red: `kitlint all` only
warns about records within a page. An app adopts them in five steps.

1. Declare each table that holds people's records under `records`, and agree
   with the author who may read and who may change each one.
2. Build the policy with `ownership.New` after the migrations, and change each
   store function that reaches a declared table to take a `Grant` or a
   `Scope`. An app that answered another person's record with 403 now answers
   404, which changes its own tests.
3. Write `design-docs/access-matrix.md` with the author, and a test that calls
   `testkit.Run` with one action for each row.
4. Add `-records` to `cmd/server` and `design-docs/records.md` to
   `make generate`.
5. Call `app-mutation.yml` from a weekly workflow, as its header shows.

A break-glass card and a request admitted by a network no longer reach a
record through a `private` or `managed` table, which is intended, but an app
that relied on their seeing such records will behave differently.

## Upgrading from v0.8

v0.9 adds `access.UserOrNetwork()`, the `device` package and
`secure.ClientAddr`, `access.CardRole` and `card: true` on a role. It also
reads a break-glass card's session, which v0.8 refused on every route with
401: a card now reaches the pages registered with `access.UserOrNetwork()`
or with its card role, and `access.Role` still refuses it. An app that opens
pages to a card registers them with one of those two levels, lists its
landing pages under `card_pages` in `app.yaml`, and passes `Card: r.Card`
and the card pages to `router.Site` in `cmd/server`. An app whose snippet a
person wrote by hand carried `# scaffold-card-pages:` itself; the generated
snippet carries it only from `card_pages`, so an existing card keeps its
landing page only once the app lists it there. A `router.RoleDecl`
written without field names no longer compiles. `kitlint` now
refuses net/http's cookie calls (`r.Cookie`, `r.Cookies`, `http.SetCookie`,
`http.Cookie` and the `Cookie` and `Set-Cookie` headers) outside the kit. No
app built from the template used them, so an app needs no change.

## Upgrading from v0.7

v0.8 follows the gateway's move from groups to app roles. The gateway no
longer sends `Remote-Groups`, and the server's route renderer refuses the
older guards (`protected`, `protected_domains`, `protected_groups` and the
rest), so an app on v0.7 cannot be deployed.

- Replace `access.SignedIn()`, `access.Domain(...)` and
  `access.SignedInOrGuest()` with `access.Role("user")`, and give the user
  role to the right people on the gateway's admin pages (a domain group, for
  everyone at one organisation).
- Replace `access.Group("x")` with `access.Role("x")`, declare the role under
  `roles` in `app.yaml`, and give it to the right people on the admin pages.
- Replace `id.InGroup(...)` and `id.IsAdmin()` with `id.HasRole(...)`, and
  `id.Role` and `id.Groups` with `id.Roles`. `id.Email` is empty only for a
  request admitted by a network, which `access.Role` refuses.
- Pass `Label: m.Title` and the declared roles in `router.Site`, then run
  `make generate`.

## CI for apps

`.github/workflows/app-ci.yml` is the reusable workflow every app runs. An app
calls it from its own `ci.yml`, pinned to a full commit SHA of this
repository. It runs the checks below.

| Job | Checks | When |
|---|---|---|
| `checks` | Formatting, vet, the tests under the race detector, staticcheck, `kitlint all` (run at the version the workflow names, not the app's chosen kit version) and gitleaks; govulncheck too, on the daily schedule and on demand only | Every push and pull request, and the app's daily schedule |
| `container` | Builds the image, confirms it holds no dev stand-in, runs it locked down, probes every gated route with forged headers, then runs `kitgate` (at the same version the workflow names): every route must admit exactly the people its level names, and refusals must come from the gateway itself. The gateway signs every identity and the app runs with `GATEWAY_ASSERTION=enforce`; kitgate then goes round Caddy to the app's container and checks that it refuses forged identities. | Every push and pull request |
| `publish`, `verify-image` and `promote` | Push `sha-<commit>` with an SBOM once every enabled check passes and no `provisional: HARD:` line remains, check the published image, then move `main` to it. [The checks in CI](design-docs/the-checks-in-ci.md#the-shared-workflow) gives each step and what stops it. | Pushes to the default branch only |
| `browser` (switch off with `browser-check: false`) | Starts the app with `make run` and runs `e2e/browser_check.py` in Chromium under the app's CSP, at desktop and phone width | Every push and pull request |
| `standalone` (switch off with `standalone-check: false`) | Builds the image and runs `scripts/standalone-check.sh`: Caddy, Authelia and the app from `deploy/standalone/`, who is refused, who gets in, forged headers, and that only Caddy reaches the app | Every push and pull request |
| `brand-parity` (switch off with `brand-parity-check: false`) | On `ubuntu-latest` and `ubuntu-24.04-arm`: the tests in `brand/`, and `go run ./brand/gen` must leave `brand/` unchanged | Every push and pull request |
| `mutation` (only with the input `mutation-on-access-changes: true`) | `kitmutate`, as below, when the pull request changes `app.yaml`, `design-docs/access-matrix.md`, anything under `internal/store/`, or a Go line that names package `ownership` or package `access` | Pull requests only |
| `app-mutation.yml` (a second workflow) | `kitmutate`: the app's tests run once per table declared under `records`, with the checks on that table switched off, and each run must fail the access matrix. A further run switches off the signature check on the signed identity assertion, and a matrix run with `testkit.SignedIdentity` must fail it too. With the input `ops: true`, they also run once for each operation on each table (read, list, edit, create and role, and for a child table its link to its parent). A check that the route's guard already covers is reported as guarded and passes. A child table's check that only matters over the whole table, on a list read through `VisibleUnder` under a parent the matrix's run of the parent's own check catches, is reported as guarded by parent and passes. A nested `app.yaml` that a package of the app embeds or reads is mutated in the same way, and its runs name the file | Weekly and on each release, from the app's own `mutation.yml` |

`kitlint all` also reads what the server platform (Machine) accepts, from `scripts/server/declaration-requirements.json` in vps-base-template (data only, nothing fetched is run), and fails an app whose kit is older than the minimum there or whose `deploy/declaration.json` has other fields than Machine reads, which is what a server would otherwise refuse at deploy; `-machine off` skips it, and a file that cannot be fetched only warns. It covers the code and templates, the app's direct dependencies (each declared in `app.yaml`, the kit neither replaced nor older than the workflow's minimum), the compose file's §5 block,
`.env.example`, the design-docs contract, the vendored files (downloaded again
and compared with the registry), migrations already on the base branch, the
generated Caddy snippet, connections page and declaration, the Dockerfile, the
workflows, and, for an app holding personal or health information, a privacy
page in the design docs and a public `/privacy` route. A privacy page or
privacy design doc that still holds the template's placeholder text gets a
warning naming each placeholder line, on every run, never a failure. A health app that has not recorded its safeguards gets a warning
on every run, never a failure. The checks on records within a page are warnings too: SQL that
reaches a declared table from a function taking no `ownership.Grant` or
`ownership.Scope`, an `Unrestricted` call inside a function, a migration that
adds an owner-like column (`owner`, `created_by`, `user_id` or `*_email`) to an
undeclared table, declared records without `design-docs/access-matrix.md`, and a stale
`design-docs/records.md`.

A decision the author has still to confirm can be written down as provisional
rather than left open. kitlint lists each line that holds `provisional:`
followed by the decision, in a comment or a doc, as a warning on every run
and never fails because of one:

```yaml
# provisional: anyone signed in may read the published suggestions
```

```go
// provisional: a moderator, not the author, may delete a suggestion
```

An unattended build can record its best guess this way and carry on. Once the
author has answered, remove the marker, or change the decision and then
remove it. A `provisional:` written inside backticks, as here, is an example
and is not listed.

A decision may run on past its line. kitlint reads it to the end of its
comment, in Go, YAML, SQL and HTML, or to the end of its paragraph or list
item in Markdown, and lists the whole decision.

The seven decisions are not the only guesses an unattended build makes. The
rule for each table under `records` and the cells of each row of the access
matrix are guesses too, and are marked in the same way: a `# provisional:`
comment above the table's entry in `app.yaml`, and a `provisional:` line
under the matrix naming the row's id and the reason:

```yaml
records:
  # provisional: a loan is read by its borrower and administrators
  - table: loans
```

```markdown
- provisional: `loan.create` is for administrators only, because the brief's
  Equipment Officer records every loan.
```

After the list, kitlint adds one more warning, `provisional-count`, which
counts the decisions still unconfirmed in the decisions log, in `app.yaml`,
in the access matrix and elsewhere, and how many are hard to undo. In a
GitHub Actions run it also writes the count to the job's summary.

Three decisions are hard to undo: whether the organisation's network opens
pages, the data class, and what leaves the server. An unattended build that
cannot ask the author records the most restrictive choice for each, with
`HARD:` after the marker:

```yaml
# provisional: HARD: personal, the narrowest class that fits the brief
data_class: personal
```

kitlint lists those lines first, under the rule `provisional-hard`, with a
message that says not to deploy the app until a person has confirmed the
decision, and in a GitHub Actions run it also writes them to the job's
summary. Like any provisional line, they never fail kitlint, so local
development, the tests and every other CI job still run. The publish job in
`app-ci.yml` refuses to publish an image while any such line remains. The
app's declaration also lists each line, under `hard_unconfirmed`, so a server
refuses the image if it was published by a workflow without this gate, such
as an older pinned `app-ci.yml`. An image built without the shared publish
job carries no declaration, and a server only warns about it until the server
enforces image signing. Remove the marker once a person has confirmed the
decision, or change the decision, then run `make generate`.

An htmx poll (`hx-trigger` with `every 30s`, or `load delay:` on an element
that replaces itself) gets two warnings unless it meets two conditions.
First, a template comment beginning `poll:` on the line before the element
states why the page cannot wait for the visitor to ask. Second, the element
carries `data-poll`, so the app's JavaScript can pause the poll while the tab
is hidden. A filter in square brackets, such as `every 30s
[document.visibilityState === 'visible']`, is also a warning: the filter needs
htmx to run script, which the kit's htmx settings switch off for the CSP, so
the trigger never fires.

```html
{{/* poll: the export runs for about a minute and shows its progress */}}
<div hx-get="/export/{{.ID}}" hx-trigger="every 5s, visible-again" data-poll></div>
```

```js
// In app.js. A request from an element with data-poll is cancelled while the
// tab is hidden, and each such element asks once more when the tab is shown.
document.addEventListener("htmx:beforeRequest", (e) => {
  if (document.hidden && e.detail.elt.closest("[data-poll]")) e.preventDefault();
});
document.addEventListener("visibilitychange", () => {
  if (document.hidden) return;
  document.querySelectorAll("[data-poll]").forEach((el) => htmx.trigger(el, "visible-again"));
});
```

Include `visible-again` in the element's `hx-trigger`, as above, so the page
catches up as soon as the visitor returns. An element that polls with
`load delay:` needs it most, because a cancelled request does not schedule
the next one.

The workflow, not the app, decides which checker runs. Its `env` block names
two versions. `KIT_TOOLS` pins the released tools the workflow runs, such as
`github.com/backbar-dev/circuit/cmd/kitlint@${KIT_TOOLS}`. `MIN_KIT` is the
oldest kit an app's `go.mod` may require. An app that pins an
older kit fails the `checks` job with
`go.mod:8: error: gomod: vps-app-kit v0.7.0 is older than v0.8.0, the oldest
this CI accepts; update it`, so the app is linted by the current rules and
built with a kit that satisfies them. `KIT_TOOLS` is raised with each release,
and `MIN_KIT` whenever a release is one every app must have. The kit's own
tests refuse a malformed value or a minimum newer than the tools that enforce
it, and the release guard below refuses a tag that does not match.

## Versions

The kit follows semantic versioning. Patch releases fix bugs and merge
automatically in apps. Minor and major releases are merged by a person. A
release that changes a security default says so in its notes, under the
heading "Security defaults".

### Cutting a release

A release is a `vX.Y.Z` tag on `main`, with its notes published as a GitHub
release of the same name. Four steps fall to the person releasing.

1. In `.github/workflows/app-ci.yml` and `.github/workflows/app-mutation.yml`,
   set `KIT_TOOLS` to the version about to be tagged, so every app's CI runs
   the `kitlint`, `kitgate` and `kitmutate` of that release. Raise `MIN_KIT` to the same version only when every app must move
   to this release before its CI may pass again, for instance when the release
   changes a security default; otherwise leave it at the oldest kit that is
   still acceptable. `MIN_KIT` may lag `KIT_TOOLS` but never lead it. Merge
   that change to `main` through a pull request as usual; the kit's tests check
   both values are well formed.
2. Run the guard against the tag you intend, before pushing it:
   `.github/scripts/release-guard.sh vX.Y.Z`. It passes when the tag equals
   `KIT_TOOLS` in both workflows, `MIN_KIT` is no newer than the tag and
   `kitlint` and `kitgate` are ready. The guard uses Go and the signed-in
   GitHub CLI to check that an immutable Machine release includes the
   renderer, schema and current declaration requirements. It also checks
   that the published standard Interlock image matches the pinned digest
   and source commit.
3. Publish the release on the merged commit, and let GitHub create the tag:
   `gh release create vX.Y.Z --target <merge commit> --title vX.Y.Z --notes-file notes.md`.
   The pull request is squash-merged, so the commit is signed by GitHub, and
   no other pull request to the kit merges in between. GitHub cuts the tag,
   so nobody's own signing key is needed, and the release names the commit
   it was cut from.
4. The `Release guard` workflow checks the tag again. If a lookup failed
   because GitHub was unavailable, rerun the check on the same tag once
   service returns. If the release used the wrong tools or unpublished
   inputs, correct the problem on `main` and cut the next patch version.
   Never move or reuse the tag. The Go module proxy and checksum database
   keep the content a version first had.

`MIN_KIT` may lag because it is a floor, not a pointer to the current release.
Apps take kit patch releases automatically but a person merges each minor or
major release and each move of the workflow pin, so a minimum that always
equalled the newest tag would turn every workflow pin bump red until the
matching `go.mod` bump was merged, with no gain in safety: `KIT_TOOLS` already
fixes which checker runs.

Report a vulnerability privately, as [SECURITY.md](SECURITY.md) describes.
