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
		wantFail  bool
		wantInErr string
	}{
		{"both listed once", good(a) + good(b), []string{a, b}, []string{a, b}, false, ""},
		{"extra line for a file not asked about is ignored", good(a) + good(b), []string{a, b}, []string{a}, false, ""},
		{"one archive missing from the manifest", good(a), []string{a, b}, []string{a, b}, true, b},
		{"one archive listed twice", good(a) + good(a) + good(b), []string{a, b}, []string{a, b}, true, a},
		{"wrong hash", good(a) + sum("other") + "  " + b + "\n", []string{a, b}, []string{a, b}, true, b},
		{"archive absent on disk", good(a) + good(b), []string{a}, []string{a, b}, true, b},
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
			out, err := exec.Command("bash", append([]string{"check-checksums.sh", dir}, tt.args...)...).CombinedOutput()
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

func releaseHandler(t *testing.T) http.Handler {
	archive := installArchive(t)
	asset := "lorvik_" + runtime.GOOS + "_" + map[string]string{"amd64": "amd64", "arm64": "arm64"}[runtime.GOARCH] + ".tar.gz"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case asset:
			_, _ = w.Write(archive)
		case "checksums.txt":
			_, _ = w.Write([]byte(sum(string(archive)) + "  " + asset + "\n"))
		default:
			http.NotFound(w, r)
		}
	})
}

func runInstall(t *testing.T, base string, env ...string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	dir := t.TempDir()
	cmd := exec.Command("sh", "../install.sh")
	cmd.Env = append(os.Environ(), append([]string{"LORVIK_DOWNLOAD_BASE=" + base, "LORVIK_INSTALL_DIR=" + dir, "HOME=" + dir}, env...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestInstallSource(t *testing.T) {
	t.Parallel()
	plain := httptest.NewServer(releaseHandler(t))
	t.Cleanup(plain.Close)

	var plainHits atomic.Int32
	counting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plainHits.Add(1)
		releaseHandler(t).ServeHTTP(w, r)
	}))
	t.Cleanup(counting.Close)

	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(redirecting.Close)

	downgrade := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, counting.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(downgrade.Close)
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: downgrade.Certificate().Raw})
	if err := os.WriteFile(caFile, cert, 0o600); err != nil {
		t.Fatal(err)
	}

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
	t.Run("localhost with a user part that hides another host is refused", func(t *testing.T) {
		t.Parallel()
		out, err := runInstall(t, "http://localhost:80@mirror.invalid/lorvik")
		if err == nil || !strings.Contains(out, "refusing") {
			t.Errorf("want a refusal, got err=%v\n%s", err, out)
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
	t.Run("a redirect from https to http is refused", func(t *testing.T) {
		t.Parallel()
		out, err := runInstall(t, downgrade.URL, "CURL_CA_BUNDLE="+caFile)
		if err == nil {
			t.Errorf("install followed a downgrade:\n%s", out)
		}
		if n := plainHits.Load(); n != 0 {
			t.Errorf("the http server was asked %d times", n)
		}
	})
}
