package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestRoutesWriteError(t *testing.T) {
	for _, args := range [][]string{
		{"routes", "-table", "-", "testdata/app"},
		{"routes", "-check", "-table", "-", "testdata/app"},
	} {
		reader, out := io.Pipe()
		reader.Close()
		var stderr bytes.Buffer
		code := run(args, strings.NewReader(table), out, &stderr)
		out.Close()
		if code != 2 || !strings.Contains(stderr.String(), io.ErrClosedPipe.Error()) {
			t.Errorf("%v: exit %d: %s", args, code, stderr.String())
		}
	}
}
