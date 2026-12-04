//go:build integration

package lorvikd

import (
	"errors"
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
	"github.com/BonfireTrunk/lorvik/internal/domain"
)

func TestOpposingBlocksLinksAtTheSameMomentBothAnswer(t *testing.T) {
	h := newHarness(t)
	a := h.create(h.alice, apitypes.CreateCard{Title: "a", Status: "ready"})
	b := h.create(h.alice, apitypes.CreateCard{Title: "b", Status: "ready"})
	aID := h.card(a.Number).ID
	// The first link stops once it holds A; the second takes B and queues for
	// A; when the first goes on it asks for B, and the two wait on each other.
	g := h.hooks.arm("LockCard.after:" + aID.String())
	first := h.async(func() error {
		_, err := h.svc.LinkCards(h.as(h.alice), "main", a.Number, apitypes.LinkCards{Kind: "blocks", To: b.Number})
		return err
	})
	h.reach(g)
	second := h.async(func() error {
		_, err := h.svc.LinkCards(h.as(h.bob), "main", b.Number, apitypes.LinkCards{Kind: "blocks", To: a.Number})
		return err
	})
	if queued := h.settle(second); !queued {
		t.Fatal("the second link did not queue behind the first")
	}
	close(g.release)
	h.mustWait(first)
	h.mustWait(second)

	links, err := testStore.ListCardLinks(t.Context(), aID)
	if err != nil || len(links) != 2 {
		t.Errorf("links of A = %d, %v; want both of them", len(links), err)
	}
}

func TestAnUnversionedClaimSucceedsWhenTheCardMovesToAnotherStoryMeanwhile(t *testing.T) {
	h := newHarness(t)
	one := h.create(h.alice, apitypes.CreateCard{Kind: "story", Title: "one", Status: "ready"})
	two := h.create(h.alice, apitypes.CreateCard{Kind: "story", Title: "two", Status: "ready"})
	task := h.create(h.alice, apitypes.CreateCard{Title: "t", Status: "ready", Parent: &one.Number})
	g := h.hooks.arm("GetCardByNumber.after")
	claim := h.async(func() error {
		_, err := h.svc.Claim(h.as(h.bob), "main", task.Number, 0, "")
		return err
	})
	h.reach(g)
	if _, err := h.svc.UpdateCard(h.as(h.alice), "main", task.Number, apitypes.UpdateCard{Version: task.Version, Parent: &two.Number}); err != nil {
		t.Fatal(err)
	}
	close(g.release)
	h.mustWait(claim)

	got := h.card(task.Number)
	if got.Status != domain.StatusWorking || got.ParentID == nil || *got.ParentID != h.card(two.Number).ID {
		t.Errorf("task = %s in story %v, want working in the second story", got.Status, got.ParentID)
	}
}

func TestTwoAcceptedSuccessorsOfOneDecisionAtTheSameMomentCannotBothStand(t *testing.T) {
	h := newHarness(t)
	body := "## Context\n\nc\n\n## Decision\n\nd\n"
	old := h.create(h.alice, apitypes.CreateCard{Kind: "decision", Title: "old", Status: "done", Body: body})
	g := h.hooks.arm("CreateCard.before")
	first := h.async(func() error {
		_, err := h.svc.CreateCard(h.as(h.alice), "main", apitypes.CreateCard{Kind: "decision", Title: "one", Status: "done", Body: body, Supersedes: &old.Number}, "")
		return err
	})
	h.reach(g)
	second := h.async(func() error {
		_, err := h.svc.CreateCard(h.as(h.bob), "main", apitypes.CreateCard{Kind: "decision", Title: "two", Status: "done", Body: body, Supersedes: &old.Number}, "")
		return err
	})
	h.settle(second)
	close(g.release)
	e1, e2 := h.wait(first), h.wait(second)

	// The first request holds the predecessor's lock, so the second is the
	// one refused, and refused as a validation error on supersedes.
	if e1 != nil {
		t.Errorf("first request = %v, want it to succeed", e1)
	}
	if ve, ok := errors.AsType[*domain.ValidationError](e2); !ok || ve.Field != "supersedes" {
		t.Errorf("second request = %v, want a validation error on supersedes", e2)
	}
	if got := h.card(old.Number); got.Status != domain.StatusDropped || got.DropReason != domain.DropSuperseded {
		t.Errorf("predecessor = %s (%v), want dropped as superseded by the first successor", got.Status, got.DropReason)
	}
	done := 0
	for n := int64(1); n <= 3; n++ {
		if c, err := testStore.GetCardByNumber(t.Context(), h.proj.ID, n); err == nil && c.Kind == domain.KindDecision && c.Status == domain.StatusDone {
			done++
		}
	}
	if done != 1 {
		t.Errorf("%d accepted decisions stand, want exactly one successor and the old one retired", done)
	}
}

