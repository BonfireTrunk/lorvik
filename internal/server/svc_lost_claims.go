package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/BonfireTrunk/lorvik/internal/domain"
)

// Every change that can take away someone's standing in a project calls one of
// the two functions here, inside the transaction that makes the change, once
// the change is written: the org role or place, the project role, an agent's
// binding, status or chat grants, a project made private. A claim is kept
// only while its holder may still work the card (PermCardWrite), as the
// holder stands then; the others are released as the sweeper releases a lapsed
// claim: the claim goes, a working card returns to ready, and the card's
// project hears of it.

// releaseClaimsOfActors releases the claims of the actors, and of the agents
// owned by those who are users, that their holders may no longer work. p is
// who made the change and the actor of the events.
func (s *Service) releaseClaimsOfActors(ctx context.Context, tx Store, p Principal, actors ...domain.ActorRef) error {
	who := slices.Clone(actors)
	if slices.ContainsFunc(actors, func(a domain.ActorRef) bool { return a.Kind == domain.ActorUser }) {
		agents, err := tx.ListAgents(ctx, p.OrgID, true)
		if err != nil {
			return fmt.Errorf("list agents: %w", err)
		}
		for _, ag := range agents {
			if slices.Contains(actors, domain.ActorRef{Kind: domain.ActorUser, ID: ag.CreatedBy}) {
				who = append(who, ag.Ref())
			}
		}
	}
	var claims []domain.Claim
	for _, a := range who {
		cs, err := tx.ListClaimsByActor(ctx, p.OrgID, a)
		if err != nil {
			return fmt.Errorf("list claims: %w", err)
		}
		claims = append(claims, cs...)
	}
	return s.releaseLostClaims(ctx, tx, p, claims, nil)
}

// releaseClaimsInProject is releaseClaimsOfActors for a change to the project
// itself. locked are the cards the request already holds locks on: a claim
// on any other card is a version conflict, since taking its lock now would be
// out of order (lockorder.go).
func (s *Service) releaseClaimsInProject(ctx context.Context, tx Store, p Principal, proj domain.Project, locked []domain.ID) error {
	claims, err := tx.ListClaimsByProject(ctx, proj.ID)
	if err != nil {
		return fmt.Errorf("list claims: %w", err)
	}
	return s.releaseLostClaims(ctx, tx, p, claims, func(id domain.ID) bool { return slices.Contains(locked, id) })
}

// lockClaimedCards locks the cards with a claim in the project, their stories
// first (lockorder.go), and returns their ids. A request that changes the
// project row calls it before taking that row, for releaseClaimsInProject.
func lockClaimedCards(ctx context.Context, tx Store, projectID domain.ID) ([]domain.ID, error) {
	claims, err := tx.ListClaimsByProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("list claims: %w", err)
	}
	ids := make([]domain.ID, len(claims))
	for i, cl := range claims {
		ids[i] = cl.CardID
	}
	if _, err := lockWithStories(ctx, tx, ids); err != nil {
		return nil, err
	}
	return ids, nil
}

// lockWithStories locks the stories of the cards, then the cards, each by
// ascending id, and returns the cards as committed now, with the cards as they
// were read before the locks. A card that moved to another story meanwhile is
// a version conflict: its locks would be out of order.
func lockWithStories(ctx context.Context, tx Store, ids []domain.ID) (map[domain.ID]domain.Card, error) {
	before, err := tx.GetCards(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load claimed cards: %w", err)
	}
	var stories []domain.ID
	for _, c := range before {
		if c.ParentID != nil {
			stories = append(stories, *c.ParentID)
		}
	}
	if _, err := lockCards(ctx, tx, stories...); err != nil {
		return nil, err
	}
	fresh, err := lockCards(ctx, tx, ids...)
	if err != nil {
		return nil, err
	}
	for _, c := range before {
		if f, ok := fresh[c.ID]; ok && !sameParent(c.ParentID, f.ParentID) {
			return nil, versionConflict(f.Version, fmt.Sprintf("card #%d changed while its claim was being released", c.Number))
		}
	}
	return fresh, nil
}

// releaseLostClaims releases the claims among claims that are live and whose
// holder may no longer work the card. A non-nil locked says which cards the
// request holds locks on already, and a lost claim on another is a conflict.
// Locks follow lockorder.go: the stories of the cards, then the cards, both
// by ascending id.
func (s *Service) releaseLostClaims(ctx context.Context, tx Store, p Principal, claims []domain.Claim, locked func(domain.ID) bool) error {
	now := s.now()
	projects := map[domain.ID]domain.Project{}
	var lost []domain.Claim
	for _, cl := range claims {
		if cl.Expired(now) {
			continue
		}
		proj, ok := projects[cl.ProjectID]
		if !ok {
			var err error
			if proj, err = tx.GetProject(ctx, cl.ProjectID); err != nil {
				return fmt.Errorf("load project of claim: %w", err)
			}
			projects[cl.ProjectID] = proj
		}
		a, ok, err := s.standingOf(ctx, tx, p.OrgID, cl.Actor, cl.Session, proj)
		if err != nil {
			return err
		}
		if !ok || !a.can(domain.PermCardWrite) {
			lost = append(lost, cl)
		}
	}
	if len(lost) == 0 {
		return nil
	}
	if locked != nil {
		for _, cl := range lost {
			if !locked(cl.CardID) {
				return versionConflict(0, "a card was claimed while the project was being changed")
			}
		}
	}
	cards := make([]domain.ID, len(lost))
	for i, cl := range lost {
		cards[i] = cl.CardID
	}
	fresh, err := lockWithStories(ctx, tx, cards)
	if err != nil {
		return err
	}
	for _, cl := range lost {
		if err := s.releaseLost(ctx, tx, p, cl, fresh[cl.CardID], now); err != nil {
			return err
		}
	}
	return nil
}

// releaseLost settles one lost claim with its card locked: skipped when the
// claim is no longer the one listed.
func (s *Service) releaseLost(ctx context.Context, tx Store, p Principal, listed domain.Claim, c domain.Card, now time.Time) error {
	cur, err := tx.GetClaim(ctx, listed.CardID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load claim: %w", err)
	}
	if cur.Actor != listed.Actor || cur.Session != listed.Session {
		return nil
	}
	if err := tx.DeleteClaim(ctx, c.ID); err != nil {
		return fmt.Errorf("release claim on #%d: %w", c.Number, err)
	}
	if c.Released(now) {
		if c, err = tx.UpdateCard(ctx, c, c.Version); err != nil {
			return fmt.Errorf("return #%d to ready: %w", c.Number, err)
		}
	}
	pl := payload(c.Title, "status", c.Status.String(), "reason", "access ended")
	if !cur.OwnedBy(p.Actor, p.Session) {
		pl["released_from"] = toActor(cur.Actor)
		if cur.Session != "" {
			pl["released_from_session"] = cur.Session
		}
	}
	return s.emitP(ctx, tx, p, &c.ProjectID, domain.EventCardReleased, cardSubject(c), pl)
}

// readableClaims keeps the claims on cards in projects the caller can read. A
// claim is released when its holder's access ends; until then, and for a
// request that races the release, a card of a project the holder cannot read
// shows neither its title nor its project.
func (s *Service) readableClaims(ctx context.Context, p Principal, claims []domain.Claim) ([]domain.Claim, error) {
	return filterSeen(ctx, s.sightOf(s.store, p), claims, func(cl domain.Claim) *domain.ID { return &cl.ProjectID })
}
