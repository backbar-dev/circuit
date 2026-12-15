//go:build !kittest && !kitseed

package verified

import (
	"context"
	"testing"
)

// testing.Testing is true here, as it is in a program an -X linker flag or
// go test -c has made believe it is a test, and still MarkForTest marks no
// person: only the kittest build tag does, and nothing in a running program
// can set it.
func TestMarkForTestMarksNothingWithoutTheTag(t *testing.T) {
	if !testing.Testing() {
		t.Fatal("this must run as a test binary")
	}
	ctx := context.Background()
	if got := MarkForTest(ctx, "", "", nil); got != ctx {
		t.Fatal("an empty person must leave the context alone")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("marking a person stopped nothing")
		}
	}()
	c := MarkForTest(ctx, "a@b", "", nil)
	if _, _, _, ok := Person(c); ok {
		t.Fatal("marked the person")
	}
}
