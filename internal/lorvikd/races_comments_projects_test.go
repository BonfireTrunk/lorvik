//go:build integration

package lorvikd

import (
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
)

func TestACommentIsOrderedBeforeALaterSeenMark(t *testing.T) {
	h := newHarness(t)
	task := h.create(h.alice, apitypes.CreateCard{Title: "t", Status: "ready"})
	g := h.hooks.arm("AddComment.after")
	comment := h.async(func() error {
		_, err := h.svc.CreateComment(h.as(h.alice), "main", task.Number, "hello", "")
		return err
	})
	h.reach(g)
	mark := h.async(func() error { return h.svc.MarkCardSeen(h.as(h.bob), "main", task.Number) })
	if queued := h.settle(mark); !queued {
		t.Error("a seen mark finished while a comment on the card was uncommitted: its id could outrank a comment that becomes visible after it")
	}
	close(g.release)
	h.mustWait(comment)
	h.mustWait(mark)
}

func TestTwoProjectEditsKeepBoth(t *testing.T) {
	h := newHarness(t)
	g := h.hooks.arm("UpdateProject.before")
	lease := h.async(func() error {
		_, err := h.svc.UpdateProject(h.as(h.alice), "main", apitypes.UpdateProject{Lease: new("1h")})
		return err
	})
	h.reach(g)
	rename := h.async(func() error {
		_, err := h.svc.UpdateProject(h.as(h.bob), "main", apitypes.UpdateProject{Name: new("Renamed")})
		return err
	})
	h.settle(rename)
	close(g.release)
	h.mustWait(lease)
	h.mustWait(rename)

	p, err := testStore.GetProject(t.Context(), h.proj.ID)
	if err != nil || p.Name != "Renamed" || p.Lease.String() != "1h0m0s" {
		t.Errorf("project = %q lease %v, %v; want the new name and the new lease", p.Name, p.Lease, err)
	}
}
