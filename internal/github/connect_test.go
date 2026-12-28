// Tests for the connection: the token, resolved before the first call, and
// the API root it is made for.
package github_test

import (
	"path/filepath"
	"strings"
	"testing"

	"go.farcloser.world/xos"

	"github.com/farcloser/limen/internal/github"
)

// TestConnectNoToken: no token in the environment and no gh on PATH is one
// error naming both ways in, not an audit of "cannot verify" findings.
func TestConnectNoToken(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("PATH", t.TempDir())

	_, err := github.Connect(t.Context())
	if err == nil {
		t.Fatal("Connect() = nil with no token and no gh on PATH")
	}

	for _, want := range []string{"GH_TOKEN", "gh auth login"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Connect() error should mention %q, got: %v", want, err)
		}
	}
}

// TestConnectEnvironmentToken: a token in the environment is the
// credential, gh asked nothing; GITHUB_TOKEN is what Actions sets.
func TestConnectEnvironmentToken(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "from-actions")
	t.Setenv("PATH", t.TempDir())

	if _, err := github.Connect(t.Context()); err != nil {
		t.Fatalf("Connect() = %v with GITHUB_TOKEN set", err)
	}
}

// TestConnectRefusesCleartext: an API root that is not https is refused
// before the token is sent anywhere, the variable named.
func TestConnectRefusesCleartext(t *testing.T) {
	t.Setenv("GH_TOKEN", "test")
	t.Setenv("GITHUB_API_URL", "http://127.0.0.1:1")

	_, err := github.Connect(t.Context())
	if err == nil || !strings.Contains(err.Error(), "GITHUB_API_URL") {
		t.Errorf("Connect() = %v, want a refusal naming GITHUB_API_URL", err)
	}
}

// TestConnectRootsFile: a file of authorities that is not there, or that
// holds none, is an error naming the variable, and never the system's
// authorities in its place.
func TestConnectRootsFile(t *testing.T) {
	t.Setenv("GH_TOKEN", "test")

	dir := t.TempDir()

	for name, content := range map[string]*string{
		"no such file":   nil,
		"an empty file":  new(""),
		"no certificate": new("not a certificate\n"),
	} {
		file := filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".pem")

		if content != nil {
			if err := xos.WriteFile(file, []byte(*content), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		t.Setenv("SSL_CERT_FILE", file)

		if _, err := github.Connect(t.Context()); err == nil || !strings.Contains(err.Error(), "SSL_CERT_FILE") {
			t.Errorf("%s: Connect() = %v, want an error naming SSL_CERT_FILE", name, err)
		}
	}
}
