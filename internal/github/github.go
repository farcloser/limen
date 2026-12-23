// Package github audits a repository's GitHub settings against the canonical
// baseline of design/LIMEN-GITHUB.md and remediates what is safe to remediate.
//
// The baseline is a floor: a repository may be stricter than it, never looser.
// Every check yields one of four verdicts: ok, fail (below the floor and
// auto-fixable), advisory (below the floor but never auto-fixed — people,
// credentials, and anything whose change could lock someone out), and
// unverifiable (the API cannot answer under the current token — reported
// distinctly, never counted as ok: what cannot be verified does not pass).
//
// The API is fragglerock's GitHub client, over one connection pool for the
// run ([Connect]); gh owns the identity (the token is GH_TOKEN or
// GITHUB_TOKEN from the environment, as CI sets it, else what `gh auth token`
// prints), so limen stores no credential and the same run works on a laptop
// and in CI.
package github

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"go.farcloser.world/fragglerock"
	api "go.farcloser.world/fragglerock/github"
	"go.farcloser.world/xhttp"
	"go.farcloser.world/xhttp/retry"
)

// Status is the verdict of one settings check.
type Status string

// The four verdicts (see the package documentation).
const (
	StatusOK           Status = "ok"
	StatusFail         Status = "fail"
	StatusAdvisory     Status = "advisory"
	StatusUnverifiable Status = "unverifiable"
)

// Finding is the result of one settings check against one repository.
type Finding struct {
	// Target names what was audited, and is set only by runs that audit
	// more than one thing (AuditMany): a single-target report has nothing
	// to disambiguate, and stamping it would change that report's JSON.
	Target  string `json:"target,omitempty"`
	Check   string `json:"check"`
	Status  Status `json:"status"`
	Current string `json:"current,omitempty"`
	Desired string `json:"desired,omitempty"`
	Message string `json:"message"`
}

// OK reports whether the finding needs no attention.
func (f Finding) OK() bool { return f.Status == StatusOK }

// AllOK reports whether every finding passed: any fail, advisory, or
// unverifiable verdict counts as non-compliant.
func AllOK(findings []Finding) bool {
	for _, finding := range findings {
		if !finding.OK() {
			return false
		}
	}

	return true
}

// Connection is GitHub as one run reaches it: what reads and what writes,
// under the run's token, on one connection pool.
type Connection struct {
	read  *api.Reader
	write *api.Writer
}

// client is a connection and the one thing an audit targets with it: a
// repository, or an organization.
type client struct {
	read  *api.Reader
	write *api.Writer
	owner string
	// repo is empty when the target is the organization itself.
	repo string
}

// repository targets one repository ("owner/name" slug).
func (c *Connection) repository(slug string) client {
	owner, name, _ := strings.Cut(slug, "/")

	return client{read: c.read, write: c.write, owner: owner, repo: name}
}

// organization targets one organization.
func (c *Connection) organization(org string) client {
	return client{read: c.read, write: c.write, owner: org}
}

// The connection's own settings.
const (
	// apiURLEnv names the API root. GitHub Actions sets it to GitHub's; a
	// GitHub Enterprise Server has its own.
	apiURLEnv = "GITHUB_API_URL"
	// rootsEnv names a file of the certificate authorities trusted in place
	// of the system's, in PEM, as it does for curl and for Go on Linux: Go
	// reads it on no other system, and the API root may be a server under an
	// authority the system does not know.
	rootsEnv  = "SSL_CERT_FILE"
	userAgent = "limen"
	// retryWait bounds how long a rate limit's Retry-After is honoured.
	retryWait = 60 * time.Second
	// unnamedWait is the wait before the retry of a limit that names none.
	unnamedWait = 2 * time.Second
)

// errNoToken is a run with no credential to carry.
var errNoToken = errors.New("no GitHub token")

// errRoots is a file of certificate authorities that holds none.
var errRoots = errors.New("no certificate in the file " + rootsEnv + " names")

// errOrgEnforced marks a write the repository cannot win: the setting belongs
// to an enforced organization code security configuration.
var errOrgEnforced = errors.New("setting is owned by an enforced organization code security configuration")

