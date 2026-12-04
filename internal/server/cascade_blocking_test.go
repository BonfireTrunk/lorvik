package server

import (
	"net/http"
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
)

func TestDroppingAStoryDropsChildrenThatBlockEachOther(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.story("Abandoned")
	first := e.newCard(agentSecret, apitypes.CreateCard{Title: "first", Status: "ready", Parent: &s.Number, Priority: "high"})
	second := e.child(s.Number, "second")
	call[apitypes.Card](e, userSecret, http.MethodPost, cardPathOf(first.Number, "/links"), apitypes.LinkCards{Kind: "blocks", To: second.Number}, http.StatusOK)
	if got := e.show(userSecret, second.Number); got.Status != "waiting" {
		t.Fatalf("second = %s, want waiting behind the first", got.Status)
	}

	e.move(userSecret, s.Number, apitypes.TransitionCard{Status: "dropped", DropReason: "obsolete", Cascade: true})

	for _, n := range []int64{first.Number, second.Number} {
		if got := e.show(userSecret, n); got.Status != "dropped" {
			t.Errorf("child #%d = %s, want dropped with its story", n, got.Status)
		}
	}
}

func TestDroppingAStoryReleasesACardOutsideItThatItsChildBlocked(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.story("Abandoned")
	inside := e.child(s.Number, "inside")
	outside := e.readyCard(agentSecret, "outside")
	call[apitypes.Card](e, userSecret, http.MethodPost, cardPathOf(inside.Number, "/links"), apitypes.LinkCards{Kind: "blocks", To: outside.Number}, http.StatusOK)

	e.move(userSecret, s.Number, apitypes.TransitionCard{Status: "dropped", DropReason: "obsolete", Cascade: true})

	if got := e.show(userSecret, outside.Number); got.Status != "ready" {
		t.Errorf("outside = %s, want ready once its only blocker was dropped", got.Status)
	}
}

func TestTransitionToWorkingRefusesACardAnOpenQuestionBlocks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	task := e.readyCard(agentSecret, "t")
	e.claim(agentSecret, task.Number)
	q := e.newCard(userSecret, apitypes.CreateCard{Kind: "question", Title: "q", Blocks: []int64{task.Number}})
	if got := e.show(agentSecret, task.Number); got.Status != "waiting" {
		t.Fatalf("task = %s, want waiting", got.Status)
	}

	p := e.moveFails(agentSecret, task.Number, apitypes.TransitionCard{Status: "working"}, http.StatusConflict)

	if got := e.show(agentSecret, task.Number); got.Status != "waiting" {
		t.Errorf("task = %s after the refused move, want waiting", got.Status)
	}
	if p.Detail == "" {
		t.Errorf("problem = %+v, want the blocker named", p)
	}
	_ = q
}
