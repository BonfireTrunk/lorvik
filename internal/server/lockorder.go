package server

import (
	"context"
	"fmt"
	"slices"

	"github.com/BonfireTrunk/lorvik/internal/domain"
)

// Row lock order.
//
// Write transactions run at READ COMMITTED and most updates check only a row
// version, so two requests that read the same rows both pass their checks and
// then write over each other. A request that writes cards locks the rows it
// decides on (Store.LockCard) before it reads them, and takes the locks in
// this one order, never the other way round:
//
//  1. the story of the card, and a story the card moves to, by id
//  2. the card the request is about: the question answered, the story closed
//     or dropped, the blocker of a new link, the card moved
//  3. every other card the request writes, by id: the cards the card blocks,
//     the children of a story that is dropped, the target of a link, a
//     decision that is replaced
//  4. the project row (card numbers, project edits)
//
// A request takes only the steps it needs, and a step is entered only once the
// earlier ones are held. The claim row of a card is taken after the card.
// Because a request that writes a child locks its story first, a story that is
// closed or dropped holds off every change to its children, and a child
// cannot be added to a story while it closes.
//
// A lock held on a card is held to the end of the transaction. What is read
// after a lock is read again, never taken from before it.

// lockCards locks the cards by ascending id and returns them as committed now.
func lockCards(ctx context.Context, tx Store, ids ...domain.ID) (map[domain.ID]domain.Card, error) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	out := make(map[domain.ID]domain.Card, len(ids))
	for _, id := range ids {
		c, err := tx.LockCard(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("lock card %s: %w", id, err)
		}
		out[id] = c
	}
	return out, nil
}

// loadCardLocked resolves a card as loadCard does, locking its story (and the
// story moveTo, when the card is to move to one) and then the card, and
// returns the card as committed after the locks. A card that moved to another
// story meanwhile is a version conflict: its locks would be out of order.
func (s *Service) loadCardLocked(ctx context.Context, tx Store, p Principal, slug string, number int64, moveTo *int64) (domain.Project, access, domain.Card, error) {
	proj, a, c, err := s.loadCard(ctx, tx, p, slug, number)
	if err != nil {
		return domain.Project{}, access{}, domain.Card{}, err
	}
	var stories []domain.ID
	if c.ParentID != nil {
		stories = append(stories, *c.ParentID)
	}
	if moveTo != nil && *moveTo > 0 {
		if target, terr := tx.GetCardByNumber(ctx, proj.ID, *moveTo); terr == nil {
			stories = append(stories, target.ID)
		}
	}
	if _, err := lockCards(ctx, tx, stories...); err != nil {
		return domain.Project{}, access{}, domain.Card{}, err
	}
	locked, err := lockCards(ctx, tx, c.ID)
	if err != nil {
		return domain.Project{}, access{}, domain.Card{}, err
	}
	fresh := locked[c.ID]
	if !sameParent(c.ParentID, fresh.ParentID) {
		return domain.Project{}, access{}, domain.Card{}, versionConflict(fresh.Version, fmt.Sprintf("card #%d changed while you were editing", c.Number))
	}
	return proj, a, fresh, nil
}

// loadCardAlone is loadCardLocked for a request that writes only the card and
// neither its story nor the cards it blocks.
func (s *Service) loadCardAlone(ctx context.Context, tx Store, p Principal, slug string, number int64) (domain.Project, access, domain.Card, error) {
	proj, a, c, err := s.loadCard(ctx, tx, p, slug, number)
	if err != nil {
		return domain.Project{}, access{}, domain.Card{}, err
	}
	locked, err := lockCards(ctx, tx, c.ID)
	if err != nil {
		return domain.Project{}, access{}, domain.Card{}, err
	}
	return proj, a, locked[c.ID], nil
}

// lockedCard locks one card and returns it as committed now.
func lockedCard(ctx context.Context, tx Store, id domain.ID) (domain.Card, error) {
	locked, err := lockCards(ctx, tx, id)
	return locked[id], err
}

func sameParent(a, b *domain.ID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// blockedBy lists the ids of the cards that blocker blocks, ascending.
func blockedBy(ctx context.Context, tx Store, blocker domain.Card) ([]domain.ID, error) {
	links, err := tx.ListCardLinks(ctx, blocker.ID)
	if err != nil {
		return nil, fmt.Errorf("list links of #%d: %w", blocker.Number, err)
	}
	var out []domain.ID
	for _, l := range links {
		if l.Kind == domain.LinkBlocks && l.FromCardID == blocker.ID {
			out = append(out, l.ToCardID)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// lockBlocked takes step 3's lock on every card the blocker blocks. A request
// that also creates a card (the project row, step 4) calls it first.
func lockBlocked(ctx context.Context, tx Store, blocker domain.Card) error {
	ids, err := blockedBy(ctx, tx, blocker)
	if err != nil {
		return err
	}
	_, err = lockCards(ctx, tx, ids...)
	return err
}
