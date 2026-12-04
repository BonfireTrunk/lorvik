package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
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

// setConfigFromHandler changes the config from an HTTP handler goroutine,
// where a failure is reported without ending the goroutine.
func (h *harness) setConfigFromHandler(t *testing.T, kv map[string]string) {
	t.Helper()
	if err := UpdateUserConfig(func(k string) string { return h.env[k] }, kv); err != nil {
		t.Error(err)
	}
}

// A rotation answer that arrives after another terminal signed in to another
// server must not put the successor token beside that server's URL.
func TestLateRotationDoesNotReplaceAnotherSignIn(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		moved map[string]string
	}{
		{"another sign-in", map[string]string{"api_url": "http://other.example:9", "token": "lvk_u_OTHER"}},
		{"another server for the same token", map[string]string{"api_url": "http://other.example:9"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var h *harness
			srv := serve(t, map[string]http.HandlerFunc{
				"GET /api/v1/me": func(w http.ResponseWriter, r *http.Request) {
					if err := UpdateUserConfig(func(k string) string { return h.env[k] }, tt.moved); err != nil {
						t.Error(err)
					}
					w.Header().Set(apitypes.HeaderToken, newSecret)
					reply(200, apitypes.Me{Actor: ana})(w, r)
				},
				"GET /api/v1/actors": reply(200, fixtureActors()),
			})
			h = newHarness(t, srv)
			h.useToken(srv, false)
			if err := h.run(t, "me"); err != nil {
				t.Fatal(err)
			}
			cfg := h.configMap(t)
			if cfg["token"] == newSecret {
				t.Errorf("config = %v, the late successor replaced the other sign-in", cfg)
			}
			if !strings.Contains(h.errOut.String(), "not saved") {
				t.Errorf("stderr = %q, want a notice that the rotated token was not saved", h.errOut.String())
			}
		})
	}
}

// Sign-in saves the server the token was issued by, even when the repo
// binding names another one while the exchange runs.
func TestLoginSavesTheServerThatIssuedTheToken(t *testing.T) {
	t.Parallel()
	var h *harness
	srv := serve(t, map[string]http.HandlerFunc{
		"POST /api/v1/login": func(w http.ResponseWriter, r *http.Request) {
			if err := os.WriteFile(filepath.Join(h.cwd, bindingFile), []byte("api_url = \"http://other.example:9\"\n"), 0o600); err != nil {
				t.Error(err)
			}
			reply(201, apitypes.TokenCreated{Token: apitypes.Token{Prefix: "lvk_u_NEW"}, Secret: "lvk_u_NEWsecret"})(w, r)
		},
	})
	h = newHarness(t, nil)
	h.env["LORVIK_PASSWORD"] = "pw"
	write(t, filepath.Join(h.cwd, bindingFile), "api_url = \""+srv.URL+"\"\n")
	write(t, filepath.Join(h.xdg, "lorvik", "config.toml"), "api_url = \""+srv.URL+"\"\ntoken = \"lvk_u_old\"\n")
	if err := h.run(t, "login", "ana"); err != nil {
		t.Fatal(err)
	}
	cfg := h.configMap(t)
	if cfg["api_url"] != srv.URL || cfg["token"] != "lvk_u_NEWsecret" {
		t.Errorf("config = %v, want the token beside the server that issued it (%s)", cfg, srv.URL)
	}
}

// A new sign-in of the same human login, as another org, makes the harness
// agent renew from it instead of acting on in the old org.
func TestNewSignInRenewsTheHarnessAgent(t *testing.T) {
	t.Parallel()
	s := &agentServer{t: t, join: apitypes.JoinResult{Project: "p", Status: "member"}}
	h := newAgentHarness(t, s)
	if err := h.run(t, "ls"); err != nil {
		t.Fatalf("first run: %v\n%s", err, h.errOut.String())
	}
	if err := h.run(t, "login", "--token", "lvk_u_orgB"); err != nil {
		t.Fatalf("login: %v", err)
	}
	s.signInAs("lvk_u_orgB")
	n := len(s.rec.calls())
	if err := h.run(t, "ls"); err != nil {
		t.Fatalf("run after sign-in: %v\n%s", err, h.errOut.String())
	}
	calls := paths(s.rec.calls()[n:])
	if !slices.ContainsFunc(calls, func(c string) bool { return c == "POST /api/v1/agents" || c == "POST /api/v1/tokens" }) {
		t.Errorf("calls = %v, want the agent made again from the new sign-in", calls)
	}
}

// Signing in again with the secret already saved keeps the agent.
func TestStoringTheSameTokenAgainKeepsTheHarnessAgent(t *testing.T) {
	t.Parallel()
	s := &agentServer{t: t, join: apitypes.JoinResult{Project: "p", Status: "member"}}
	h := newAgentHarness(t, s)
	if err := h.run(t, "login", "--token", humanToken); err != nil {
		t.Fatal(err)
	}
	if err := h.run(t, "ls"); err != nil {
		t.Fatal(err)
	}
	if err := h.run(t, "login", "--token", humanToken); err != nil {
		t.Fatal(err)
	}
	n := len(s.rec.calls())
	if err := h.run(t, "ls"); err != nil {
		t.Fatal(err)
	}
	if got := paths(s.rec.calls()[n:]); !slices.Equal(got, []string{"GET /api/v1/projects/p/cards"}) {
		t.Errorf("calls = %v, want only the list", got)
	}
}

