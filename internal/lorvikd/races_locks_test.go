//go:build integration

package lorvikd

import (
	"testing"
	"time"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
	"github.com/BonfireTrunk/lorvik/internal/domain"
)

// twoAcquires starts two acquires of one name by one chat; the first stops after it has read the lock, the second
// runs as far as it can (queued behind the first on a lapsed row, or through on a name nobody holds) and then the
// first goes on.
func (h *harness) twoAcquires(name string) (first, second apitypes.Lock) {
	h.t.Helper()
	p := h.alice
	p.Session = "chat-one"
	acquire := func() (apitypes.Lock, error) {
		return h.svc.AcquireLock(h.as(p), name, apitypes.AcquireLock{Purpose: "work", TTLSeconds: 600})
	}
	var l1, l2 apitypes.Lock
	g := h.hooks.arm("GetLock.after")
	j1 := h.async(func() (err error) { l1, err = acquire(); return err })
	h.reach(g)
	j2 := h.async(func() (err error) { l2, err = acquire(); return err })
	h.settle(j2)
	close(g.release)
	h.mustWait(j1)
	h.mustWait(j2)
	return l1, l2
}

func (h *harness) liveLocks(name string) []domain.Lock {
	h.t.Helper()
	all, err := testStore.ListLocks(h.t.Context(), h.org.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []domain.Lock
	for _, l := range all {
		if l.Name == name {
			out = append(out, l)
		}
	}
	return out
}

func TestTwoTakeoversOfALapsedLockByOneChatBothSucceedAndShareOneLease(t *testing.T) {
	h := newHarness(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	old := domain.Lock{ID: gen.New(), OrgID: h.org.ID, Name: "gen", Holder: h.alice.Actor, Session: "chat-one", Purpose: "lapsed",
		AcquiredAt: now.Add(-2 * time.Minute), ExpiresAt: now.Add(-time.Minute)}
	if err := testStore.InsertLock(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	first, second := h.twoAcquires("gen")
	if first.ID != second.ID || first.ID == old.ID.String() {
		t.Errorf("leases = %s and %s (lapsed %s), want one new lease shared by both calls", first.ID, second.ID, old.ID)
	}
	if rows := h.liveLocks("gen"); len(rows) != 1 || rows[0].ID.String() != first.ID {
		t.Errorf("rows = %+v, want the one new lease", rows)
	}
}

func TestTwoFirstAcquiresOfOneNameByOneChatBothSucceedAndShareOneLease(t *testing.T) {
	h := newHarness(t)
	first, second := h.twoAcquires("fresh")
	if first.ID != second.ID {
		t.Errorf("leases = %s and %s, want one lease shared by both calls", first.ID, second.ID)
	}
	if rows := h.liveLocks("fresh"); len(rows) != 1 {
		t.Errorf("rows = %+v, want one", rows)
	}
}
