package server

import (
	"net/http"
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
)

func TestANumericNoteSlugOpensItsNote(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	n := call[apitypes.Note](e, agentSecret, http.MethodPost, "/notes", apitypes.CreateNote{Project: "lorvik", Slug: "2026", Title: "the year", Body: "b", Page: pageOne}, http.StatusCreated)

	for _, path := range []string{"/notes/2026?project=lorvik", "/notes/2026/page?project=lorvik", "/notes/2026/revisions?project=lorvik"} {
		rec := e.do(agentSecret, http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200: %s", path, rec.Code, rec.Body)
		}
	}
	got := call[apitypes.Note](e, agentSecret, http.MethodGet, "/notes/"+n.ID, nil, http.StatusOK)
	if got.Slug != "2026" {
		t.Errorf("note by id = %q, want slug 2026", got.Slug)
	}
}

func TestANoteIdWithoutAProjectStillOpensItsNote(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	n := call[apitypes.Note](e, agentSecret, http.MethodPost, "/notes", apitypes.CreateNote{Project: "lorvik", Slug: "plain", Title: "t", Body: "b"}, http.StatusCreated)
	call[apitypes.Note](e, agentSecret, http.MethodGet, "/notes/"+n.ID, nil, http.StatusOK)
	e.problem(agentSecret, http.MethodGet, "/notes/5000000", nil, http.StatusNotFound)
}