// The human login's rotated successor, delivered while the agent is made or
// renewed, is saved.
func TestHumanTokenRotatedDuringAgentRenewalIsSaved(t *testing.T) {
	t.Parallel()
	s := &agentServer{t: t, join: apitypes.JoinResult{Project: "p", Status: "member"}, rotateLogin: "lvk_u_successor"}
	h := newAgentHarness(t, s)
	if err := h.run(t, "ls"); err != nil {
		t.Fatalf("run: %v\n%s", err, h.errOut.String())
	}
	if got := h.configMap(t)["token"]; got != "lvk_u_successor" {
		t.Errorf("your config token = %q, want the successor the server sent", got)
	}
	if strings.Contains(h.errOut.String(), "lvk_u_successor") {
		t.Errorf("stderr = %q leaks the secret", h.errOut.String())
	}
}

// The queued comment of one sign-in stays queued after another sign-in, and
// the CLI says so; the entries of an older CLI, which recorded no sign-in,
// stay too.
func TestQueuedWriteIsSentOnlyUnderTheSignInThatQueuedIt(t *testing.T) {
	t.Parallel()
	f := newFakeAPI(t)
	h := newQueueHarness(t, f.srv.URL)
	h.setConfig(t, map[string]string{"login_id": "org-a"})
	f.failWhen(503, isWrite)
	if err := h.run(t, "comment", "7", "-m", "for org a"); err != nil {
		t.Fatal(err)
	}
	f.heal()
	h.setConfig(t, map[string]string{"login_id": "org-b"})
	h.errOut.Reset()
	n := len(f.rec.calls())
	if err := h.run(t, "sync"); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(f.rec.calls()[n:], func(c string) bool { return strings.Contains(c, "/comments") }) {
		t.Errorf("calls = %v, the entry went out under the other sign-in", f.rec.calls()[n:])
	}
	if es := h.queue(t, f.srv.URL); len(es) != 1 {
		t.Fatalf("queue = %+v, want the entry kept", es)
	}
	if !strings.Contains(h.errOut.String(), "another sign-in") {
		t.Errorf("stderr = %q, want it to say the entry belongs to another sign-in", h.errOut.String())
	}
	h.setConfig(t, map[string]string{"login_id": "org-a"})
	if err := h.run(t, "sync"); err != nil {
		t.Fatal(err)
	}
	if es := h.queue(t, f.srv.URL); len(es) != 0 {
		t.Errorf("queue = %+v, want the entry sent once org a is signed in", es)
	}
}

// The binding may turn unreadable while the exchange runs; the token already
// issued is still saved, under the server that was approved.
func TestLoginSavesTheTokenWhenTheBindingBreaksDuringTheExchange(t *testing.T) {
	t.Parallel()
	var h *harness
	srv := serve(t, map[string]http.HandlerFunc{
		"POST /api/v1/login": func(w http.ResponseWriter, r *http.Request) {
			if err := os.WriteFile(filepath.Join(h.cwd, bindingFile), []byte("not toml\n"), 0o600); err != nil {
				t.Error(err)
			}
			reply(201, apitypes.TokenCreated{Token: apitypes.Token{Prefix: "lvk_u_NEW"}, Secret: "lvk_u_NEWsecret"})(w, r)
		},
	})
	h = newHarness(t, nil)
	h.env["LORVIK_PASSWORD"] = "pw"
	write(t, filepath.Join(h.cwd, bindingFile), "api_url = \""+srv.URL+"\"\n")
	h.setConfig(t, map[string]string{"api_url": srv.URL, "token": "lvk_u_old"})
	if err := h.run(t, "login", "ana"); err != nil {
		t.Fatalf("login: %v", err)
	}
	if cfg := h.configMap(t); cfg["token"] != "lvk_u_NEWsecret" || cfg["api_url"] != srv.URL {
		t.Errorf("config = %v, want the issued token beside the approved server", cfg)
	}
}

func TestLoginRefusesAnEmptyIssuedSecret(t *testing.T) {
	t.Parallel()
	srv := serve(t, map[string]http.HandlerFunc{"POST /api/v1/login": reply(201, apitypes.TokenCreated{})})
	h := newHarness(t, nil)
	h.env["LORVIK_PASSWORD"] = "pw"
	h.env["LORVIK_API_URL"] = srv.URL
	h.setConfig(t, map[string]string{"api_url": srv.URL, "token": "lvk_u_keep"})
	if err := h.run(t, "login", "ana"); err == nil {
		t.Error("login succeeded without an issued secret")
	}
	if got := h.configMap(t)["token"]; got != "lvk_u_keep" {
		t.Errorf("token = %q, want the saved one kept", got)
	}
}

