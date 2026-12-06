package scripts_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func sum(content string) string {
	h := sha256.Sum256([]byte(content))
	return hex.EncodeToString(h[:])
}

func TestCheckChecksums(t *testing.T) {
	t.Parallel()
	const a, b = "a.tar.gz", "b.tar.gz"
	good := func(name string) string { return sum(name) + "  " + name + "\n" }
	tests := []struct {
		name      string
		manifest  string
		files     []string
		args      []string
		exact     bool
		wantFail  bool
		wantInErr string
	}{
		{"both listed once", good(a) + good(b), []string{a, b}, []string{a, b}, false, false, ""},
		{"extra line for a file not asked about is ignored", good(a) + good(b), []string{a, b}, []string{a}, false, false, ""},
		{"one archive missing from the manifest", good(a), []string{a, b}, []string{a, b}, false, true, b},
		{"one archive listed twice", good(a) + good(a) + good(b), []string{a, b}, []string{a, b}, false, true, a},
		{"wrong hash", good(a) + sum("other") + "  " + b + "\n", []string{a, b}, []string{a, b}, false, true, b},
		{"a longer name with the same first word does not count", good(a + " b"), []string{a, a + " b"}, []string{a}, false, true, a},
		{"the hash of a different file does not pass", sum("else") + "  " + a + "\n", []string{a}, []string{a}, false, true, a},
		{"a name with spaces is matched whole", good("x y.tar.gz") + good(a), []string{a, "x y.tar.gz"}, []string{a, "x y.tar.gz"}, false, false, ""},
		{"exact: no other records", good(a) + good(b), []string{a, b}, []string{a, b}, true, false, ""},
		{"exact: an extra record", good(a) + good(b) + good("c.tar.gz"), []string{a, b}, []string{a, b}, true, true, "records"},
		{"exact: an unterminated extra record", good(a) + good(b) + "junk", []string{a, b}, []string{a, b}, true, true, "records"},
		{"an upper case digest is accepted", strings.ToUpper(sum(a)) + "  " + a + "\n", []string{a}, []string{a}, false, false, ""},
		{"a lower and an upper case record count twice", good(a) + strings.ToUpper(sum(a)) + "  " + a + "\n", []string{a}, []string{a}, false, true, a},
		{"a file named twice by the caller", good(a) + good(b), []string{a, b}, []string{a, a}, true, true, "twice"},
		{"archive absent on disk", good(a) + good(b), []string{a}, []string{a, b}, false, true, b},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, f := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, f), []byte(f), 0o600); err != nil {
					t.Error(err)
					return
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "checksums.txt"), []byte(tt.manifest), 0o600); err != nil {
				t.Error(err)
				return
			}
			argv := []string{"check-checksums.sh"}
			if tt.exact {
				argv = append(argv, "--exact")
			}
			out, err := exec.Command("bash", append(append(argv, dir), tt.args...)...).CombinedOutput()
			if (err != nil) != tt.wantFail {
				t.Errorf("failed = %v, want %v; output: %s", err != nil, tt.wantFail, out)
			}
			if tt.wantInErr != "" && !strings.Contains(string(out), tt.wantInErr) {
				t.Errorf("output %q does not name %s", out, tt.wantInErr)
			}
		})
	}
}

func installArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := "#!/bin/sh\necho lorvik test\n"
	if err := tw.WriteHeader(&tar.Header{Name: "lorvik", Mode: 0o755, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func releaseHandler(t *testing.T) http.Handler { return releaseHandlerNamed(t, "") }

// releaseHandlerNamed lists the archive in checksums.txt under its name plus
// suffix, which is a different file name.
func releaseHandlerNamed(t *testing.T, suffix string) http.Handler {
	archive := installArchive(t)
	asset := "lorvik_" + runtime.GOOS + "_" + map[string]string{"amd64": "amd64", "arm64": "arm64"}[runtime.GOARCH] + ".tar.gz"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case asset:
			_, _ = w.Write(archive)
		case "checksums.txt":
			_, _ = w.Write([]byte(sum(string(archive)) + "  " + asset + suffix + "\n"))
		default:
			http.NotFound(w, r)
		}
	})
}

