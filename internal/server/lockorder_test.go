package server

import (
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
	"github.com/BonfireTrunk/lorvik/internal/domain"
)

func (e *testEnv) lockedCards() []domain.ID {
	e.t.Helper()
	e.fs.mu.Lock()
	defer e.fs.mu.Unlock()
	return slices.Clone(e.fs.lockLog)
}

func (e *testEnv) idOf(n int64) domain.ID {
	e.t.Helper()
	c, err := e.fs.GetCardByNumber(e.t.Context(), e.proj.ID, n)
	if err != nil {
		e.t.Fatal(err)
	}
	return c.ID
}

func TestAChildIsLockedAfterItsStory(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	story := e.story("s")
	child := e.child(story.Number, "c")
	e.fs.mu.Lock()
	e.fs.lockLog = nil
	e.fs.mu.Unlock()

	e.claim(agentSecret, child.Number)

	want := []domain.ID{e.idOf(story.Number), e.idOf(child.Number)}
	if got := e.lockedCards(); len(got) < 2 || !slices.Equal(got[:2], want) {
		t.Errorf("claim locked %v, want the story then the card %v", got, want)
	}
}

func TestAnAnswerLocksTheQuestionBeforeTheCardsItBlocksInOrder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := e.readyCard(agentSecret, "a")
	b := e.readyCard(agentSecret, "b")
	q := e.newCard(agentSecret, apitypes.CreateCard{Kind: "question", Title: "q", Blocks: []int64{b.Number, a.Number}})
	e.fs.mu.Lock()
	e.fs.lockLog = nil
	e.fs.mu.Unlock()

	call[apitypes.Card](e, userSecret, http.MethodPost, cardPathOf(q.Number, "/answer"), apitypes.AnswerCard{Version: q.Version, Answer: "yes"}, http.StatusOK)

	got := e.lockedCards()
	blocked := []domain.ID{e.idOf(a.Number), e.idOf(b.Number)}
	slices.Sort(blocked)
	want := append([]domain.ID{e.idOf(q.Number)}, blocked...)
	if len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
		t.Errorf("answer locked %v, want the question and then the cards it blocks by id: %v", got, want)
	}
}

func TestAConflictAfterTheLastMoveNamesTheCardsVersion(t *testing.T) {
	t.Parallel()
	err := rowsMoved(domain.Card{Number: 7, Version: 12})
	if !errors.Is(err, domain.ErrRowsMoved) || !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("err = %v, want it to ask for a retry and to be a version conflict after the last one", err)
	}
	if p := toProblem(err); p.Status != http.StatusConflict || p.CurrentVersion != 12 {
		t.Errorf("problem = %d with current version %d, want 409 and 12", p.Status, p.CurrentVersion)
	}
}
