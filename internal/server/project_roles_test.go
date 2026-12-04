package server

import (
	"net/http"
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
	"github.com/BonfireTrunk/lorvik/internal/domain"
)

// A project role stops at reviewer and project manage needs an org admin, so
// whoever grants a project role grants less than their own: the org's rule that
// nobody gives a role above their own holds without a second check.
func TestNoOneGrantsAProjectRoleAboveTheirOwn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.seedUser("amy", domain.RoleAdmin)
	const adminSecret = "lvk_u_amy-secret"
	e.seedToken(adminSecret, admin, domain.ScopeWrite, t0.Add(domain.DefaultTokenTTL))
	path := "/projects/lorvik/members/user/" + e.member.ID.String()

	for _, role := range []string{"admin", "owner"} {
		for _, secret := range []string{adminSecret, userSecret} {
			e.problem(secret, http.MethodPut, path, apitypes.PutMembership{Role: role}, http.StatusUnprocessableEntity)
		}
	}
	call[apitypes.ProjectMember](e, adminSecret, http.MethodPut, path, apitypes.PutMembership{Role: "reviewer"}, http.StatusOK)

	// Below an org admin nobody manages a project, so nobody grants in it.
	reviewer := e.seedUser("rey", domain.RoleReviewer)
	const reviewerSecret = "lvk_u_rey-secret"
	e.seedToken(reviewerSecret, reviewer, domain.ScopeWrite, t0.Add(domain.DefaultTokenTTL))
	e.problem(reviewerSecret, http.MethodPut, path, apitypes.PutMembership{Role: "viewer"}, http.StatusForbidden)
}
