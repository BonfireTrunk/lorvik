package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
	"github.com/BonfireTrunk/lorvik/internal/cli/cmdutil"
	"github.com/BonfireTrunk/lorvik/internal/client"
)

// authSeen records the bearer each request used.
type authSeen struct {
	mu   sync.Mutex
	list []string
}

func (a *authSeen) wrap(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.list = append(a.list, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		a.mu.Unlock()
		h(w, r)
	}
}

func (a *authSeen) all() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.list...)
}

// otherProcessRotates builds the client as the harness does and then, as
// another command would between this process's start and its next request,
// saves a successor (or another sign-in) into the config file.
func otherProcessRotates(h *harness, t *testing.T, srvURL string, saved map[string]string) {
	h.f.Client = func() (*client.Client, error) {
		h.setConfigFromHandler(t, saved)
		return client.New(srvURL, oldSecret)
	}
}

func followRoutes(seen *authSeen) map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/v1/inbox":  seen.wrap(reply(200, apitypes.Inbox{Cursor: "9", Events: []apitypes.Event{wakeEvent("8", 42)}})),
		"GET /api/v1/events": reply(200, apitypes.EventList{Items: []apitypes.Event{plainEvent("5", 5)}}),
		"GET /api/v1/actors": reply(200, fixtureActors()),
	}
}

func TestAFollowerUnderAPersonsTokenSendsTheSuccessorAnotherProcessSaved(t *testing.T) {
	t.Parallel()
	seen := &authSeen{}
	srv := serve(t, followRoutes(seen))
	h := newHarness(t, srv)
	h.useToken(srv, false)
	otherProcessRotates(h, t, srv.URL, map[string]string{"token": newSecret})
	if err := h.run(t, "inbox", "--follow", "--once"); err != nil {
		t.Fatal(err)
	}
	if got := seen.all(); len(got) == 0 || got[0] != newSecret {
		t.Errorf("bearers = %v, want the saved successor on the first read", got)
	}
}

func TestAWatchUnderAPersonsTokenOpensItsStreamWithTheSavedSuccessor(t *testing.T) {
	t.Parallel()
	seen := &authSeen{}
	srv := serve(t, map[string]http.HandlerFunc{
		"GET /api/v1/events/stream": seen.wrap(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			sseEvent(w, apitypes.Event{ID: "2", Type: "card.comment", Actor: claude, Subject: apitypes.Subject{Type: "card", Number: 42}})
			<-r.Context().Done()
		}),
		"GET /api/v1/actors": reply(200, apitypes.Actors{}),
	})
	h := newHarness(t, srv)
	h.useToken(srv, false)
	otherProcessRotates(h, t, srv.URL, map[string]string{"token": newSecret})
	if err := h.run(t, "watch", "42", "-p", "demo"); err != nil {
		t.Fatal(err)
	}
	if got := seen.all(); len(got) == 0 || got[0] != newSecret {
		t.Errorf("bearers = %v, want the saved successor on the stream", got)
	}
}

func TestATokenFromTheEnvironmentIsLeftAlone(t *testing.T) {
	t.Parallel()
	seen := &authSeen{}
	srv := serve(t, followRoutes(seen))
	h := newHarness(t, srv)
	h.useToken(srv, true)
	otherProcessRotates(h, t, srv.URL, map[string]string{"token": newSecret})
	if err := h.run(t, "inbox", "--follow", "--once"); err != nil {
		t.Fatal(err)
	}
	if got := seen.all(); len(got) == 0 || got[0] != oldSecret {
		t.Errorf("bearers = %v, want LORVIK_TOKEN's own token: nothing saves its successor", got)
	}
}

func TestAFollowerAndAWatchEndWhenTheSignInChanged(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"inbox", "--follow", "--once"}, {"watch", "42", "-p", "demo"}} {
		seen := &authSeen{}
		routes := followRoutes(seen)
		routes["GET /api/v1/events/stream"] = seen.wrap(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		srv := serve(t, routes)
		h := newHarness(t, srv)
		h.useToken(srv, false)
		otherProcessRotates(h, t, srv.URL, map[string]string{"token": "lvk_u_other", "login_id": "someone-else"})
		err := h.run(t, args...)
		if cmdutil.ExitCode(err) != cmdutil.ExitUnauthorized || err == nil || !strings.Contains(err.Error(), "sign-in changed") {
			t.Errorf("%v: err = %v, want exit 5 saying the sign-in changed", args, err)
		}
		for _, b := range seen.all() {
			if b != "" && b != oldSecret || b == "lvk_u_other" {
				t.Errorf("%v: bearers %v include the other sign-in's token", args, seen.all())
			}
		}
	}
}

