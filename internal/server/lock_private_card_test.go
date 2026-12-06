package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
	"github.com/BonfireTrunk/lorvik/internal/domain"
)

func TestALockNamingACardOfAProjectTheReaderCannotSeeShowsNeitherProjectNorCard(t *testing.T) {
	t.Parallel()
	e := newVaultEnv(t)
	e.lockUsers()
	card := e.samCard
	in := apitypes.AcquireLock{Purpose: "private gate", Project: "vault", Card: &card}
	e.acquire(userSecret, "gate", "", in).created(t)

	hidden := func(what string, l apitypes.Lock) {
		t.Helper()
		if l.Name != "gate" || l.Purpose != "private gate" {
			t.Errorf("%s: lock = %+v, want the lock itself visible", what, l)
		}
		if l.Card != nil || l.Project != "" {
			t.Errorf("%s: lock names card %v in project %q, want neither", what, l.Card, l.Project)
		}
	}
	list := call[apitypes.LockList](e.testEnv, reviewerSecret, http.MethodGet, "/locks", nil, http.StatusOK).Items
	if len(list) != 1 {
		t.Fatalf("locks = %+v, want the one lock", list)
	}
	hidden("list", list[0])
	inbox := call[apitypes.Inbox](e.testEnv, reviewerSecret, http.MethodGet, "/inbox", nil, http.StatusOK).Locks
	if len(inbox) != 1 {
		t.Fatalf("inbox locks = %+v, want the one lock", inbox)
	}
	hidden("inbox", inbox[0])
	seen := 0
	for _, ev := range call[apitypes.EventList](e.testEnv, reviewerSecret, http.MethodGet, "/events", nil, http.StatusOK).Items {
		if ev.Type != domain.EventLockAcquired.String() {
			continue
		}
		seen++
		if strings.Contains(string(ev.Payload), `"card"`) {
			t.Errorf("event %s payload %s names the card", ev.Type, ev.Payload)
		}
	}
	if seen != 1 {
		t.Errorf("lock.acquired events read = %d, want 1", seen)
	}

	own := call[apitypes.LockList](e.testEnv, userSecret, http.MethodGet, "/locks", nil, http.StatusOK).Items
	if len(own) != 1 || own[0].Card == nil || *own[0].Card != card || own[0].Project != "vault" {
		t.Errorf("owner's list = %+v, want the card and the project", own)
	}
}

func TestAnOlderLockEventWithACardNumberIsServedWithoutIt(t *testing.T) {
	t.Parallel()
	got := withoutCard([]byte(`{"name":"gate","card":7,"ttl":600}`))
	if strings.Contains(string(got), "card") || !strings.Contains(string(got), `"name":"gate"`) {
		t.Errorf("payload = %s, want the name kept and the card dropped", got)
	}
}
