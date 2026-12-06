package main

import "testing"

func TestEnvironmentSupportsCurrentAndLegacyPrefixes(t *testing.T) {
	t.Setenv("DORAREAD_EXAMPLE_SETTING", "current")
	t.Setenv("FOLIO_EXAMPLE_SETTING", "legacy")
	if value := environment("EXAMPLE_SETTING"); value != "current" {
		t.Fatalf("current environment value was ignored: %q", value)
	}
	t.Setenv("DORAREAD_EXAMPLE_SETTING", "")
	if value := environment("EXAMPLE_SETTING"); value != "legacy" {
		t.Fatalf("legacy environment fallback was ignored: %q", value)
	}
}