// signInServer answers password login with the secret named by who and /me
// with the org and user that secret belongs to.
type signInServer struct {
	mu      sync.Mutex
	secret  string
	me      map[string]apitypes.Me
	meFails bool
}

func (s *signInServer) as(secret string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secret = secret
}

func (s *signInServer) routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"POST /api/v1/login": func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			secret := s.secret
			s.mu.Unlock()
			reply(201, apitypes.TokenCreated{Token: apitypes.Token{Prefix: "p"}, Secret: secret})(w, r)
		},
		"GET /api/v1/me": func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			me, ok := s.me[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
			fails := s.meFails
			s.mu.Unlock()
			if fails || !ok {
				problem(500, apitypes.Problem{Title: "boom"})(w, r)
				return
			}
			reply(200, me)(w, r)
		},
	}
}

func meOf(org, user string) apitypes.Me {
	return apitypes.Me{Org: apitypes.Org{ID: org}, Actor: apitypes.Actor{Kind: "user", ID: user}}
}

// The marker says whose sign-in it is: the same person and org again, with a
// new token, is the same; another person or org is not; a failed /me falls
// back to the token's fingerprint and the sign-in still succeeds.
func TestSignInMarkerIsOrgAndUserFromTheServer(t *testing.T) {
	t.Parallel()
	ss := &signInServer{me: map[string]apitypes.Me{"sA1": meOf("1", "u1"), "sA2": meOf("1", "u1"), "sB": meOf("2", "u2")}}
	srv := serve(t, ss.routes())
	h := newHarness(t, nil)
	h.env["LORVIK_PASSWORD"] = "pw"
	h.env["LORVIK_API_URL"] = srv.URL
	marker := func(secret string) string {
		t.Helper()
		ss.as(secret)
		if err := h.run(t, "login", "ana"); err != nil {
			t.Fatal(err)
		}
		return h.configMap(t)[loginIDKey]
	}
	a1, b, a2 := marker("sA1"), marker("sB"), marker("sA2")
	if a1 != "1/u1" || b != "2/u2" || a2 != a1 {
		t.Errorf("markers = %q, %q, %q, want 1/u1, 2/u2, 1/u1", a1, b, a2)
	}
	ss.mu.Lock()
	ss.meFails = true
	ss.mu.Unlock()
	if got := marker("sA3"); got != tokenMarker("sA3") {
		t.Errorf("marker after a failed /me = %q, want the token fingerprint", got)
	}
}

