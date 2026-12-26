# Finding what already exists

`kitregister` reads a repository's capability manifest and committed evidence.
It searches capabilities and design records, derives their status, and checks
that the manifest agrees with the repository. The [accepted design](../design-docs/decisions/derived-feature-register.md)
sets the meaning of each status. A proposal or decision remains authoritative;
a generated register is not another document to maintain.

## Search one repository

Run the examples from a Circuit checkout with Go installed. For an app with
its own `capabilities.yaml`, give the path to its Git checkout.

```sh
go run ./cmd/kitregister find -dir /path/to/app shift swaps
```

## Search across projects

Read [the catalogue](../features/sources.yaml) to see which projects take
part. Put a full Git checkout of each other project beside Circuit, using
the folder name in `repo`. For example, Label goes in `../label`. Each
checkout needs the commit named in `ref`.

```sh
go run ./cmd/kitregister find -sources features/sources.yaml -checkouts .. engineering dashboard
```

The first match should be Label’s shared dashboard presentation. Check
the cited code and tests. A result can show `implementation present` and
`unreleased` together. The commit contains the code, but the checkout has
no matching release tag for it. Check the installed version separately.

## Freeze the source commits for a run

`pin` resolves the catalogue's refs, including Circuit's own HEAD, to full
commit IDs. Give each run a fresh output folder so you can keep the lock
with the results.

```sh
run=$(mktemp -d) &&
go run ./cmd/kitregister pin \
  -dir . -sources features/sources.yaml -checkouts .. \
  -out "$run/sources.lock.yaml" &&
go run ./cmd/kitregister find \
  -dir . -sources "$run/sources.lock.yaml" -checkouts .. \
  engineering dashboard &&
go run ./cmd/kitregister check \
  -dir . -sources "$run/sources.lock.yaml" -checkouts ..
```

To try a different commit, add `-ref Label=refs/heads/main` to `pin` if
your Label checkout has that branch. Each `-ref` names one component in
the catalogue. Without an override, `pin` uses its recorded ref.

The output must not exist, and its parent directory must already exist. The
command creates a complete file with mode 0600 without replacing an existing
file or symlink. A failed source resolution leaves no partial lock. Two writers
competing for one output cannot replace each other's result.

Refs may be HEAD, a full commit object ID, or an unambiguous local branch/tag.
Use `refs/heads/name` or `refs/tags/name` when both exist. Abbreviated object IDs
and revision expressions such as `main~2` are outside this interface; resolve
them explicitly to a full commit before calling pin.

Each supplied checkout must be its repository worktree root. Symlinks to that
root and linked worktrees are supported; an empty subdirectory cannot select
its parent repository. Inherited `GIT_*` settings are ignored, so they cannot
redirect the command to another repository or inject Git configuration.

The command reads local Git objects and parses each manifest with the existing
strict schema. It does not fetch, select a latest release, edit a manifest or
change any Git ref. Locally available Git objects are required; partial/promisor checkouts
are refused because an ordinary Git read there may download missing objects.
Git transports are disabled as well, including on older Git versions.
A shallow checkout can pin objects it holds, but cannot establish complete
release history. If a local branch is stale, its resolved commit will be stale too. Refresh the
checkout through the existing fetch workflow when newer evidence is wanted.
The declared repository name is input metadata, not a source-authenticity check.

Pinning is not the full manifest reconciliation check. Run `check` on the output
to check capability references and report missing or undetected evidence. Pinning
also does not accept a proposal or authorise any implementation or deployment.

## Reproduce the result

Keep the lock beside the run's evidence. The committed catalogue deliberately
uses HEAD for Circuit itself: its own eventual commit ID cannot be written into
that same commit. A run lock freezes that self reference without making the
catalogue stop following its own changes. Updating an external catalogue default
is a separate reviewed change; pin does not perform it implicitly.

A source lock alone does not freeze every input to derived status. Keep the tool
version, source Git objects, release-tag refs, optional GitHub snapshot and any
`-deployed` arguments with the evidence. A new or moved tag can change release
availability even when source commits stay fixed. Replay from those same inputs,
and report changed inputs before claiming identical results. Keep generated
register pages out of Git.

`refresh` retains its existing purpose: it collects pull-request and CI
observations through `gh` into a snapshot. It does not update source pins. Search
and generation continue to use their supplied Git objects and optional snapshot;
they do not invoke pin or refresh automatically.

## Intake remains separate

A search that finds nothing is not proof that a feature is absent. The selected
commits do not include an unmerged proposal unless its branch/ref was explicitly
included. Read relevant existing proposals before writing another one.

This command freezes source inputs only. It does not capture a conversational
request, create an intake receipt, impose a new PR gate or change the charter's
approval rules. A separate bounded intake trial is under consideration.
