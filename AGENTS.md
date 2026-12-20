# Working in vps-app-kit

This repository is Circuit, the component of Backbar that holds the behaviour
that every app shares. [How it fits together](https://github.com/backbar-dev/machine/blob/main/design-docs/how-it-fits-together.md) shows where Circuit sits
among Backbar's other components.

For a change to Circuit, run `backbar guide circuit` if the
[Backbar CLI](https://github.com/backbar-dev/cli) is installed. The same
guidance is in the [engineering handbook](https://github.com/backbar-dev/engineering#component-guides).

The [Backbar charter](https://github.com/backbar-dev/machine/blob/main/docs/charter.md) sets out the principles that every change keeps, and says which changes an agent decides alone, which need an independent review and which need the owner's approval.

## Build and test

Run these from the repository root. They are the same checks that `.github/workflows/ci.yml` runs.

```
test -z "$(gofmt -l .)"
go vet ./...
go vet -tags dev ./...
go vet -tags ownership_mutate ./...
go test -tags kittest -race -count=1 ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
```

Vulnerability discovery (govulncheck) is not a pre-push check: CI runs it on main daily and on demand.

To run the checker that apps use against an app, run `go run ./cmd/kitlint all <path to the app>`.

The [README](README.md) is the manual, and its contents table lists each section.