// Real sign-ins A, B, A again: the queued write of A waits through B and goes
// out once A is back, with a new token.
func TestQueuedWriteSurvivesSwitchingAccountsAndBack(t *testing.T) {
	t.Parallel()
	f := newFakeAPI(t)
	ss := &signInServer{me: map[string]apitypes.Me{"sA1": meOf("1", "u1"), "sA2": meOf("1", "u1"), "sB": meOf("2", "u2")}}
	mux := http.NewServeMux()
	for pat, hnd := range ss.routes() {
		mux.HandleFunc(pat, hnd)
	}
	mux.Handle("/", f.srv.Config.Handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h := newQueueHarness(t, srv.URL)
	h.env["LORVIK_PASSWORD"] = "pw"
	login := func(secret string) {
		t.Helper()
		ss.as(secret)
		if err := h.run(t, "login", "ana"); err != nil {
			t.Fatal(err)
		}
	}
	login("sA1")
	f.failWhen(503, isWrite)
	if err := h.run(t, "comment", "7", "-m", "for A"); err != nil {
		t.Fatal(err)
	}
	f.heal()
	login("sB")
	n := len(f.rec.calls())
	if err := h.run(t, "sync"); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(f.rec.calls()[n:], func(c string) bool { return strings.Contains(c, "/comments") }) {
		t.Error("A's comment went out under B")
	}
	login("sA2")
	if err := h.run(t, "sync"); err != nil {
		t.Fatal(err)
	}
	if es := h.queue(t, srv.URL); len(es) != 0 {
		t.Errorf("queue = %+v, want A's comment sent once A signed in again", es)
	}
}

// The request failed under A; a sign-in as B lands before the entry is
// queued. The entry is A's.
func TestQueuedEntryBelongsToTheSignInOfItsRequest(t *testing.T) {
	t.Parallel()
	var h *harness
	srv := serve(t, map[string]http.HandlerFunc{
		"POST /api/v1/projects/demo/cards/7/comments": func(w http.ResponseWriter, r *http.Request) {
			h.setConfigFromHandler(t, map[string]string{"login_id": "org-b", "token": "lvk_u_B"})
			problem(503, apitypes.Problem{Title: "down"})(w, r)
		},
	})
	h = newQueueHarness(t, srv.URL)
	h.setConfig(t, map[string]string{"login_id": "org-a"})
	if err := h.run(t, "comment", "7", "-m", "x"); err != nil {
		t.Fatal(err)
	}
	if es := h.queue(t, srv.URL); len(es) != 1 || es[0].Login != "org-a" {
		t.Errorf("queue = %+v, want one entry of org-a", es)
	}
}

// A request that carried no token has nothing to rotate: its answer's header
// must not replace the sign-in another terminal saved meanwhile.
func TestTokenlessResponseNeverReplacesASignIn(t *testing.T) {
	t.Parallel()
	var h *harness
	srv := serve(t, map[string]http.HandlerFunc{
		"GET /healthz": func(w http.ResponseWriter, r *http.Request) {
			h.setConfigFromHandler(t, map[string]string{"api_url": "http://other.example:9", "token": "lvk_u_OTHER"})
			w.Header().Set(apitypes.HeaderToken, newSecret)
			reply(200, apitypes.Health{})(w, r)
		},
		"GET /api/v1/healthz": func(w http.ResponseWriter, r *http.Request) {
			h.setConfigFromHandler(t, map[string]string{"api_url": "http://other.example:9", "token": "lvk_u_OTHER"})
			w.Header().Set(apitypes.HeaderToken, newSecret)
			reply(200, apitypes.Health{})(w, r)
		},
	})
	h = newHarness(t, srv)
	h.f.Client = func() (*client.Client, error) { return client.New(srv.URL, "") }
	if err := h.run(t, "ping"); err != nil {
		t.Fatal(err)
	}
	if cfg := h.configMap(t); cfg["token"] != "lvk_u_OTHER" || cfg["api_url"] != "http://other.example:9" {
		t.Errorf("config = %v, want the other terminal's sign-in untouched", cfg)
	}
}

// A config with a token and no server gets the server the rotation came from,
// so the successor is not left without an origin.
func TestRotationBindsASuccessorToItsIssuer(t *testing.T) {
	t.Parallel()
	srv := serve(t, map[string]http.HandlerFunc{
		"GET /api/v1/me":     rotatingServer(t, &recorder{}),
		"GET /api/v1/actors": reply(200, fixtureActors()),
	})
	h := newHarness(t, srv)
	h.useToken(srv, false)
	if err := h.run(t, "me"); err != nil {
		t.Fatal(err)
	}
	if cfg := h.configMap(t); cfg["token"] != newSecret || cfg["api_url"] != srv.URL {
		t.Errorf("config = %v, want the successor beside %s", cfg, srv.URL)
	}
}

// Another account signs in while a command's output is being delivered: the
// cursor read under the old token is not written under the new one.
func TestCursorIsNotMovedUnderAnotherSignIn(t *testing.T) {
	t.Parallel()
	var h *harness
	srv := serve(t, map[string]http.HandlerFunc{
		"GET /api/v1/inbox": func(w http.ResponseWriter, r *http.Request) {
			h.setConfigFromHandler(t, map[string]string{"token": "lvk_u_BBBBBBBBBBBBBBBB", "login_id": "org-b"})
			reply(200, fixtureInbox())(w, r)
		},
		"GET /api/v1/actors": reply(200, fixtureActors()),
	})
	h = newHarness(t, srv)
	h.useToken(srv, false)
	h.setConfig(t, map[string]string{"login_id": "org-a"})
	if err := h.run(t, "inbox"); err != nil {
		t.Fatal(err)
	}
	if cfg := h.config(t); strings.Contains(cfg, "cursor_lvk_u_BBBBBB") {
		t.Errorf("config = %q, the old sign-in's cursor was written under the new token", cfg)
	}
}

// A follower whose sign-in changed ends with a clear message and leaves the
// new account's agent file alone.
func TestFollowerEndsWhenTheSignInChanged(t *testing.T) {
	t.Parallel()
	var elapsed atomic.Int64
	var h *harness
	s := &agentServer{t: t, extra: map[string]http.HandlerFunc{
		"GET /api/v1/events": reply(200, apitypes.EventList{Items: []apitypes.Event{plainEvent("5", 5)}}),
		"GET /api/v1/inbox":  reply(200, apitypes.Inbox{Cursor: "6", Events: []apitypes.Event{plainEvent("6", 6)}}),
		"GET /api/v1/events/stream": func(w http.ResponseWriter, _ *http.Request) {
			h.setConfigFromHandler(t, map[string]string{"login_id": "someone-else", "token": "lvk_u_other"})
			elapsed.Store(int64(55 * time.Minute))
			w.Header().Set("Content-Type", "text/event-stream")
		},
	}}
	h = newAgentHarness(t, s)
	h.f.Now = func() time.Time { return fixedNow.Add(time.Duration(elapsed.Load())) }
	err := h.run(t, "inbox", "--follow", "--once")
	if cmdutil.ExitCode(err) != cmdutil.ExitUnauthorized || !strings.Contains(err.Error(), "sign-in changed") {
		t.Fatalf("err = %v, want exit 5 saying the sign-in changed", err)
	}
	if slices.Contains(paths(s.rec.calls()), "POST /api/v1/tokens") {
		t.Errorf("calls = %v, want no renewal for the old sign-in", paths(s.rec.calls()))
	}
}

// A listener started while the server is down waits for it, also when the
// agent still has to be registered first.
func TestFollowRetriesTheAgentSetupThroughAnOutage(t *testing.T) {
	t.Parallel()
	var regs atomic.Int32
	s := &agentServer{t: t, registerDown: &regs, extra: map[string]http.HandlerFunc{
		"GET /api/v1/events": reply(200, apitypes.EventList{Items: []apitypes.Event{plainEvent("5", 5)}}),
		"GET /api/v1/inbox":  reply(200, apitypes.Inbox{Cursor: "8", Events: []apitypes.Event{wakeEvent("8", 42)}}),
		"GET /api/v1/actors": reply(200, fixtureActors()),
	}}
	regs.Store(2)
	h := newAgentHarness(t, s)
	h.f.Sleep = func(time.Duration) {}
	if err := h.run(t, "inbox", "--follow", "--once"); err != nil {
		t.Fatalf("follow: %v\n%s", err, h.errOut.String())
	}
	if strings.Count(h.errOut.String(), "retrying in") != 2 || !strings.Contains(h.out.String(), "commented on #42") {
		t.Errorf("stderr %q stdout %q, want two retries then the wake event", h.errOut.String(), h.out.String())
	}
}

// --from now with --project is a usage error even before anyone is signed in.
func TestFromNowFlagsAreCheckedBeforeSigningIn(t *testing.T) {
	t.Parallel()
	s := &agentServer{t: t}
	h := newAgentHarness(t, s)
	write(t, filepath.Join(h.xdg, "lorvik", "config.toml"), "")
	err := h.run(t, "-p", "p", "inbox", "--from", "now")
	if cmdutil.ExitCode(err) != 2 || len(s.rec.calls()) != 0 {
		t.Errorf("err = %v (exit %d), calls %v, want a usage error and no request", err, cmdutil.ExitCode(err), s.rec.calls())
	}
}

// init's own write replaces the binding by a rename: a link that appeared
// after the early check keeps its target intact.
func TestBindingIsReplacedNotWrittenThrough(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "shared.toml")
	write(t, target, "keep = \"me\"\n")
	link := filepath.Join(dir, bindingFile)
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	a := &app{f: newHarness(t, nil).f}
	if _, err := a.writeBinding(dir, "p"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep = \"me\"\n" {
		t.Errorf("shared target = %q, want it untouched", b)
	}
	if fi, err := os.Lstat(link); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("binding = %v, %v, want a regular file", fi, err)
	}
}

