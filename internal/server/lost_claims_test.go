package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
	"github.com/BonfireTrunk/lorvik/internal/domain"
)

// vaultEnv is a private project "vault" where the member sam holds one card
// and sam's agent holds another, each after a real claim.
type vaultEnv struct {
	*testEnv
	vault     domain.Project
	bot       domain.ActorRef
	botSecret string
	samCard   int64
	botCard   int64
}

func (e *vaultEnv) cardPath(n int64, suffix string) string {
	return "/projects/vault/cards/" + strconv.FormatInt(n, 10) + suffix
}

func newVaultEnv(t *testing.T) *vaultEnv {
	t.Helper()
	e := newEnv(t)
	secret, bot := e.memberAgentInPrivateProject("vault")
	v := &vaultEnv{testEnv: e, bot: bot, botSecret: secret}
	v.vault, _ = e.fs.GetProjectBySlug(context.Background(), e.org.ID, "vault")
	_, _ = e.fs.PutProjectMember(context.Background(), domain.ProjectMember{ProjectID: v.vault.ID, Actor: e.member, Role: domain.RoleMember, Status: domain.RecordActive, CreatedAt: t0, UpdatedAt: t0})
	mk := func(title string) int64 {
		return call[apitypes.Card](e, userSecret, http.MethodPost, "/projects/vault/cards", apitypes.CreateCard{Title: title, Status: "ready"}, http.StatusCreated).Number
	}
	v.samCard, v.botCard = mk("sam's secret work"), mk("bot's secret work")
	call[apitypes.Card](e, memberSecret, http.MethodPost, v.cardPath(v.samCard, "/claim"), apitypes.ClaimCard{}, http.StatusOK)
	call[apitypes.Card](e, secret, http.MethodPost, v.cardPath(v.botCard, "/claim"), apitypes.ClaimCard{}, http.StatusOK)
	return v
}

func (e *vaultEnv) held(n int64) bool {
	e.t.Helper()
	c, err := e.fs.GetCardByNumber(context.Background(), e.vault.ID, n)
	if err != nil {
		e.t.Fatal(err)
	}
	_, err = e.fs.GetClaim(context.Background(), c.ID)
	return err == nil
}

func (e *vaultEnv) status(n int64) string {
	return call[apitypes.Card](e.testEnv, userSecret, http.MethodGet, e.cardPath(n, ""), nil, http.StatusOK).Status
}

func (e *vaultEnv) wantReleased(t *testing.T, n int64, released bool) {
	t.Helper()
	wantStatus := "working"
	if released {
		wantStatus = "ready"
	}
	if got := e.status(n); got != wantStatus || e.held(n) == released {
		t.Errorf("card #%d is %s, claim held %t; want %s and claim held %t", n, got, e.held(n), wantStatus, !released)
	}
}

func TestAClaimIsReleasedWhenItsHolderLosesTheProjectOrTheRightToWork(t *testing.T) {
	t.Parallel()
	sam := func(e *vaultEnv) string { return e.member.ID.String() }
	for _, tc := range []struct {
		name         string
		end          func(e *vaultEnv)
		samReleased  bool
		botReleased  bool
		releaseEvent int
	}{
		{"removed from the project", func(e *vaultEnv) {
			e.do(userSecret, http.MethodDelete, "/projects/vault/members/user/"+sam(e), nil)
		}, true, true, 2},
		{"project role lowered below working", func(e *vaultEnv) {
			e.do(userSecret, http.MethodPut, "/projects/vault/members/user/"+sam(e), apitypes.PutMembership{Role: "viewer"})
		}, true, true, 2},
		{"removed from the org", func(e *vaultEnv) {
			e.do(userSecret, http.MethodDelete, "/members/user/"+sam(e), nil)
		}, true, true, 2},
		{"org role lowered, project role stays", func(e *vaultEnv) {
			e.do(userSecret, http.MethodPut, "/members/user/"+sam(e), apitypes.PutMembership{Role: "viewer"})
		}, false, false, 0},
		{"agent unbound", func(e *vaultEnv) {
			e.do(userSecret, http.MethodDelete, "/agents/"+e.bot.ID.String()+"/projects/vault", nil)
		}, false, true, 1},
		{"agent revoked", func(e *vaultEnv) {
			e.do(userSecret, http.MethodDelete, "/agents/"+e.bot.ID.String(), nil)
		}, false, true, 1},
		{"agent removed", func(e *vaultEnv) {
			e.do(userSecret, http.MethodPost, "/agents/"+e.bot.ID.String()+"/remove", nil)
		}, false, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newVaultEnv(t)
			tc.end(e)
			e.wantReleased(t, e.samCard, tc.samReleased)
			e.wantReleased(t, e.botCard, tc.botReleased)
			if n := e.countEvents(domain.EventCardReleased); n != tc.releaseEvent {
				t.Errorf("card.released events = %d, want %d", n, tc.releaseEvent)
			}
		})
	}
}