// rotatingInbox answers the first inbox read with no wake event and a rotated
// token, and later ones with a wake event; its stream makes the follower read
// again. atRotation runs before the first answer is sent.
func rotatingInbox(seen *authSeen, successor string, atRotation func()) map[string]http.HandlerFunc {
	routes := followRoutes(seen)
	var reads atomic.Int32
	routes["GET /api/v1/inbox"] = seen.wrap(func(w http.ResponseWriter, r *http.Request) {
		if reads.Add(1) > 1 {
			reply(200, apitypes.Inbox{Cursor: "9", Events: []apitypes.Event{wakeEvent("8", 42)}})(w, r)
			return
		}
		atRotation()
		w.Header().Set(apitypes.HeaderToken, successor)
		reply(200, apitypes.Inbox{Cursor: "6"})(w, r)
	})
	routes["GET /api/v1/events/stream"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sseEvent(w, wakeEvent("8", 42))
		<-r.Context().Done()
	}
	return routes
}

func TestAFollowerThatTookUpASuccessorSavesTheNextRotation(t *testing.T) {
	t.Parallel()
	const third = "lvk_u_CCCCCCCCCCCCCCCCCCCCCCCCCC"
	seen := &authSeen{}
	srv := serve(t, rotatingInbox(seen, third, func() {}))
	h := newHarness(t, srv)
	h.useToken(srv, false)
	h.setConfig(t, map[string]string{"api_url": srv.URL})
	otherProcessRotates(h, t, srv.URL, map[string]string{"token": newSecret})
	if err := h.run(t, "inbox", "--follow", "--once"); err != nil {
		t.Fatal(err)
	}
	if got, want := seen.all(), []string{newSecret, third}; !slices.Equal(got, want) {
		t.Errorf("bearers = %v, want the saved successor and then its own successor %v", got, want)
	}
	if got := h.configMap(t)["token"]; got != third {
		t.Errorf("the config holds %q, want the last successor %q", got, third)
	}
}

func TestAFollowerKeepsASuccessorThatCouldNotBeSaved(t *testing.T) {
	t.Parallel()
	seen := &authSeen{}
	var h *harness
	srv := serve(t, rotatingInbox(seen, newSecret, func() {
		// A directory in the lock file's place: the config can be read and not
		// written.
		lock := filepath.Join(h.xdg, "lorvik", "config.toml.lock")
		_ = os.Remove(lock)
		if err := os.Mkdir(lock, 0o700); err != nil {
			t.Error(err)
		}
	}))
	h = newHarness(t, srv)
	h.useToken(srv, false)
	if err := h.run(t, "inbox", "--follow", "--once"); err != nil {
		t.Fatal(err)
	}
	if got := h.configMap(t)["token"]; got != oldSecret {
		t.Fatalf("the config holds %q; the test needs a rotation that could not be saved", got)
	}
	if got, want := seen.all(), []string{oldSecret, newSecret}; !slices.Equal(got, want) {
		t.Errorf("bearers = %v, want %v: never back to the replaced token", got, want)
	}
}

func TestServerTextOnStderrAndPageSourceOnATerminalAreCleaned(t *testing.T) {
	t.Parallel()
	f, _, errOut := newFollower(t, map[string]http.HandlerFunc{}, "5")
	delay := time.Millisecond
	if _, err := f.pause(t.Context(), &client.APIError{Status: 503, Title: "server said \x1b]0;pwned\x07 no\u202e"}, time.Now(), &delay); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(errOut.String(), "\x1b\x07\u202e") {
		t.Errorf("retry line %q carries terminal codes", errOut.String())
	}

	page := apitypes.HTMLPage{HTML: "<p>\x1b[2Jhi\u202e</p>"}
	srv := serve(t, map[string]http.HandlerFunc{"GET /api/v1/projects/demo/cards/42/page": reply(200, page)})
	tty := newHarness(t, srv)
	tty.streams.SetTTY(false, true)
	if err := tty.run(t, "-p", "demo", "show", "42", "--page"); err != nil {
		t.Fatal(err)
	}
	if got := tty.out.String(); got != "<p>[2Jhi</p>" {
		t.Errorf("to a terminal: %q, want the source without what a terminal acts on", got)
	}
	pipe := newHarness(t, srv)
	if err := pipe.run(t, "-p", "demo", "show", "42", "--page"); err != nil {
		t.Fatal(err)
	}
	if pipe.out.String() != page.HTML {
		t.Errorf("to a pipe: %q, want it byte for byte", pipe.out.String())
	}
}