// An existing binding keeps its mode; a new one is made as the umask leaves a
// plain write.
func TestBindingKeepsItsModeAndHonoursTheUmask(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := &app{f: newHarness(t, nil).f}
	path := filepath.Join(dir, bindingFile)
	write(t, path, "project = \"old\"\n")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.writeBinding(dir, "p"); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("existing binding mode = %v, want 0600 kept", fi.Mode().Perm())
	}
	fresh := t.TempDir()
	if _, err := a.writeBinding(fresh, "p"); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(fresh, "probe")
	f, err := os.OpenFile(probe, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	want, _ := os.Stat(probe)
	if got, _ := os.Stat(filepath.Join(fresh, bindingFile)); got.Mode().Perm() != want.Mode().Perm() {
		t.Errorf("new binding mode = %v, want what a plain write gets (%v)", got.Mode().Perm(), want.Mode().Perm())
	}
}

// A failed agent setup is queued under the owner and server the process
// started with, and nothing is queued when that owner is not known.
func TestFailedAgentSetupQueuesUnderTheOriginalSignIn(t *testing.T) {
	t.Parallel()
	var h *harness
	s := &agentServer{t: t, join: apitypes.JoinResult{Project: "p", Status: "member"}}
	h = newAgentHarness(t, s)
	url := h.configMap(t)["api_url"]
	// A is signed in with a known agent; its renewal fails after B signed in.
	if err := h.run(t, "ls"); err != nil {
		t.Fatal(err)
	}
	ownerA := "agent:" + h.agentFile(t)["agent_id"]
	s.mint = func(w http.ResponseWriter, r *http.Request) {
		h.setConfigFromHandler(t, map[string]string{"token": "lvk_u_B", "login_id": "org-b"})
		problem(503, apitypes.Problem{Title: "down"})(w, r)
	}
	h.f.Now = func() time.Time { return fixedNow.Add(55 * time.Minute) }
	if err := h.run(t, "comment", "7", "-m", "for A"); err != nil {
		t.Fatalf("comment: %v\n%s", err, h.errOut.String())
	}
	p, _ := outboxPath(func(k string) string { return h.env[k] }, url, "p")
	es, err := outbox{path: p}.read()
	if err != nil || len(es) != 1 || es[0].Owner != ownerA {
		t.Fatalf("queue = %+v (%v), want one entry of %s", es, err, ownerA)
	}
}

