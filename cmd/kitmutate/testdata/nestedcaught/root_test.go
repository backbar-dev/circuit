// Package nestedcaught is kitmutate's test app whose second store, the
// planner, declares a check in an app.yaml of its own, and whose access
// matrix, in the planner's own package, catches the check going missing.
// The root manifest has no check to switch off.
package nestedcaught_test

import "testing"

func TestRoot(t *testing.T) {}