// toolsWithout builds a PATH directory holding every tool install.sh needs
// except the ones named, so a machine without curl can be imitated.
func toolsWithout(t *testing.T, skip ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, tool := range []string{"uname", "tr", "mktemp", "rm", "cut", "awk", "tar", "mv", "chmod", "mkdir", "cp", "sha256sum", "shasum", "curl", "wget", "dirname", "cat", "gzip", "wc", "sort", "uniq", "grep"} {
		if slices.Contains(skip, tool) {
			continue
		}
		if p, err := exec.LookPath(tool); err == nil {
			if err := os.Symlink(p, filepath.Join(dir, tool)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

func runInstall(t *testing.T, base string, env ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("sh", "../install.sh")
	cmd.Env = append(os.Environ(), append([]string{"LORVIK_DOWNLOAD_BASE=" + base, "LORVIK_INSTALL_DIR=" + dir, "HOME=" + dir}, env...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func needTool(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Skip(name + " is not installed")
	}
}

func writeCA(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(path, cert, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInstallSource(t *testing.T) {
	t.Parallel()
	needTool(t, "curl")
	plain := httptest.NewServer(releaseHandler(t))
	t.Cleanup(plain.Close)

	var plainHits, downgradeHits atomic.Int32
	counting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plainHits.Add(1)
		releaseHandler(t).ServeHTTP(w, r)
	}))
	t.Cleanup(counting.Close)

	listedAsOther := httptest.NewServer(releaseHandlerNamed(t, " backup"))
	t.Cleanup(listedAsOther.Close)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(redirecting.Close)

	direct := httptest.NewTLSServer(releaseHandler(t))
	t.Cleanup(direct.Close)
	directCA := writeCA(t, direct)

	downgrade := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downgradeHits.Add(1)
		http.Redirect(w, r, counting.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(downgrade.Close)
	downgradeCA := writeCA(t, downgrade)

	t.Run("plain http to localhost installs", func(t *testing.T) {
		t.Parallel()
		if out, err := runInstall(t, plain.URL); err != nil {
			t.Errorf("install failed: %v\n%s", err, out)
		}
	})
	t.Run("plain http to another host is refused", func(t *testing.T) {
		t.Parallel()
		out, err := runInstall(t, "http://mirror.invalid/lorvik")
		if err == nil || !strings.Contains(out, "localhost only") {
			t.Errorf("want a refusal naming localhost, got err=%v\n%s", err, out)
		}
	})
	t.Run("a user part is refused and not echoed", func(t *testing.T) {
		t.Parallel()
		out, err := runInstall(t, "http://localhost:80:s3cret@mirror.invalid/lorvik")
		if err == nil || !strings.Contains(out, "refusing") {
			t.Errorf("want a refusal, got err=%v\n%s", err, out)
		}
		if strings.Contains(out, "s3cret") {
			t.Errorf("the refusal echoes the credential:\n%s", out)
		}
	})
	t.Run("a localhost look-alike host is refused", func(t *testing.T) {
		t.Parallel()
		out, err := runInstall(t, "http://localhost.invalid/lorvik")
		if err == nil || !strings.Contains(out, "localhost only") {
			t.Errorf("want a refusal naming localhost, got err=%v\n%s", err, out)
		}
	})
	t.Run("a localhost http source may not redirect", func(t *testing.T) {
		t.Parallel()
		if out, err := runInstall(t, redirecting.URL); err == nil {
			t.Errorf("install followed a redirect:\n%s", out)
		}
	})
	t.Run("a checksum entry for a longer file name does not count", func(t *testing.T) {
		t.Parallel()
		out, err := runInstall(t, listedAsOther.URL)
		if err == nil || !strings.Contains(out, "is not listed") {
			t.Errorf("want a refusal, got err=%v\n%s", err, out)
		}
	})
	t.Run("a failed https download does not print the source", func(t *testing.T) {
		t.Parallel()
		u := strings.Replace(direct.URL, "https://", "https://me:s3cret@", 1) + "/missing"
		out, err := runInstall(t, u, "CURL_CA_BUNDLE="+directCA)
		if err == nil || strings.Contains(out, "s3cret") || strings.Contains(out, "127.0.0.1") {
			t.Errorf("want a failure that does not print the source, got err=%v\n%s", err, out)
		}
	})
	t.Run("a direct https source installs", func(t *testing.T) {
		t.Parallel()
		if out, err := runInstall(t, direct.URL, "CURL_CA_BUNDLE="+directCA); err != nil {
			t.Errorf("install failed: %v\n%s", err, out)
		}
	})
	t.Run("a redirect from https to http is refused", func(t *testing.T) {
		t.Parallel()
		out, err := runInstall(t, downgrade.URL, "CURL_CA_BUNDLE="+downgradeCA)
		if err == nil {
			t.Errorf("install followed a downgrade:\n%s", out)
		}
		if downgradeHits.Load() == 0 {
			t.Errorf("the https endpoint was never reached, so the refusal proves nothing:\n%s", out)
		}
		if n := plainHits.Load(); n != 0 {
			t.Errorf("the http server was asked %d times", n)
		}
	})
}

func TestInstallLocalhostSkipsProxies(t *testing.T) {
	t.Parallel()
	plain := httptest.NewServer(releaseHandler(t))
	t.Cleanup(plain.Close)
	var proxyHits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxyHits.Add(1)
		http.Error(w, "no", http.StatusBadGateway)
	}))
	t.Cleanup(proxy.Close)
	for _, tool := range []string{"curl", "wget"} {
		t.Run(tool, func(t *testing.T) {
			needTool(t, tool)
			skip := "wget"
			if tool == "wget" {
				skip = "curl"
			}
			before := proxyHits.Load()
			out, err := runInstall(t, plain.URL, "PATH="+toolsWithout(t, skip), "NO_PROXY=", "no_proxy=",
				"http_proxy="+proxy.URL, "HTTP_PROXY="+proxy.URL)
			if err != nil {
				t.Errorf("install failed: %v\n%s", err, out)
			}
			if n := proxyHits.Load() - before; n != 0 {
				t.Errorf("the proxy was asked %d times", n)
			}
		})
	}
}

func TestInstallWithoutCurl(t *testing.T) {
	t.Parallel()
	needTool(t, "wget")
	direct := httptest.NewTLSServer(releaseHandler(t))
	t.Cleanup(direct.Close)
	redirecting := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, direct.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(redirecting.Close)
	wgetrc := filepath.Join(t.TempDir(), "wgetrc")
	if err := os.WriteFile(wgetrc, []byte("ca_certificate = "+writeCA(t, direct)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + toolsWithout(t, "curl"), "WGETRC=" + wgetrc}

	t.Run("a direct https source installs", func(t *testing.T) {
		t.Parallel()
		if out, err := runInstall(t, direct.URL, env...); err != nil {
			t.Errorf("install failed: %v\n%s", err, out)
		}
	})
	t.Run("a failed download does not print the source", func(t *testing.T) {
		t.Parallel()
		u := strings.Replace(direct.URL, "https://", "https://me:s3cret@", 1) + "/missing"
		out, err := runInstall(t, u, env...)
		if err == nil || strings.Contains(out, "s3cret") || strings.Contains(out, "127.0.0.1") {
			t.Errorf("want a failure that does not print the source, got err=%v\n%s", err, out)
		}
	})
	t.Run("a source that redirects asks for curl", func(t *testing.T) {
		t.Parallel()
		out, err := runInstall(t, redirecting.URL, env...)
		if err == nil || !strings.Contains(out, "install curl") {
			t.Errorf("want a failure that says to install curl, got err=%v\n%s", err, out)
		}
	})
}