// Connect resolves the token and returns the run's connection: one error
// naming the cause for a run that has no credential, or an API root that
// cannot be asked, in place of an audit whose every check cannot be verified.
func Connect(ctx context.Context) (*Connection, error) {
	credential, err := token(ctx)
	if err != nil {
		return nil, err
	}

	// GitHub's API agrees no key exchange above X25519 and is known by keys
	// on a curve of 256 bits: the levels are the ones it has, not a choice.
	config := xhttp.Config{TLS: xhttp.Legacy, Certificates: xhttp.AnyKeys, UserAgent: userAgent}

	if file := os.Getenv(rootsEnv); file != "" {
		config.Roots, err = roots(file)
		if err != nil {
			return nil, err
		}
	}

	// A rate limit, the 403 GitHub answers one with included, is waited for
	// once, as long as GitHub asks and no longer than retryWait. A server
	// fault is not asked again: it is reported, as the finding it makes
	// unverifiable.
	httpClient := xhttp.NewClient(config)
	httpClient.Transport = retry.NewTransport(httpClient.Transport, retry.Options{
		Retries:       1,
		Backoff:       unnamedWait,
		MaxRetryAfter: retryWait,
		Statuses:      []int{http.StatusTooManyRequests},
		Limited:       api.Limited,
	})

	root := api.DefaultBaseURL
	if named := os.Getenv(apiURLEnv); named != "" {
		root = named
	}

	reader, err := api.NewReader(httpClient, root, credential)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", apiURLEnv, err)
	}

	writer, err := api.NewWriter(httpClient, root, credential)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", apiURLEnv, err)
	}

	return &Connection{read: reader, write: writer}, nil
}

// roots reads the certificate authorities of a PEM file.
func roots(file string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(file) // #nosec G304 G703 -- the file the environment names, as curl reads it.
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rootsEnv, err)
	}

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%w: %s", errRoots, file)
	}

	return pool, nil
}

// token is the credential every call carries: GH_TOKEN or GITHUB_TOKEN from
// the environment, what CI sets; else what `gh auth token` prints, the gh on
// PATH owning the laptop's identity. limen stores none.
func token(ctx context.Context) (string, error) {
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value, nil
		}
	}

	return ghToken(ctx)
}

// ghToken asks the gh on PATH for the token of the account it is signed in as.
func ghToken(ctx context.Context) (string, error) {
	var stdout, stderr bytes.Buffer

	// gh on the hermetic PATH; fixed arguments.
	cmd := exec.CommandContext(ctx, "gh", "auth", "token") // #nosec G204 -- see above.
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		detail := condenseStderr(stderr.String())
		if detail != "" {
			detail = ": " + detail
		}

		return "", fmt.Errorf("%w: set GH_TOKEN, or sign in with `gh auth login` (gh auth token: %w%s)",
			errNoToken, err, detail)
	}

	value := strings.TrimSpace(stdout.String())
	if value == "" {
		return "", fmt.Errorf("%w: `gh auth token` printed nothing; sign in with `gh auth login`", errNoToken)
	}

	return value, nil
}

// absent reports whether GitHub answered that there is no such thing, or
// none the token may see: the answer of the endpoints that say "off" by
// their status, and of a path that does not exist.
func absent(err error) bool {
	return errors.Is(err, fragglerock.ErrNotFound)
}

// refusal phrases the one refusal that is not a failure to fix but a
// statement about who owns the setting: an organization code security
// configuration governs it, and the repository endpoint refuses every
// attempt until the organization's own object changes.
func (c client) refusal(err error) error {
	if !errors.Is(err, api.ErrEnforced) {
		return err
	}

	return fmt.Errorf(
		"%w: run `limen github fix -org %s` — the repository endpoint refuses every attempt while the configuration stands",
		errOrgEnforced,
		c.owner,
	)
}

// condenseStderr reduces gh's stderr to a single readable line: aqua's
// lazy-install log lines (the shim may be downloading gh itself) are dropped,
// the rest is joined, and the result is capped.
func condenseStderr(raw string) string {
	const maxErrLen = 200

	var kept []string

	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, "program=aqua") || strings.Contains(line, `"level":"WARN"`) {
			continue
		}

		kept = append(kept, line)
	}

	message := strings.Join(kept, " · ")
	if len(message) > maxErrLen {
		message = message[:maxErrLen] + "…"
	}

	return message
}
