package cli

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
)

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
			write(t, filepath.Join(h.cwd, bindingFile), "api_url = \"http://other.example:9\"\n")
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

func TestEntryOfAnOlderCliIsNotSentUnderANewSignIn(t *testing.T) {
	t.Parallel()
	f := newFakeAPI(t)
	h := newQueueHarness(t, f.srv.URL)
	h.seed(t, f.srv.URL, commentEntry("OLD", 7))
	h.setConfig(t, map[string]string{"login_id": "org-b"})
	if err := h.run(t, "sync"); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(f.rec.calls(), func(c string) bool { return strings.Contains(c, "/comments") }) {
		t.Errorf("calls = %v, the old entry went out under the new sign-in", f.rec.calls())
	}
	if !strings.Contains(h.errOut.String(), "older lorvik") {
		t.Errorf("stderr = %q, want a word about the older CLI", h.errOut.String())
	}
	if es := h.queue(t, f.srv.URL); len(es) != 1 {
		t.Errorf("queue = %+v, want the entry kept", es)
	}
}
