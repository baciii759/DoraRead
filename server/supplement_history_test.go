package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestSupplementHistoryKeepsOrderAndDeduplicates(t *testing.T) {
	turns := []SupplementTurn{
		{Question: "q1", Answer: "a1"},
		{Question: "q2", Answer: "a2"},
		{Question: "q1", Answer: "a1"},
		{Question: "q3", Answer: " "},
	}
	got := supplementHistory(turns, SupplementTurn{Question: "q4", Answer: "a4"})
	if len(got) != 3 || got[0].Question != "q1" || got[1].Question != "q2" || got[2].Question != "q4" {
		t.Fatalf("unexpected history: %#v", got)
	}
}

func TestSupplementHistoryKeepsNewestTurnsWithinBudget(t *testing.T) {
	turns := make([]SupplementTurn, 0, 40)
	for index := 0; index < 40; index++ {
		turns = append(turns, SupplementTurn{Question: fmt.Sprintf("q%d", index), Answer: strings.Repeat("x", 10000)})
	}
	got := supplementHistory(turns, SupplementTurn{})
	total := 0
	for _, turn := range got {
		total += len(turn.Question) + len(turn.Answer)
	}
	if total > maxSupplementHistoryBytes {
		t.Fatalf("history uses %d bytes, want at most %d", total, maxSupplementHistoryBytes)
	}
	if len(got) >= len(turns) || got[len(got)-1].Question != "q39" {
		t.Fatalf("expected the newest turns to survive, got %d turns ending with %q", len(got), got[len(got)-1].Question)
	}
}
