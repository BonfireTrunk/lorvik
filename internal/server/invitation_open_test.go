package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
	"github.com/BonfireTrunk/lorvik/internal/domain"
)

// invitedEnv has the admin invite "friend" as a reviewer into the test org.
func invitedEnv(t *testing.T) (*ghEnv, domain.ActorRef) {
	t.Helper()
	e := newGHEnv(t, "")
	e.gh.add(ghUser{ID: 3001, Login: "friend"}, "tok-friend", "")
	m := e.invite(t, "friend", "reviewer")
	u, _ := e.userByLogin("friend")
	if m.Status != "pending" {
		t.Fatalf("invite = %+v, want pending", m)
	}
	return e, u.Ref()
}

func (e *ghEnv) friendEnters(t *testing.T, want int) {
	t.Helper()
	e.problemOrToken(t, apitypes.GitHubLogin{AccessToken: "tok-friend", Org: e.org.ID.String()}, want)
}

func (e *ghEnv) problemOrToken(t *testing.T, in apitypes.GitHubLogin, want int) {
	t.Helper()
	if rec := e.do("", http.MethodPost, "/login/github", in); rec.Code != want {
		t.Fatalf("sign-in naming the org = %d, want %d: %s", rec.Code, want, rec.Body)
	}
}

func TestAnInvitationEndsWithItsSendersPlace(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		end  func(e *ghEnv)
	}{
		{"sender removed", func(e *ghEnv) {
			e.do(userSecret, http.MethodDelete, "/members/user/"+e.admin.ID.String(), nil)
		}},
		{"sender lowered to member", func(e *ghEnv) {
			e.do(userSecret, http.MethodPut, "/members/user/"+e.admin.ID.String(), apitypes.PutMembership{Role: "member"})
		}},
		{"sender deletes the account", func(e *ghEnv) {
			e.do(ghAdminSecret, http.MethodDelete, "/me", apitypes.DeleteMe{Confirm: "ada"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e, friend := invitedEnv(t)
			tc.end(e)
			if m, _ := e.fs.GetMembership(context.Background(), e.org.ID, friend); m.Status != domain.RecordRemoved {
				t.Errorf("invitation = %+v, want it withdrawn", m)
			}
			e.friendEnters(t, http.StatusForbidden)
		})
	}
}

func TestLoweringASenderWithdrawsOnlyTheRolesTheyCanNoLongerGive(t *testing.T) {
	t.Parallel()
	e, friend := invitedEnv(t)
	e.gh.add(ghUser{ID: 3002, Login: "pal"}, "tok-pal", "")
	// The admin was an owner when they invited pal as an admin.
	e.do(userSecret, http.MethodPut, "/members/user/"+e.admin.ID.String(), apitypes.PutMembership{Role: "owner"})
	e.do(ghAdminSecret, http.MethodPost, "/members/invite", apitypes.Invite{Login: "pal", Role: "admin"})
	pal, _ := e.userByLogin("pal")
	e.do(userSecret, http.MethodPut, "/members/user/"+e.admin.ID.String(), apitypes.PutMembership{Role: "admin"})
	if m, _ := e.fs.GetMembership(context.Background(), e.org.ID, pal.Ref()); m.Status != domain.RecordRemoved {
		t.Errorf("admin invitation = %+v, want it withdrawn", m)
	}
	if m, _ := e.fs.GetMembership(context.Background(), e.org.ID, friend); m.Status != domain.RecordPending {
		t.Errorf("reviewer invitation = %+v, want it kept", m)
	}
}

func TestAcceptingChecksTheSenderAgain(t *testing.T) {
	t.Parallel()
	e, _ := invitedEnv(t)
	// The sender's row changes without the usual withdrawal, as a crash or an older version could leave it.
	_, _ = e.fs.PutMembership(context.Background(), domain.Membership{OrgID: e.org.ID, Actor: e.admin, Role: domain.RoleMember, Status: domain.RecordActive, CreatedAt: t0, UpdatedAt: t0})
	e.friendEnters(t, http.StatusForbidden)
}

func TestAnInvitationEndsAfterFourteenDaysAndCanBeSentAgain(t *testing.T) {
	t.Parallel()
	e, friend := invitedEnv(t)
	e.advance(domain.InvitationTTL - time.Minute)
	if got := e.members(t); !got[friend.ID.String()] {
		t.Fatal("invitation missing from the members list a minute before it ends")
	}
	e.advance(time.Minute)
	if got := e.members(t); got[friend.ID.String()] {
		t.Error("expired invitation still listed for admins")
	}
	if actors := call[apitypes.Actors](e.testEnv, ghAdminSecret, http.MethodGet, "/actors?id="+friend.ID.String(), nil, http.StatusOK); len(actors.Users) != 0 {
		t.Errorf("expired invitation names the person: %+v", actors.Users)
	}
	signIn := call[apitypes.TokenCreated](e.testEnv, "", http.MethodPost, "/login/github", apitypes.GitHubLogin{AccessToken: "tok-friend", Choose: true}, http.StatusCreated)
	if orgs := call[apitypes.SignInOrgs](e.testEnv, signIn.Secret, http.MethodGet, "/login/orgs", nil, http.StatusOK); len(orgs.Orgs) != 0 {
		t.Errorf("expired invitation listed in the sign-in choice: %+v", orgs.Orgs)
	}

	e.friendEnters(t, http.StatusForbidden)
	if m, _ := e.fs.GetMembership(context.Background(), e.org.ID, friend); m.Status == domain.RecordActive {
		t.Fatalf("expired invitation accepted: %+v", m)
	}
	e.invite(t, "friend", "member")
	e.friendEnters(t, http.StatusCreated)
}

func (e *ghEnv) members(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, m := range call[apitypes.MemberList](e.testEnv, ghAdminSecret, http.MethodGet, "/members?all=true", nil, http.StatusOK).Items {
		out[m.Actor.ID] = true
	}
	return out
}