// B signs in and has its agent while A's registration is in flight; A's
// registration then fails. A's write is neither queued as B nor sent.
func TestFailedSetupOfAnUnknownAgentQueuesNothing(t *testing.T) {
	t.Parallel()
	var h *harness
	s := &agentServer{t: t, registerHook: func(w http.ResponseWriter, r *http.Request) {
		h.setConfigFromHandler(t, map[string]string{"token": "lvk_u_B", "login_id": "org-b"})
		if err := os.WriteFile(filepath.Join(h.xdg, "lorvik", "agents", "claude-code@box.toml"),
			[]byte("api_url = \""+h.configMap(t)["api_url"]+"\"\nagent_id = \"99\"\ntoken = \"lvk_a_B\"\nlogin_id = \"org-b\"\ntoken_expires_at = \"2099-01-01T00:00:00Z\"\n"), 0o600); err != nil {
			t.Error(err)
		}
		problem(503, apitypes.Problem{Title: "down"})(w, r)
	}}
	h = newAgentHarness(t, s)
	if err := os.MkdirAll(filepath.Join(h.xdg, "lorvik", "agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := h.run(t, "comment", "7", "-m", "x"); err == nil {
		t.Fatal("comment succeeded while the agent could not be registered")
	}
	if files, _ := filepath.Glob(filepath.Join(h.env["XDG_STATE_HOME"], "lorvik", "outbox", "*", "*")); len(files) != 0 {
		t.Errorf("queue files = %v, want nothing queued for A's write", files)
	}
}

// B signs in and registers its agent between A's snapshot and A's lock on the
// agent file: A ends with exit 5 and B's file is as B left it.
func TestAccountSwitchBeforeTheAgentLockLeavesTheNewAgentFileAlone(t *testing.T) {
	t.Parallel()
	s := &agentServer{t: t, join: apitypes.JoinResult{Project: "p", Status: "member"}}
	h := newAgentHarness(t, s)
	agentFile := filepath.Join(h.xdg, "lorvik", "agents", "claude-code@box.toml")
	url := h.configMap(t)["api_url"]
	write(t, agentFile, "api_url = \""+url+"\"\nagent_id = \"77\"\ntoken = \"lvk_a_old\"\ntoken_expires_at = \"2000-01-01T00:00:00Z\"\n")
	bFile := "api_url = \"" + url + "\"\nagent_id = \"99\"\ntoken = \"lvk_a_B\"\nlogin_id = \"org-b\"\ntoken_expires_at = \"2099-01-01T00:00:00Z\"\n"
	var snapshotted, switched atomic.Bool
	h.f.Hostname = func() (string, error) { snapshotted.Store(true); return "box", nil }
	h.f.Now = func() time.Time {
		if snapshotted.Load() && switched.CompareAndSwap(false, true) {
			h.setConfigFromHandler(t, map[string]string{"token": "lvk_u_B", "login_id": "org-b"})
			write(t, agentFile, bFile)
		}
		return fixedNow
	}
	err := h.run(t, "ls")
	if cmdutil.ExitCode(err) != cmdutil.ExitUnauthorized || !strings.Contains(err.Error(), "sign-in changed") {
		t.Fatalf("err = %v, want exit 5 saying the sign-in changed", err)
	}
	if got, _ := os.ReadFile(agentFile); string(got) != bFile {
		t.Errorf("agent file = %q, want B's, untouched", got)
	}
	if len(s.rec.calls()) != 0 {
		t.Errorf("calls = %v, want none", s.rec.calls())
	}
}

// The agent's login server is compared with the destination before the agent
// is renewed: a mismatch fails as it always did and queues nothing.
func TestDestinationIsCheckedBeforeAgentRenewal(t *testing.T) {
	t.Parallel()
	s := &agentServer{t: t, mint: problem(503, apitypes.Problem{Title: "down"})}
	h := newAgentHarness(t, s)
	url := h.configMap(t)["api_url"]
	write(t, filepath.Join(h.xdg, "lorvik", "agents", "claude-code@box.toml"),
		"api_url = \""+url+"\"\nagent_id = \"77\"\ntoken = \"lvk_a_old\"\ntoken_expires_at = \"2000-01-01T00:00:00Z\"\n")
	write(t, filepath.Join(h.cwd, bindingFile), "project = \"p\"\napi_url = \"http://other.example:9\"\n")
	err := h.run(t, "comment", "7", "-m", "x")
	if cmdutil.ExitCode(err) != cmdutil.ExitUnauthorized || !strings.Contains(err.Error(), "no credential sent") {
		t.Fatalf("err = %v, want the usual wrong-server refusal", err)
	}
	if len(s.rec.calls()) != 0 {
		t.Errorf("calls = %v, want no renewal attempted", s.rec.calls())
	}
	if files, _ := filepath.Glob(filepath.Join(h.env["XDG_STATE_HOME"], "lorvik", "outbox", "*", "*")); len(files) != 0 {
		t.Errorf("queue files = %v, want nothing queued", files)
	}
}

// A stray temporary file never decides the mode of a new binding: it is what
// a plain write gets under the umask.
func TestBindingModeIgnoresLeftoverFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "."+bindingFile+"-mode-probe"), "x")
	a := &app{f: newHarness(t, nil).f}
	if _, err := a.writeBinding(dir, "p"); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(dir, "plain")
	f, err := os.OpenFile(plain, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	want, _ := os.Stat(plain)
	if got, _ := os.Stat(filepath.Join(dir, bindingFile)); got.Mode().Perm() != want.Mode().Perm() {
		t.Errorf("binding mode = %v, want %v as a plain write gets", got.Mode().Perm(), want.Mode().Perm())
	}
}