func TestAnUnchangedNotePageDoesNotAcknowledgeAVersionThatNeverHeldIt(t *testing.T) {
	h := newHarness(t)
	n, err := h.svc.CreateNote(h.as(h.alice), apitypes.CreateNote{Project: "main", Slug: "n", Title: "n", Page: pageA})
	if err != nil {
		t.Fatal(err)
	}
	g := h.hooks.arm("GetNotePage.before")
	same := h.async(func() error {
		_, err := h.svc.UpdateNote(h.as(h.alice), "main", "n", apitypes.UpdateNote{Version: n.Version, Page: new(pageB)})
		return err
	})
	h.reach(g)
	if _, err := h.svc.UpdateNote(h.as(h.bob), "main", "n", apitypes.UpdateNote{Version: n.Version, Page: new(pageB)}); err != nil {
		t.Fatal(err)
	}
	close(g.release)

	if err := h.wait(same); !errors.Is(err, domain.ErrVersionConflict) {
		t.Errorf("unchanged-page shortcut = %v, want a version conflict: the note had left that version", err)
	}
}

func TestBulkMarkingRepliesSeenKeepsACommentThatIsStillUncommitted(t *testing.T) {
	h := newHarness(t)
	x := h.create(h.alice, apitypes.CreateCard{Title: "x", Status: "ready"})
	y := h.create(h.alice, apitypes.CreateCard{Title: "y", Status: "ready"})
	for _, n := range []int64{x.Number, y.Number} {
		if err := h.svc.MarkCardSeen(h.as(h.bob), "main", n); err != nil {
			t.Fatal(err)
		}
	}
	comment := func(n int64, body string) error {
		_, err := h.svc.CreateComment(h.as(h.alice), "main", n, body, "")
		return err
	}
	if err := comment(x.Number, "x first"); err != nil {
		t.Fatal(err)
	}
	g := h.hooks.arm("AddComment.after")
	late := h.async(func() error { return comment(x.Number, "x second") })
	h.reach(g)
	// Newer than the comment still uncommitted on x: marking x by the newest
	// comment of the whole list would hide it.
	if err := comment(y.Number, "y first"); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.MarkRepliesSeen(h.as(h.bob), "main"); err != nil {
		t.Fatal(err)
	}
	close(g.release)
	h.mustWait(late)

	replies, err := h.svc.ListReplies(h.as(h.bob), "main", "", 10)
	if err != nil || len(replies.Items) != 1 {
		t.Fatalf("replies = %d, %v; want only the card with the comment that landed after the mark", len(replies.Items), err)
	}
	if r := replies.Items[0]; r.Card.Number != x.Number || r.Unseen != 1 || r.Comment.Body != "x second" {
		t.Errorf("reply = card #%d, %d unseen, %q; want #%d, 1 unseen, \"x second\": the earlier comments were marked seen", r.Card.Number, r.Unseen, r.Comment.Body, x.Number)
	}
}

func TestTwoProfileEditsKeepBothFields(t *testing.T) {
	h := newHarness(t)
	g := h.hooks.arm("UpdateUser.before")
	name := h.async(func() error {
		_, err := h.svc.UpdateMe(h.as(h.alice), apitypes.UpdateUser{Name: new("Renamed")})
		return err
	})
	h.reach(g)
	email := h.async(func() error {
		_, err := h.svc.UpdateMe(h.as(h.alice), apitypes.UpdateUser{Email: new("new@example.org")})
		return err
	})
	h.settle(email)
	close(g.release)
	h.mustWait(name)
	h.mustWait(email)

	u, err := testStore.GetUser(t.Context(), h.alice.Actor.ID)
	if err != nil || u.Name != "Renamed" || u.Email != "new@example.org" {
		t.Errorf("user = %q %q, %v; want the new name and the new email", u.Name, u.Email, err)
	}
}
