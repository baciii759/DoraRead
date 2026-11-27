package main

import "testing"

func TestValidateStateAcceptsAndValidatesHighlights(t *testing.T) {
	anchor := map[string]any{"quote": "highlighted text", "prefix": "", "suffix": "", "start": float64(12)}
	state := func(highlights any) Object {
		return Object{"comments": []any{}, "bookmarks": []any{}, "highlights": highlights, "scroll": float64(0)}
	}
	if err := validateState(state([]any{map[string]any{"id": "h1", "anchor": anchor, "createdAt": float64(1)}})); err != nil {
		t.Fatalf("valid highlight rejected: %v", err)
	}
	if err := validateState(state([]any{map[string]any{"id": "", "anchor": anchor, "createdAt": float64(1)}})); err == nil {
		t.Fatal("highlight without id was accepted")
	}
	if err := validateState(state([]any{map[string]any{"id": "h2", "anchor": map[string]any{"quote": ""}, "createdAt": float64(1)}})); err == nil {
		t.Fatal("highlight without a valid anchor was accepted")
	}
	if err := validateState(state([]any{map[string]any{"id": "h3", "anchor": anchor}})); err == nil {
		t.Fatal("highlight without createdAt was accepted")
	}
	if err := validateState(Object{"comments": []any{}, "bookmarks": []any{}, "scroll": float64(0)}); err != nil {
		t.Fatalf("state saved before highlights existed was rejected: %v", err)
	}
}