// A listener retrying its setup across a sign-in as someone else ends with
// exit 5 instead of becoming the new account's listener.
func TestFollowRetryUnderAnotherSignInEnds(t *testing.T) {
	t.Parallel()
	var regs atomic.Int32
	regs.Store(3)
	s := &agentServer{t: t, registerDown: &regs}
	h := newAgentHarness(t, s)
	h.f.Sleep = func(time.Duration) {
		h.setConfigFromHandler(t, map[string]string{"token": "lvk_u_B", "login_id": "org-b"})
	}
	err := h.run(t, "inbox", "--follow", "--once")
	if cmdutil.ExitCode(err) != cmdutil.ExitUnauthorized || !strings.Contains(err.Error(), "sign-in changed") {
		t.Fatalf("err = %v, want exit 5 saying the sign-in changed", err)
	}
	if got := regs.Load(); got != 2 {
		t.Errorf("registrations attempted = %d more than the first, want none under the new sign-in", 3-got)
	}
}

// A cached successor of the agent's token in its file is accepted only while
// the process still has its sign-in.
func TestFollowerDoesNotAcceptACachedAgentTokenAfterTheSignInChanged(t *testing.T) {
	t.Parallel()
	var elapsed atomic.Int64
	var h *harness
	s := &agentServer{t: t, extra: map[string]http.HandlerFunc{
		"GET /api/v1/events": reply(200, apitypes.EventList{Items: []apitypes.Event{plainEvent("5", 5)}}),
		"GET /api/v1/inbox":  reply(200, apitypes.Inbox{Cursor: "6", Events: []apitypes.Event{plainEvent("6", 6)}}),
		"GET /api/v1/events/stream": func(w http.ResponseWriter, _ *http.Request) {
			// Another chat renewed A's agent, then B signed in.
			path := filepath.Join(h.xdg, "lorvik", "agents", "claude-code@box.toml")
			if err := UpdateUserConfigFile(path, map[string]string{
				"token": "lvk_a_cached", "token_expires_at": fixedNow.Add(3 * time.Hour).UTC().Format(time.RFC3339)}); err != nil {
				t.Error(err)
			}
			h.setConfigFromHandler(t, map[string]string{"login_id": "someone-else", "token": "lvk_u_other"})
			elapsed.Store(int64(55 * time.Minute))
			w.Header().Set("Content-Type", "text/event-stream")
		},
	}}
	h = newAgentHarness(t, s)
	h.f.Now = func() time.Time { return fixedNow.Add(time.Duration(elapsed.Load())) }
	err := h.run(t, "inbox", "--follow", "--once")
	if cmdutil.ExitCode(err) != cmdutil.ExitUnauthorized || !strings.Contains(err.Error(), "sign-in changed") {
		t.Errorf("err = %v, want exit 5: the cached token must not carry on for the old sign-in", err)
	}
}

// Another terminal stores the same secret for another server while a request
// is in flight: the old response does not move the new config's cursor.
func TestCursorIsNotMovedWhenTheServerChangedUnderTheSameSecret(t *testing.T) {
	t.Parallel()
	var h *harness
	srv := serve(t, map[string]http.HandlerFunc{
		"GET /api/v1/inbox": func(w http.ResponseWriter, r *http.Request) {
			h.setConfigFromHandler(t, map[string]string{"api_url": "http://other.example:9"})
			reply(200, fixtureInbox())(w, r)
		},
		"GET /api/v1/actors": reply(200, fixtureActors()),
	})
	h = newHarness(t, srv)
	h.useToken(srv, false)
	h.setConfig(t, map[string]string{"api_url": srv.URL})
	if err := h.run(t, "inbox"); err != nil {
		t.Fatal(err)
	}
	if cfg := h.config(t); strings.Contains(cfg, "cursor_") {
		t.Errorf("config = %q, want no cursor written for the other server", cfg)
	}
}

// The saved cursor comes with the credential: another chat rotating the login
// afterwards, which moves the cursor keys to the successor token, or an
// unreadable binding, does not make the follower start at the head.
func TestStoredCursorComesWithTheCredential(t *testing.T) {
	t.Parallel()
	srv := serve(t, map[string]http.HandlerFunc{"GET /api/v1/inbox": reply(200, fixtureInbox())})
	h := newHarness(t, srv)
	h.useToken(srv, false)
	h.setConfig(t, map[string]string{"cursor_" + oldSecret[:12]: "5"})
	a := &app{f: h.f}
	if _, err := a.signed(); err != nil {
		t.Fatal(err)
	}
	h.setConfig(t, map[string]string{"token": newSecret, "cursor_" + oldSecret[:12]: "", "cursor_" + newSecret[:12]: "5"})
	write(t, filepath.Join(h.cwd, bindingFile), "not toml\n")
	if got := a.storedCursor(oldSecret, ""); got != "5" {
		t.Errorf("stored cursor = %q, want 5 as read with the credential", got)
	}
}

