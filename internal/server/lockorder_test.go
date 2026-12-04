package server

import (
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
	e := newEnv(t)
	from, to := e.story("from"), e.story("to")
	child := e.child(from.Number, "c")
	childID, toID := e.idOf(child.Number), e.idOf(to.Number)
	// The fake store runs a transaction once, so this is the last attempt: the
	// card moves between the first read and its lock.
	e.fs.mu.Lock()
	e.fs.beforeLock = func(id domain.ID) {
		if id == childID {
			e.fs.cards[id].ParentID, e.fs.cards[id].Version = &toID, child.Version+5
		}
	}
	e.fs.mu.Unlock()

	p := call[problemError](e, agentSecret, http.MethodPost, cardPathOf(child.Number, "/claim"), apitypes.ClaimCard{}, http.StatusConflict)
	if p.CurrentVersion != child.Version+5 {
		t.Errorf("conflict names version %d, want the locked card's %d", p.CurrentVersion, child.Version+5)
	}
}
