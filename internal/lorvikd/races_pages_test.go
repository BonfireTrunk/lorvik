//go:build integration

package lorvikd

import (
	"strings"
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
	"github.com/BonfireTrunk/lorvik/internal/server"
)

const pageA = "<!doctype html><html><body><p>one</p></body></html>"
const pageB = "<!doctype html><html><body><p>two</p></body></html>"

func TestAFullTextPageContinuesFromTheRankItWasOrderedBy(t *testing.T) {
	h := newHarness(t)
	for _, title := range []string{"alpha alpha alpha alpha", "alpha alpha", "alpha"} {
		h.create(h.alice, apitypes.CreateCard{Title: title, Status: "ready"})
	}
	first := h.card(1)
	g := h.hooks.arm("ListCards.after")
	var page apitypes.CardList
	list := h.async(func() error {
		var err error
		page, err = h.svc.ListCards(h.as(h.alice), "main", server.CardFilterQuery{Query: "alpha", Limit: 1}, "", false)
		return err
	})
	h.reach(g)
	if _, err := h.svc.UpdateCard(h.as(h.bob), "main", first.Number, apitypes.UpdateCard{Version: first.Version, Title: new("beta")}); err != nil {
		t.Fatal(err)
	}
	close(g.release)
	h.mustWait(list)
	if len(page.Items) != 1 || page.Next == "" {
		t.Fatalf("first page = %d items, next %q; want one item and a cursor", len(page.Items), page.Next)
	}

	next, err := h.svc.ListCards(h.as(h.alice), "main", server.CardFilterQuery{Query: "alpha", Limit: 10, Cursor: page.Next}, "", false)
	if err != nil || len(next.Items) != 2 {
		t.Errorf("second page = %d items, %v; want the two cards that still match and were never shown", len(next.Items), err)
	}
}

func TestAPageIsSentWithTheVersionItBelongsTo(t *testing.T) {
	h := newHarness(t)
	card := h.create(h.alice, apitypes.CreateCard{Title: "t", Status: "ready", Page: pageA})
	g := h.hooks.arm("GetCardPage.before")
	var got apitypes.HTMLPage
	read := h.async(func() error {
		var err error
		got, err = h.svc.GetCardPage(h.as(h.alice), "main", card.Number)
		return err
	})
	h.reach(g)
	if _, err := h.svc.UpdateCard(h.as(h.bob), "main", card.Number, apitypes.UpdateCard{Version: card.Version, Page: new(pageB)}); err != nil {
		t.Fatal(err)
	}
	close(g.release)
	h.mustWait(read)

	newer := h.card(card.Number).Version
	switch {
	case strings.Contains(got.HTML, "one") && got.Version == card.Version:
	case strings.Contains(got.HTML, "two") && got.Version == newer:
	default:
		t.Errorf("page %q sent as version %d; the card went from version %d to %d", got.HTML, got.Version, card.Version, newer)
	}
}