// The human login's rotated successor, saved while a follow runs, is what the
// renewal carries.
func TestFollowerRenewsWithTheRotatedLoginToken(t *testing.T) {
	t.Parallel()
	var elapsed, reads atomic.Int64
	var h *harness
	var s *agentServer
	s = &agentServer{t: t, extra: map[string]http.HandlerFunc{
		"GET /api/v1/events": reply(200, apitypes.EventList{Items: []apitypes.Event{plainEvent("5", 5)}}),
		"GET /api/v1/inbox": func(w http.ResponseWriter, r *http.Request) {
			in := apitypes.Inbox{Cursor: "6", Events: []apitypes.Event{plainEvent("6", 6)}}
			if reads.Add(1) > 1 {
				in = apitypes.Inbox{Cursor: "8", Events: []apitypes.Event{wakeEvent("8", 42)}}
			}
			reply(200, in)(w, r)
		},
		"GET /api/v1/events/stream": func(w http.ResponseWriter, _ *http.Request) {
			h.setConfigFromHandler(t, map[string]string{"token": "lvk_u_successor"})
			s.signInAs("lvk_u_successor")
			elapsed.Store(int64(55 * time.Minute))
			w.Header().Set("Content-Type", "text/event-stream")
		},
		"GET /api/v1/actors": reply(200, fixtureActors()),
	}}
	h = newAgentHarness(t, s)
	h.f.Now = func() time.Time { return fixedNow.Add(time.Duration(elapsed.Load())) }
	if err := h.run(t, "inbox", "--follow", "--once"); err != nil {
		t.Fatalf("follow: %v\n%s", err, h.errOut.String())
	}
	if got := s.rec.last(t, "POST /api/v1/tokens").Header.Get("Authorization"); got != "Bearer lvk_u_successor" {
		t.Errorf("renewal carried %q, want the successor login token", got)
	}
}

// A 429 or 5xx while the agent is set up is retried like one on a read; a
// rejection ends it.
func TestFollowSetupRetriesWhatReadsRetry(t *testing.T) {
	t.Parallel()
	for _, status := range []int{429, 500} {
		var regs atomic.Int32
		regs.Store(1)
		s := &agentServer{t: t, registerDown: &regs, registerStatus: status, extra: map[string]http.HandlerFunc{
			"GET /api/v1/events": reply(200, apitypes.EventList{Items: []apitypes.Event{plainEvent("5", 5)}}),
			"GET /api/v1/inbox":  reply(200, apitypes.Inbox{Cursor: "8", Events: []apitypes.Event{wakeEvent("8", 42)}}),
			"GET /api/v1/actors": reply(200, fixtureActors()),
		}}
		h := newAgentHarness(t, s)
		h.f.Sleep = func(time.Duration) {}
		if err := h.run(t, "inbox", "--follow", "--once"); err != nil {
			t.Errorf("status %d: %v", status, err)
		}
	}
}

// A replayed done is settled only by an answer with a card id and number.
func TestReplayedDoneNeedsACardInTheAnswer(t *testing.T) {
	t.Parallel()
	srv := serve(t, map[string]http.HandlerFunc{
		"GET /api/v1/projects/demo/cards/12":             reply(200, queueCard()),
		"POST /api/v1/projects/demo/cards/12/transition": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		"GET /api/v1/actors":                             reply(200, apitypes.Actors{}),
	})
	h := newQueueHarness(t, srv.URL)
	h.seed(t, srv.URL, doneEntry("D", 12))
	if err := h.run(t, "sync"); err == nil {
		t.Fatal("sync succeeded on an answer without a card")
	}
	if es := h.queue(t, srv.URL); len(es) != 1 {
		t.Errorf("queue = %+v, want the done kept", es)
	}
}

// Agent registration runs under the command's context: when stdin ends, a
// stalled registration is cancelled with the follow instead of running on.
func TestStalledAgentRegistrationEndsWithTheFollow(t *testing.T) {
	t.Parallel()
	asked := make(chan struct{})
	s := &agentServer{t: t, registerHook: func(_ http.ResponseWriter, r *http.Request) {
		close(asked)
		<-r.Context().Done()
	}}
	h := newAgentHarness(t, s)
	stdin, parent := io.Pipe()
	h.f.IOStreams.In = stdin
	done := make(chan error, 1)
	go func() { done <- h.run(t, "inbox", "--follow", "--exit-on-eof") }()
	deadline := time.After(5 * time.Second)
	select {
	case <-asked:
	case err := <-done:
		t.Fatalf("follow ended (%v) before it asked to register the agent", err)
	case <-deadline:
		t.Fatal("the agent was never registered")
	}
	_ = parent.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("err = %v, want a clean exit", err)
		}
	case <-deadline:
		t.Fatal("follow still running 5s after stdin closed")
	}
}
