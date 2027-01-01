package envcompat

import (
	"os"
	"testing"
)

func TestGetPrefersNewAndFallsBackToLegacy(t *testing.T) {
	_ = os.Unsetenv("FIREROUTER_TEST_KEY")
	t.Setenv("CCA80_TEST_KEY", "legacy")
	if got := Get("FIREROUTER_TEST_KEY"); got != "legacy" {
		t.Fatalf("legacy fallback = %q, want legacy", got)
	}
	t.Setenv("FIREROUTER_TEST_KEY", "new")
	if got := Get("FIREROUTER_TEST_KEY"); got != "new" {
		t.Fatalf("new value = %q, want new", got)
	}
}

func TestGetExplicitEmptyNewValueWins(t *testing.T) {
	t.Setenv("FIREROUTER_EMPTY_KEY", "")
	t.Setenv("CCA80_EMPTY_KEY", "legacy")
	if got := Get("FIREROUTER_EMPTY_KEY"); got != "" {
		t.Fatalf("explicit empty new value = %q, want empty", got)
	}
}