func TestAProjectMadePrivateReleasesTheClaimsOfThoseWhoLoseItAndKeepsTheRest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	samCard := e.claim(memberSecret, e.readyCard(userSecret, "sam's").Number)
	ownerCard := e.claim(userSecret, e.readyCard(userSecret, "owner's").Number)
	call[apitypes.Project](e, userSecret, http.MethodPatch, "/projects/lorvik", apitypes.UpdateProject{Visibility: new("private")}, http.StatusOK)
	if got := e.show(userSecret, samCard.Number); got.Status != "ready" {
		t.Errorf("card of the member who lost the project is %s, want ready", got.Status)
	}
	if got := e.show(userSecret, ownerCard.Number); got.Status != "working" {
		t.Errorf("card of the owner, who still sees every project, is %s, want working", got.Status)
	}
}

// A claim that outlives the access that took it (a release that raced, a row
// from before) is never shown to its holder.
func TestAHolderSeesNoClaimOnAProjectTheyCannotRead(t *testing.T) {
	t.Parallel()
	e := newVaultEnv(t)
	e.fs.mu.Lock()
	e.fs.pmembers[memberKey(e.vault.ID, e.member)].Status = domain.RecordRemoved
	e.fs.mu.Unlock()
	if !e.held(e.samCard) {
		t.Fatal("setup: the claim should still be there")
	}
	rec := e.do(memberSecret, http.MethodGet, "/inbox", nil, apitypes.HeaderHolding, "1")
	h, ok := heldOf(t, rec)
	if !ok || len(h.Cards) != 0 || h.More != 0 {
		t.Errorf("holding header = %+v, want empty", h)
	}
	if in := call[apitypes.Inbox](e.testEnv, memberSecret, http.MethodGet, "/inbox", nil, http.StatusOK); len(in.Claims)+len(in.ClaimsOtherSessions) != 0 {
		t.Errorf("inbox claims = %+v %+v, want none", in.Claims, in.ClaimsOtherSessions)
	}
}

func TestReleasingALostClaimLocksTheCardsInOrder(t *testing.T) {
	t.Parallel()
	e := newVaultEnv(t)
	e.fs.mu.Lock()
	e.fs.lockLog = nil
	e.fs.mu.Unlock()
	e.do(userSecret, http.MethodDelete, "/projects/vault/members/user/"+e.member.ID.String(), nil)
	got := e.lockedCards()
	want := []domain.ID{e.idIn(e.vault.ID, e.samCard), e.idIn(e.vault.ID, e.botCard)}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("locked %v, want the claimed cards by ascending id %v", got, want)
	}
}

func (e *vaultEnv) idIn(projectID domain.ID, n int64) domain.ID {
	c, err := e.fs.GetCardByNumber(context.Background(), projectID, n)
	if err != nil {
		e.t.Fatal(err)
	}
	return c.ID
}

// A chat that works through a grant of its own loses its claims with the grant,
// whether the owner takes it back or it runs out.
func TestAChatGrantsEndReleasesTheClaimsTakenThroughIt(t *testing.T) {
	t.Parallel()
	for _, tc := range []string{"taken back", "ran out"} {
		t.Run(tc, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.giveProjectRights(0)
			end := e.clock().Add(10 * time.Minute)
			path := "/agents/" + e.agent2.ID.String() + "/sessions/s1/projects/lorvik"
			call[apitypes.Agent](e, userSecret, http.MethodPut, path, apitypes.AgentSessionGrantBody{Rights: []string{"work"}, EndsAt: &end}, http.StatusOK)
			card := e.readyCard(userSecret, "through the grant")
			e.claimAs(agent2Secret, "lorvik", card.Number, "s1")
			if tc == "taken back" {
				e.do(userSecret, http.MethodDelete, path, nil)
			} else {
				e.advance(11 * time.Minute)
				if _, err := e.svc.endGrants(t.Context(), e.clock()); err != nil {
					t.Fatal(err)
				}
			}
			if got := e.show(userSecret, card.Number); got.Status != "ready" {
				t.Errorf("card is %s after the grant %s, want ready", got.Status, tc)
			}
		})
	}
}

