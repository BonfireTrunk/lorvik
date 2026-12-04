package cli

import (
	"strings"
	"testing"

	"github.com/BonfireTrunk/lorvik/internal/cli/cmdutil"
)

func TestSignInRefusesPlainHTTPAwayFromThisMachine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		url     string
		refused bool
	}{
		{"https://lorvik.example.com", false},
		{"HTTPS://lorvik.example.com", false},
		{"http://localhost:8080", false},
		{"http://LOCALHOST:8080", false},
		{"http://app.localhost:8080", false},
		{"http://127.0.0.1:8080", false},
		{"http://127.1.2.3", false},
		{"http://[::1]:8080", false},
		{"http://lorvik.example.com", true},
		{"HTTP://lorvik.example.com", true},
		{"http://192.168.1.20:8080", true},
		{"http://10.0.0.5", true},
		{"http://[fd00::1]:8080", true},
		{"http://localhost.example.com", true},
		{"http://127.0.0.1.example.com", true},
	} {
		err := refuseClearText(tc.url)
		if (err != nil) != tc.refused {
			t.Errorf("%s: err = %v, want refused %t", tc.url, err, tc.refused)
			continue
		}
		if err != nil {
			if !strings.Contains(err.Error(), "hint: ") || !strings.Contains(err.Error(), tc.url) {
				t.Errorf("%s: message %q should name the address and carry a hint", tc.url, err)
			}
			if code := cmdutil.ExitCode(err); code != cmdutil.ExitUsage {
				t.Errorf("%s: exit code %d, want usage", tc.url, code)
			}
		}
	}
}

func TestLoginToAPlainHTTPServerSendsNothingAndStoresNothing(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"login"}, {"login", "ana", "--org", "7"}} {
		h := newHarness(t, nil)
		h.env["LORVIK_API_URL"] = "http://lorvik.example.com:8080"
		h.env["LORVIK_PASSWORD"] = "secret"
		err := h.run(t, args...)
		if err == nil || cmdutil.ExitCode(err) != cmdutil.ExitUsage || !strings.Contains(err.Error(), "over plain http") {
			t.Fatalf("lorvik %v: err = %v, want the plain http refusal with exit code usage", args, err)
		}
		if cfg := h.config(t); cfg != "" {
			t.Errorf("lorvik %v: config = %q, want nothing saved", args, cfg)
		}
	}
}

func TestLoginTokenStoresATokenForAPlainHTTPServerWithoutSendingIt(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.env["LORVIK_API_URL"] = "http://192.168.1.20:8080"
	if err := h.run(t, "login", "--token", "lvk_u_given"); err != nil {
		t.Fatal(err)
	}
	if cfg := h.config(t); !strings.Contains(cfg, `token = "lvk_u_given"`) {
		t.Errorf("config = %q, want the token stored", cfg)
	}
}
