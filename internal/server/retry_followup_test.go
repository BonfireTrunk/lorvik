package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
	"github.com/BonfireTrunk/lorvik/internal/domain"
)

// secretBlocksGlobal makes a card of a private project block a global card
// that the member made: the member may start it but cannot see the blocker.
func secretBlocksGlobal(e *testEnv) (global apitypes.Card, secretTitle string) {
	e.t.Helper()
	secretTitle = "the private blocker"
	call[apitypes.Project](e, userSecret, http.MethodPost, "/projects", apitypes.CreateProject{Slug: "secret", Name: "Secret", Visibility: "private"}, http.StatusCreated)
	global = call[apitypes.Card](e, memberSecret, http.MethodPost, "/projects/global/cards", apitypes.CreateCard{Title: "org-wide", Status: "ready"}, http.StatusCreated)
	hidden := call[apitypes.Card](e, userSecret, http.MethodPost, "/projects/secret/cards", apitypes.CreateCard{Title: secretTitle, Status: "ready"}, http.StatusCreated)
	call[apitypes.Card](e, userSecret, http.MethodPost, "/projects/secret/cards/"+itoa(hidden.Number)+"/links",
		apitypes.LinkCards{Kind: "blocks", To: global.Number, Project: "global"}, http.StatusOK)
	return global, secretTitle
}

func TestARefusedStartDoesNotNameABlockerInAProjectTheCallerCannotSee(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	global, secret := secretBlocksGlobal(e)
	path := "/projects/global/cards/" + itoa(global.Number)

	claim := e.problem(memberSecret, http.MethodPost, path+"/claim", apitypes.ClaimCard{}, http.StatusConflict)
	move := e.problem(memberSecret, http.MethodPost, path+"/transition", apitypes.TransitionCard{Version: global.Version + 1, Status: "working"}, http.StatusConflict)

	for name, pr := range map[string]apitypes.Problem{"claim": claim, "transition": move} {
		if strings.Contains(pr.Detail, secret) || strings.Contains(pr.Detail, "#1:") {
			t.Errorf("%s detail = %q, want no title or number of the private card", name, pr.Detail)
		}
		if !strings.Contains(pr.Detail, "blocked") {
			t.Errorf("%s detail = %q, want it to say the card is blocked", name, pr.Detail)
		}
	}
	owner := e.problem(userSecret, http.MethodPost, path+"/claim", apitypes.ClaimCard{}, http.StatusConflict)
	if !strings.Contains(owner.Detail, secret) {
		t.Errorf("owner detail = %q, want the blocker named for someone who sees its project", owner.Detail)
	}
}

func TestDroppingAStoryWhoseOwnChildBlocksItCascades(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.newCard(userSecret, apitypes.CreateCard{Kind: "story", Title: "Blocked by its own child", Status: "ready"})
	child := e.child(s.Number, "child")
	call[apitypes.Card](e, userSecret, http.MethodPost, cardPathOf(child.Number, "/links"), apitypes.LinkCards{Kind: "blocks", To: s.Number}, http.StatusOK)
	if got := e.show(userSecret, s.Number); got.Status != "waiting" {
		t.Fatalf("story = %s, want waiting behind its child", got.Status)
	}

	e.move(userSecret, s.Number, apitypes.TransitionCard{Status: "dropped", DropReason: "obsolete", Cascade: true})

	for _, n := range []int64{s.Number, child.Number} {
		if got := e.show(userSecret, n); got.Status != "dropped" {
			t.Errorf("#%d = %s, want dropped", n, got.Status)
		}
	}
}

func TestAStoryThatAnOpenCardBlocksDoesNotStartBecauseAChildDid(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.story("s")
	child := e.child(s.Number, "child")
	blocker := e.readyCard(agentSecret, "blocker")
	call[apitypes.Card](e, userSecret, http.MethodPost, cardPathOf(blocker.Number, "/links"), apitypes.LinkCards{Kind: "blocks", To: s.Number}, http.StatusOK)
	e.claim(agentSecret, child.Number)

	if got := e.show(userSecret, child.Number); got.Status != "working" {
		t.Errorf("child = %s, want its own claim to succeed", got.Status)
	}
	if got := e.show(userSecret, s.Number); got.Status == "working" {
		t.Errorf("story = working, want it left alone while a card blocks it")
	}
}

func TestUnlinkingABlocksLinkIntoAnotherProjectNeedsWriteThere(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	mine := e.newCard(agent2Secret, apitypes.CreateCard{Title: "mine", Status: "ready"})
	global := call[apitypes.Card](e, userSecret, http.MethodPost, "/projects/global/cards", apitypes.CreateCard{Title: "org-wide", Status: "ready"}, http.StatusCreated)
	call[apitypes.Card](e, userSecret, http.MethodPost, cardPathOf(mine.Number, "/links"), apitypes.LinkCards{Kind: "blocks", To: global.Number, Project: "global"}, http.StatusOK)

	e.problem(agent2Secret, http.MethodDelete, cardPathOf(mine.Number, "/links/blocks/"+itoa(global.Number)+"?project=global"), nil, http.StatusForbidden)

	if got := call[apitypes.Card](e, userSecret, http.MethodGet, "/projects/global/cards/"+itoa(global.Number), nil, http.StatusOK); got.Status != "waiting" {
		t.Errorf("global card = %s, want it still waiting: the caller may not write there", got.Status)
	}
}

func TestABlankQueryPagesInTheOrdinaryOrder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, title := range []string{"a", "b", "c"} {
		e.readyCard(agentSecret, title)
	}

	first := call[apitypes.CardList](e, userSecret, http.MethodGet, "/projects/lorvik/cards?q=%20%20&limit=1", nil, http.StatusOK)
	if len(first.Items) != 1 || first.Next == "" {
		t.Fatalf("first page = %d items, next %q", len(first.Items), first.Next)
	}
	rest := call[apitypes.CardList](e, userSecret, http.MethodGet, "/projects/lorvik/cards?q=%20%20&limit=10&cursor="+first.Next, nil, http.StatusOK)
	if len(rest.Items) != 2 {
		t.Errorf("second page = %d items, want the other two: a blank q is no query", len(rest.Items))
	}
}

func TestANumericNoteSlugInABodyResolvesAsASlug(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	n := call[apitypes.Note](e, userSecret, http.MethodPost, "/notes", apitypes.CreateNote{Project: "lorvik", Slug: "12345678901", Title: "numeric", Body: "b"}, http.StatusCreated)

	links, err := e.svc.resolveRefs(context.Background(), e.fs, e.org.ID, &e.proj.ID, domain.SubjectCard, e.ids.New(), domain.ParseRefs("[[note:12345678901]] [[note:lorvik/12345678901]]"))
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].TargetID.String() != n.ID {
		t.Errorf("resolved = %+v, want the note whose slug is that number", links)
	}
}
