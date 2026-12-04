//go:build integration

package lorvikd

import (
	"errors"
	"strings"
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
	"github.com/BonfireTrunk/lorvik/internal/domain"
	"github.com/BonfireTrunk/lorvik/internal/server"
)

func (h *harness) create(p server.Principal, in apitypes.CreateCard) apitypes.Card {
	h.t.Helper()
	c, err := h.svc.CreateCard(h.as(p), "main", in, "")
	if err != nil {
		h.t.Fatalf("create %q: %v", in.Title, err)
	}
	return c
}

func (h *harness) card(n int64) domain.Card {
	h.t.Helper()
	c, err := testStore.GetCardByNumber(h.t.Context(), h.proj.ID, n)
	if err != nil {
		h.t.Fatalf("load card #%d: %v", n, err)
	}
	return c
}

func (h *harness) mustWait(j *job) {
	h.t.Helper()
	if err := h.wait(j); err != nil {
		h.t.Errorf("request failed: %v", err)
	}
}

func TestARenewalDoesNotRestoreAClaimThatWasReleasedAndTaken(t *testing.T) {
	h := newHarness(t)
	task := h.create(h.alice, apitypes.CreateCard{Title: "t", Status: "ready"})
	if _, err := h.svc.Claim(h.as(h.alice), "main", task.Number, 0, ""); err != nil {
		t.Fatal(err)
	}
	g := h.hooks.arm("GetClaim.after")
	renew := h.async(func() error {
		_, err := h.svc.Renew(h.as(h.alice), "main", task.Number, 0, "")
		return err
	})
	h.reach(g)
	takeover := h.async(func() error {
		if _, err := h.svc.Release(h.as(h.alice), "main", task.Number, 0); err != nil {
			return err
		}
		_, err := h.svc.Claim(h.as(h.bob), "main", task.Number, 0, "")
		return err
	})
	h.settle(takeover)
	close(g.release)
	// Renewing first, or finding that the claim is gone, are the two outcomes.
	if err := h.wait(renew); err != nil && !errors.Is(err, domain.ErrNotClaimant) {
		t.Errorf("renewal failed with %v, want it to succeed or find the claim gone", err)
	}
	h.mustWait(takeover)

	cl, err := testStore.GetClaim(t.Context(), h.card(task.Number).ID)
	if err != nil || cl.Actor != h.bob.Actor {
		t.Errorf("claim = %+v, %v; want the one bob took, not the renewal's", cl, err)
	}
}

func TestAStoryDoesNotCloseWhileAnOpenCardIsAddedToIt(t *testing.T) {
	h := newHarness(t)
	story := h.create(h.alice, apitypes.CreateCard{Kind: "story", Title: "s", Status: "ready"})
	task := h.create(h.alice, apitypes.CreateCard{Title: "t", Status: "ready"})
	g := h.hooks.arm("ListChildren.after")
	closer := h.async(func() error {
		_, err := h.svc.Transition(h.as(h.alice), "main", story.Number, apitypes.TransitionCard{Version: story.Version, Status: "done", Fold: &apitypes.Fold{None: true}}, "")
		return err
	})
	h.reach(g)
	attach := h.async(func() error {
		_, err := h.svc.UpdateCard(h.as(h.alice), "main", task.Number, apitypes.UpdateCard{Version: task.Version, Parent: &story.Number})
		return err
	})
	h.settle(attach)
	close(g.release)
	// The attachment is applied before the story closes, or refused because it closed.
	if err := h.wait(attach); err != nil && !strings.Contains(err.Error(), "closed") {
		t.Errorf("attaching failed with %v, want it to succeed or be refused as the story being closed", err)
	}
	h.mustWait(closer)

	s, c := h.card(story.Number), h.card(task.Number)
	if s.Status == domain.StatusDone && c.ParentID != nil && *c.ParentID == s.ID && c.Status.Open() {
		t.Errorf("story #%d is done and holds #%d, which is %s", s.Number, c.Number, c.Status)
	}
}

func TestTwoAnswersToTheQuestionsOfOneCardReadyIt(t *testing.T) {
	h := newHarness(t)
	task := h.create(h.alice, apitypes.CreateCard{Title: "t", Status: "ready"})
	a := h.create(h.alice, apitypes.CreateCard{Kind: "question", Title: "a", Blocks: []int64{task.Number}})
	b := h.create(h.alice, apitypes.CreateCard{Kind: "question", Title: "b", Blocks: []int64{task.Number}})
	if got := h.card(task.Number); got.Status != domain.StatusWaiting {
		t.Fatalf("task = %s, want waiting", got.Status)
	}
	g := h.hooks.arm("ListBlockers.after")
	first := h.async(func() error {
		_, _, err := h.svc.Answer(h.as(h.alice), "main", a.Number, apitypes.AnswerCard{Version: a.Version, Answer: "a"})
		return err
	})
	h.reach(g)
	second := h.async(func() error {
		_, _, err := h.svc.Answer(h.as(h.bob), "main", b.Number, apitypes.AnswerCard{Version: b.Version, Answer: "b"})
		return err
	})
	h.settle(second)
	close(g.release)
	h.mustWait(first)
	h.mustWait(second)

	if got := h.card(task.Number); got.Status != domain.StatusReady {
		t.Errorf("task = %s after both questions were answered, want ready", got.Status)
	}
}

func TestALinkAddedWhileItsQuestionIsAnsweredDoesNotParkTheTarget(t *testing.T) {
	h := newHarness(t)
	task := h.create(h.alice, apitypes.CreateCard{Title: "t", Status: "ready"})
	q := h.create(h.alice, apitypes.CreateCard{Kind: "question", Title: "q"})
	g := h.hooks.arm("AddCardLink.before")
	link := h.async(func() error {
		_, err := h.svc.LinkCards(h.as(h.alice), "main", q.Number, apitypes.LinkCards{Kind: "blocks", To: task.Number})
		return err
	})
	h.reach(g)
	answer := h.async(func() error {
		_, _, err := h.svc.Answer(h.as(h.bob), "main", q.Number, apitypes.AnswerCard{Version: q.Version, Answer: "yes"})
		return err
	})
	h.settle(answer)
	close(g.release)
	h.mustWait(link)
	h.mustWait(answer)

	if got := h.card(task.Number); got.Status != domain.StatusReady {
		t.Errorf("task = %s, want ready: its question was answered, so nothing holds it", got.Status)
	}
}