func TestLoweringAnAgentsRightsInAProjectReleasesWhatItMayNoLongerWork(t *testing.T) {
	t.Parallel()
	e := newVaultEnv(t)
	e.do(userSecret, http.MethodPut, "/agents/"+e.bot.ID.String()+"/projects/vault", apitypes.PutMembership{Rights: []string{"ready"}})
	e.wantReleased(t, e.botCard, true)
	e.wantReleased(t, e.samCard, false)
}

func TestAnAgentWithAPendingOrgMembershipHasNoStanding(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if _, ok, err := e.svc.standingOf(t.Context(), e.fs, e.org.ID, e.agent2, "", e.proj); err != nil || !ok {
		t.Fatalf("project-bound agent: ok = %t, %v; want standing", ok, err)
	}
	_, _ = e.fs.PutMembership(t.Context(), domain.Membership{OrgID: e.org.ID, Actor: e.agent2, Role: domain.RoleViewer, Status: domain.RecordPending, CreatedAt: t0, UpdatedAt: t0})
	if _, ok, err := e.svc.standingOf(t.Context(), e.fs, e.org.ID, e.agent2, "", e.proj); err != nil || ok {
		t.Errorf("agent with a pending org membership: ok = %t, %v; want none, as the bearer path refuses it", ok, err)
	}
}

// A claim taken while a project edit was waiting is a retry for the request,
// never a conflict the caller sees.
func TestAClaimOnACardTheEditDidNotLockRunsTheRequestAgain(t *testing.T) {
	t.Parallel()
	e := newVaultEnv(t)
	e.fs.mu.Lock()
	e.fs.pmembers[memberKey(e.vault.ID, e.member)].Status = domain.RecordRemoved
	e.fs.mu.Unlock()
	err := e.svc.releaseClaimsInProject(t.Context(), e.fs, Principal{Actor: e.user, OrgID: e.org.ID}, e.vault, nil)
	if !errors.Is(err, domain.ErrRowsMoved) {
		t.Errorf("err = %v, want domain.ErrRowsMoved so the transaction runs again", err)
	}
}

func TestAProjectEditThatLeavesVisibilityAloneLocksNoCard(t *testing.T) {
	t.Parallel()
	e := newVaultEnv(t)
	e.fs.mu.Lock()
	e.fs.lockLog = nil
	e.fs.mu.Unlock()
	call[apitypes.Project](e.testEnv, userSecret, http.MethodPatch, "/projects/vault", apitypes.UpdateProject{Visibility: new("private"), Name: new("Vault")}, http.StatusOK)
	if got := e.lockedCards(); len(got) != 0 {
		t.Errorf("locked %v, want no card: visibility did not change", got)
	}
}

// The fake store runs a transaction once, so what the real one runs again
// shows as a conflict here.
func TestAProjectEditStartsOverWhenItsVisibilityChangedBeforeTheLock(t *testing.T) {
	t.Parallel()
	e := newVaultEnv(t)
	e.fs.mu.Lock()
	e.fs.beforeLockProject = func(id domain.ID) { e.fs.projects[id].Visibility = domain.VisibilityOrg }
	e.fs.lockLog = nil
	e.fs.mu.Unlock()
	toPrivate := apitypes.UpdateProject{Visibility: new("private")}
	call[problemError](e.testEnv, userSecret, http.MethodPatch, "/projects/vault", toPrivate, http.StatusConflict)
	if got := e.lockedCards(); len(got) != 0 {
		t.Fatalf("locked %v on the first attempt; the test needs one that saw no change", got)
	}
	call[apitypes.Project](e.testEnv, userSecret, http.MethodPatch, "/projects/vault", toPrivate, http.StatusOK)
	if got := e.lockedCards(); len(got) == 0 {
		t.Error("the second attempt made the project private without locking its claimed cards")
	}
}
