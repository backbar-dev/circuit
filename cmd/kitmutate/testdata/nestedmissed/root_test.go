// Package nestedmissed is kitmutate's test app whose second store, the
// planner, declares a check in an app.yaml of its own that no test would
// notice going missing. The root manifest has no check to switch off.
package nestedmissed_test

import "testing"

func TestRoot(t *testing.T) {}
