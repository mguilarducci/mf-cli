package cli

import "testing"

// Throwaway: proves the test and lint gates go red. Never merged.
func TestDeliberateFailure(t *testing.T) {
	reason := "unused"
	reason = "deliberate failure for #81"
	t.Fatal(reason)
}
