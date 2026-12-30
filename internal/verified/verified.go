// Package verified holds what the kit itself attached to a context: the
// person the router verified after it checked the gateway's identity, and a
// mark for each request the router admitted and each job the queue runs.
//
// The package is under internal, so an app cannot import it, and the keys
// are unexported, so an app cannot build a context that carries a value here.
// gateway.WithIdentity is public and an app could call it with any person;
// package ownership therefore reads the person (the address, the card and
// the roles) from here and never from the identity, so that an identity
// built by app code cannot act as another person.
//
// What this protects against, and what it does not. These checks stop an
// honest but mistaken app author, often an AI model, from reaching another
// person's records by accident. They cannot stop a hostile author, who
// controls their own binary and can change anything inside it. Hostile apps
// are contained by Machine: separate containers, per-app data, and the
// deploy-time image policy. Do not build more in-process machinery here to
// close that gap.
package verified

import "context"

type key struct{}

// mark is the value Mark attaches. It is a pointer so that each Mark has an
// identity that Token can report.
type mark struct{ _ byte }

// Mark returns ctx marked as one request the router admitted, or one job the
// queue runs. Token tells one Mark from another.
func Mark(ctx context.Context) context.Context {
	return context.WithValue(ctx, key{}, &mark{})
}

// Token identifies the Mark that ctx descends from: every context derived
// from one Mark returns the same token, and a new Mark returns another. It is
// nil when nothing marked ctx. Package ownership uses it to hold a grant on
// an assigned record to the request that made it.
func Token(ctx context.Context) any {
	m, ok := ctx.Value(key{}).(*mark)
	if !ok {
		return nil
	}
	return m
}

type personKey struct{}

type person struct {
	email, card string
	roles       []string
}

// MarkPerson returns ctx carrying the person the router verified: the
// signed-in address, the number of the break-glass card whose session made the
// request (which names no address, so one of the two is empty), and the roles
// held. The card is verified with the person because a card changes how a
// role counts: it holds one role and never passes on a person's role.
func MarkPerson(ctx context.Context, email, card string, roles []string) context.Context {
	return context.WithValue(ctx, personKey{}, person{email, card, append([]string(nil), roles...)})
}

// Forget returns ctx with no verified person, whatever ctx carried. The job
// queue runs every job through it, so that a job never acts as the person
// whose request started the queue.
func Forget(ctx context.Context) context.Context {
	return context.WithValue(ctx, personKey{}, nil)
}

// Person returns the verified address, card number and roles. ok is false
// when nothing verified a person was attached.
func Person(ctx context.Context) (email, card string, roles []string, ok bool) {
	p, ok := ctx.Value(personKey{}).(person)
	return p.email, p.card, append([]string(nil), p.roles...), ok
}

type readOnlyKey struct{}

// MarkReadOnly returns ctx marked as the readiness check's own request
// (router.ReadyPage). Package sqlitex refuses every write made with it.
func MarkReadOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, readOnlyKey{}, true)
}

// ReadOnly reports whether ctx descends from MarkReadOnly.
func ReadOnly(ctx context.Context) bool {
	on, _ := ctx.Value(readOnlyKey{}).(bool)
	return on
}
