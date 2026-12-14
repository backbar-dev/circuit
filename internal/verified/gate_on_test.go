//go:build kittest || kitseed

package verified

import (
	"context"
	"testing"
)

func TestMarkForTestMarksWithTheTag(t *testing.T) {
	c := MarkForTest(context.Background(), "a@b", "", []string{"user"})
	email, _, roles, ok := Person(c)
	if !ok || email != "a@b" || len(roles) != 1 || Token(c) == nil {
		t.Fatalf("got %q, %v, %v, token %v", email, roles, ok, Token(c))
	}
}
