// Package githubtest stands a GitHub API up for a test: a server of the
// test's own, which the code under test reaches as it reaches GitHub.
package githubtest

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"go.farcloser.world/xos"
)

const filePermissions = 0o600

// Serve starts an API server answering with handler and points the process
// at it for the length of the test: the API root, the authority its
// certificate is under, and a token, so that no gh is asked. The environment
// is the process's: a test that calls Serve is serial.
func Serve(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()

	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)

	roots := filepath.Join(t.TempDir(), "roots.pem")
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})

	if err := xos.WriteFile(roots, certificate, filePermissions); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GITHUB_API_URL", server.URL)
	t.Setenv("SSL_CERT_FILE", roots)
	t.Setenv("GH_TOKEN", "test")

	return server
}
