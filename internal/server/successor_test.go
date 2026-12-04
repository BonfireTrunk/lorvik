package server

import (
	"net/http"
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
)

func TestARetiredDecisionNamesTheSuccessorThatRetiredIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	old := e.decision(userSecret, "old", "done")
	propose := func(title string) apitypes.Card {
		return e.newCard(memberSecret, apitypes.CreateCard{Kind: "decision", Title: title, Body: "## Context\n\nc\n\n## Decision\n\nd\n", Supersedes: &old.Number})
	}
	b, c := propose("b"), propose("c")

	e.move(userSecret, b.Number, apitypes.TransitionCard{Status: "done"})
	e.move(userSecret, c.Number, apitypes.TransitionCard{Status: "done"})

	got := call[apitypes.Card](e, userSecret, http.MethodGet, cardPathOf(old.Number, ""), nil, http.StatusOK)
	if got.Status != "dropped" || got.Decision.SupersededBy == nil || *got.Decision.SupersededBy != b.Number {
		t.Errorf("old = %s superseded by %v, want dropped by #%d, whose acceptance retired it", got.Status, got.Decision.SupersededBy, b.Number)
	}
}
