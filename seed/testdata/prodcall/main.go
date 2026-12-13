// Package main refers to seed.As, to prove that a build without the kitseed
// tag cannot.
package main

import (
	"context"

	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/seed"
)

func main() {
	_ = seed.As(context.Background(), gateway.Identity{Email: "a@b.example", Roles: []string{"user"}, Team: "ws-a"})
}
