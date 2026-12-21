// Package pins is the one place a repository declares the artifacts it
// fetches by hand — a kernel tarball, a toolchain release, a source archive —
// pinned by digest, the way aqua.yaml declares tools. The file is data the
// build reads back (`limen pins get`), Renovate moves (the shared preset
// watches every pins.yaml), and limen keeps honest (`limen pins refresh`
// recomputes a digest after a version bump, through the verifier the entry
// declares; the `pins` rule fails a digest that no longer matches its
// version). Nothing about a pin lives anywhere else, so nothing drifts.
//
// The format is a fixed YAML shape, parsed by hand like aqua.yaml so limen
// keeps zero external dependencies:
//
//	pins:
//	  - name: app
//	    renovate: github-releases example/app
//	    version: 1.2.3
//	    url: https://github.com/example/app/releases/download/v${version}/app.tar.gz
//	    verify: github-attestation example/app example/app/.github/workflows/release.yaml refs/tags/v${version}
//	    digest:
//	      version: 1.2.3
//	      source: <64 hex>
//	      sha256: <64 hex>
//
// Two-space indentation, one scalar per line, comments and blank lines
// anywhere. `version` is what moves; `digest.version` records what the
// sha256 was computed for, and `digest.source` what it was computed from, a
// fingerprint of the url and the verify line as they resolved, so a stale
// digest is visible without the network: one left behind by a bump, and one
// left behind by an edit of the url or of the verification.
// A new entry leaves `digest:` out: `limen pins refresh` writes it.
// The `renovate` line, the optional `extract-version` and `versioning` lines,
// the `version` line and the optional `commit` line come in that order with
// nothing else between them: that is the block the shared preset's regex
// reads.
//
// An upstream with no releases or tags is pinned to a commit: `version` is
// the branch Renovate follows, `commit` the commit, `${commit}` names it in
// the url, and `digest.commit` records what the sha256 was computed for
// beside `digest.version`. Renovate reads `commit` as the digest and proposes
// the branch's new head as its replacement. The shape is in book/tooling.md,
// "Pinned artifacts beyond aqua".
package pins

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// File is the manifest's path, at the repository root.
const File = "pins.yaml"

// The fields of one entry, in the order the file carries them.
const (
	fieldName           = "name"
	fieldRenovate       = "renovate"
	fieldExtractVersion = "extract-version"
	fieldVersioning     = "versioning"
	fieldVersion        = "version"
	fieldCommit         = "commit"
	fieldURL            = "url"
	fieldVerify         = "verify"
	fieldDigest         = "digest"
	fieldSource         = "source"
	fieldSHA256         = "sha256"
)

// Verification methods: how a digest is obtained for the artifact at url.
const (
	// VerifyDownload hashes the bytes at url; TLS is the whole guarantee.
	VerifyDownload = "download"
	// VerifyGitHubAttestation downloads the artifact and has `gh attestation
	// verify` accept it before hashing it, for the three things the entry
	// names: the repository it was built from (`--repo <owner/repo>`), the
	// workflow that attested (`--signer-workflow`) and the ref that workflow
	// ran on, a template (`--source-ref refs/tags/v${version}`). All three
	// are required: what an entry leaves open is accepted, any workflow of
	// the repository without the signer, and any release of it without the
	// ref, an earlier one's file of the same name included. A reusable
	// workflow signs from a ref of its own for every repository that calls
	// it, so its name says neither the repository nor the release; no entry
	// is asked whether its signer is one.
	VerifyGitHubAttestation = "github-attestation"
	// VerifyGitHubReleaseAsset downloads the artifact and has `gh release
	// verify-asset <tag> --repo <owner/repo>` accept it before hashing it
	// (GitHub's own attestation of an immutable release, which `gh
	// attestation verify` does not see). The tag is ${version} unless a
	// second argument templates it (`v${version}`).
	VerifyGitHubReleaseAsset = "github-release-asset"
	// VerifyCosignSums fetches a SHA256SUMS file and its cosign bundle, has
	// `cosign verify-blob` accept the pair for the given identity and issuer,
	// and takes the artifact's line; the artifact itself is not downloaded.
	// When the issuer is GitHub Actions', a fifth and a sixth argument are
	// required, the repository (owner/repo) and the ref the workflow ran on,
	// a template (`refs/tags/v${version}`), and both are required of the
	// certificate: it carries them in extensions cosign checks only when
	// asked, and an identity that is a reusable workflow names neither. No
	// other issuer's certificate carries them, and no other entry gives them.
	VerifyCosignSums = "cosign-sha256sums"
	// VerifyPGPSums fetches a PGP-clearsigned sums file and the signer's
	// public key block, verifies the signature in-process against the key
	// whose fingerprint the entry pins, and takes the artifact's line from the
	// signed text; the artifact itself is not downloaded. The key's URL is
	// transport, the fingerprint is the trust.
	VerifyPGPSums = "pgp-sha256sums"
	// VerifyPGPDetached downloads the artifact, the detached OpenPGP
	// signature an upstream publishes beside it (armored or binary) and the
	// signer's public key block, verifies the signature in-process over the
	// downloaded bytes against the key whose fingerprint the entry pins, and
	// hashes the bytes it verified. The key's URL is transport, the
	// fingerprint is the trust.
	VerifyPGPDetached = "pgp-detached"
	// VerifyCMS downloads the artifact, the detached CMS signature a vendor
	// publishes beside it and the CA's root certificate, verifies the
	// signature in-process over the downloaded bytes (limen's own reader of
	// RFC 5652 SignedData), and requires the signer's certificate to match
	// the subject regexp and to chain to the root whose SHA-256 fingerprint
	// the entry pins; then hashes the bytes it verified. The root's URL is
	// transport, the fingerprint is the trust.
	VerifyCMS = "cms"
)

// RenovateManual is the datasource of a pin no Renovate datasource serves,
// bumped by hand: the one word, no depName, so the shared preset's regex
// (which needs both) leaves the entry alone.
const RenovateManual = "manual"

// repositoryRE is a repository named for gh and for cosign, owner/repo.
var repositoryRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9._-]+$`)

// signerWorkflowRE is a workflow named for gh as an attestation's signer,
// owner/repo/.github/workflows/<file>.yaml with an optional @ref, the form
// gh matches; the ref holds the signer to a commit or a tag of it.
var signerWorkflowRE = regexp.MustCompile(
	`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9._-]+/\.github/workflows/[A-Za-z0-9._-]+\.ya?ml(@[A-Za-z0-9._/-]+)?$`,
)

// refRE is a git ref as a template, a tag's or a branch's in full, with
// ${name} references where the version goes.
var refRE = regexp.MustCompile(`^refs/(heads|tags)/([A-Za-z0-9._/+-]|\$\{[^}]*\})+$`)

// actionsIssuer is the OIDC issuer of a certificate GitHub Actions asked
// for: the one whose certificates say which repository and which ref the
// workflow ran for.
const actionsIssuer = "https://token.actions.githubusercontent.com"

// cosignRef is where cosign-sha256sums' ref stands among its arguments, the
// repository before it.
const cosignRef = 5

// arity is how many arguments a method takes after its name.
type arity struct{ min, max int }

// verifyArity is each method's arity.
//
//nolint:gochecknoglobals // immutable table.
var verifyArity = map[string]arity{
	VerifyDownload:           {0, 0},
	VerifyGitHubAttestation:  {3, 3},
	VerifyGitHubReleaseAsset: {1, 2},
	VerifyCosignSums:         {4, 6},
	VerifyPGPSums:            {3, 3},
	VerifyPGPDetached:        {3, 3},
	VerifyCMS:                {4, 4},
}

var (
	// ErrSyntax is a file that does not have the shape.
	ErrSyntax = errors.New("pins.yaml: not the pins shape")
	// ErrEntry is an entry with a missing, malformed, or unknown field.
	ErrEntry = errors.New("pins.yaml: invalid entry")
	// ErrNoSuchPin is a name the manifest does not carry.
	ErrNoSuchPin = errors.New("no such pin")
	// ErrNoSuchField is a field `limen pins get` does not serve.
	ErrNoSuchField = errors.New("no such field")
	// ErrUnpinned is an entry whose digest `limen pins refresh` has not
	// written yet.
	ErrUnpinned = errors.New("no digest yet (run `limen pins refresh`)")
)

var (
	nameRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	sha256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)
	commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// fingerprintRE is a v4 OpenPGP fingerprint as the manifest carries it:
	// forty hex digits, no spaces (the arguments split on whitespace).
	fingerprintRE = regexp.MustCompile(`^[0-9A-Fa-f]{40}$`)
	// templateVarRE is a ${name} reference in the url or a method argument.
	templateVarRE = regexp.MustCompile(`\$\{([^}]*)\}`)
)

// Entry is one pinned artifact.
type Entry struct {
	Name    string
	Version string
	// Commit is the pinned commit of a branch, when the pin is one; Version
	// is then the branch.
	Commit string
	// Renovate is the datasource and the depName, as the shared preset
	// reads them; ExtractVersion and Versioning are its optional companions.
	Renovate       []string
	ExtractVersion string
	Versioning     string
	// URL is the template, its variables unexpanded (see variables).
	URL string
	// Verify is the method followed by its arguments, templates unexpanded.
	Verify []string
	// DigestVersion and DigestCommit are the version and the commit the
	// SHA256 was computed for, DigestSource the fingerprint of what it was
	// computed from (see Source).
	DigestVersion string
	DigestCommit  string
	DigestSource  string
	SHA256        string

	// Line indexes into the manifest: the digest's, for the in-place
	// rewrite, with its `digest:` header and the entry's last line, where a
	// missing digest goes; the Renovate block's, to hold it to the order the
	// preset reads.
	digestLine         int
	lastLine           int
	digestVersionLine  int
	digestCommitLine   int
	digestSourceLine   int
	sha256Line         int
	renovateLine       int
	extractVersionLine int
	versioningLine     int
	versionLine        int
	commitLine         int
}

// ManualBump reports whether the entry's version moves by hand: its
// renovate line is the one word manual, which the preset's regex never reads.
func (e Entry) ManualBump() bool { return len(e.Renovate) == 1 && e.Renovate[0] == RenovateManual }

// Stale reports whether the digest is not the entry's as it stands: computed
// for another version or commit than the one pinned now — the state a
// Renovate bump leaves behind until a refresh — or from another url or
// through another verification than the entry declares now, or never
// computed. A digest that records no source is stale: nothing says which
// url and which verification it stands for.
func (e Entry) Stale() bool {
	return e.DigestVersion != e.Version || e.DigestCommit != e.Commit || e.DigestSource != e.Source()
}

// Source fingerprints what the entry's digest is computed from: the sha256
// of the resolved url and, on a second line, the verify method and its
// resolved arguments. The digest block records it, so an edit of either
// shows as a stale digest. It names inputs, it secures nothing.
func (e Entry) Source() string {
	verify := strings.Join(append([]string{e.Method()}, e.VerifyArgs()...), " ")
	sum := sha256.Sum256([]byte(e.ResolvedURL() + "\n" + verify))

	return hex.EncodeToString(sum[:])
}

// Pinned reports whether the entry carries a digest at all.
func (e Entry) Pinned() bool { return e.sha256Line >= 0 }

// ResolvedURL is the url with the version substituted.
func (e Entry) ResolvedURL() string { return e.expand(e.URL) }

// VerifyArgs are the method's arguments with the version substituted.
func (e Entry) VerifyArgs() []string {
	out := make([]string, 0, len(e.Verify)-1)
	for _, arg := range e.Verify[1:] {
		out = append(out, e.expand(arg))
	}

	return out
}

// Method is the verification method's name.
func (e Entry) Method() string { return e.Verify[0] }

// label names the pin's position for messages: the version, with the commit
// when the pin is one.
func (e Entry) label() string {
	if e.Commit == "" {
		return e.Version
	}

	return e.Version + "@" + e.Commit
}

// variables are the template's: ${version}, ${major} (the version up to its
// first dot, the way kernel.org names its series directories), ${commit}
// when the pin is one, and, under a `regex:` versioning, each named group as
// the version matches it — a tag whose asset spells the version differently
// (R_2_8_5, expat-2.8.5.tar.gz) is rebuilt from its groups. A group named
// major replaces the default.
func (e Entry) variables() map[string]string {
	major, _, _ := strings.Cut(e.Version, ".")
	vars := map[string]string{"version": e.Version, "major": major}

	if e.Commit != "" {
		vars["commit"] = e.Commit
	}

	pattern, isRegex := strings.CutPrefix(e.Versioning, "regex:")
	if !isRegex {
		return vars
	}

	groups, err := regexp.Compile(pattern)
	if err != nil {
		return vars
	}

	match := groups.FindStringSubmatch(e.Version)
	if match == nil {
		return vars
	}

	for index, name := range groups.SubexpNames() {
		if name != "" && name != "version" {
			vars[name] = match[index]
		}
	}

	return vars
}

// expand substitutes the template variables; a reference to anything else is
// left as written, which validate refuses.
func (e Entry) expand(s string) string {
	vars := e.variables()

	return templateVarRE.ReplaceAllStringFunc(s, func(ref string) string {
		if value, ok := vars[ref[2:len(ref)-1]]; ok {
			return value
		}

		return ref
	})
}

// unknownVariable is the first ${…} in the url or the method's arguments
// that is not a template variable, or "".
func (e Entry) unknownVariable() string {
	vars := e.variables()

	for _, template := range append([]string{e.URL}, e.Verify...) {
		for _, ref := range templateVarRE.FindAllStringSubmatch(template, -1) {
			if _, ok := vars[ref[1]]; !ok {
				return ref[0]
			}
		}
	}

	return ""
}

// Manifest is a parsed pins.yaml: the entries and the lines they came from.
type Manifest struct {
	Entries []Entry
	lines   []string
}

// Parse reads a pins.yaml. Every entry is validated on the way in: a file
// that parses is a file every command can act on.
func Parse(data []byte) (Manifest, error) {
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")

	pass := parser{manifest: Manifest{lines: lines}}

	for index, raw := range lines {
		if err := pass.line(index, raw); err != nil {
			return Manifest{}, err
		}
	}

	if !pass.inPins {
		return Manifest{}, fmt.Errorf("%w: no `pins:` section", ErrSyntax)
	}

	seen := map[string]bool{}

	for _, entry := range pass.manifest.Entries {
		if err := entry.validate(); err != nil {
			return Manifest{}, err
		}

		if err := pass.manifest.blockIsContiguous(entry); err != nil {
			return Manifest{}, err
		}

		if seen[entry.Name] {
			return Manifest{}, fmt.Errorf("%w: %q is declared twice", ErrEntry, entry.Name)
		}

		seen[entry.Name] = true
	}

	return pass.manifest, nil
}

// parser is the state of one pass over the lines: inside `pins:` or not,
// inside an entry's `digest:` mapping or not, and the entry being filled.
type parser struct {
	manifest Manifest
	current  *Entry
	inPins   bool
	inDigest bool
}

// The indentation columns of the shape: entries, their fields, the digest's.
const (
	entryIndent  = 2
	fieldIndent  = 4
	digestIndent = 6
)

// line consumes one line of the file.
func (p *parser) line(index int, raw string) error {
	line := strings.TrimRight(raw, " \t")
	trimmed := strings.TrimSpace(line)

	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return nil
	}

	indent := len(line) - len(strings.TrimLeft(line, " "))

	switch {
	case indent == 0:
		return p.top(index, trimmed)
	case !p.inPins:
		return fmt.Errorf("%w: line %d: content before `pins:`", ErrSyntax, index+1)
	case indent == entryIndent && strings.HasPrefix(trimmed, "- "):
		p.manifest.Entries = append(p.manifest.Entries, newEntry())
		p.current = &p.manifest.Entries[len(p.manifest.Entries)-1]
		p.current.lastLine = index
		p.inDigest = false

		return setField(p.current, strings.TrimPrefix(trimmed, "- "), index)
	case p.current == nil:
		return fmt.Errorf("%w: line %d: field outside an entry", ErrSyntax, index+1)
	case indent == fieldIndent:
		p.current.lastLine = index

		p.inDigest = trimmed == fieldDigest+":"
		if p.inDigest {
			p.current.digestLine = index

			return nil
		}

		return setField(p.current, trimmed, index)
	case indent == digestIndent && p.inDigest:
		p.current.lastLine = index

		return setDigestField(p.current, trimmed, index)
	default:
		return fmt.Errorf("%w: line %d: unexpected indentation", ErrSyntax, index+1)
	}
}

// top consumes a line at column zero: only `pins:`, once.
func (p *parser) top(index int, trimmed string) error {
	if trimmed != "pins:" {
		return fmt.Errorf("%w: line %d: only a top-level `pins:` is allowed, got %q",
			ErrSyntax, index+1, trimmed)
	}

	if p.inPins {
		return fmt.Errorf("%w: line %d: `pins:` declared twice", ErrSyntax, index+1)
	}

	p.inPins = true

	return nil
}

// newEntry is an entry with every line index unset.
func newEntry() Entry {
	return Entry{
		digestLine: -1, lastLine: -1, digestVersionLine: -1, digestCommitLine: -1, digestSourceLine: -1, sha256Line: -1,
		renovateLine: -1, extractVersionLine: -1, versioningLine: -1, versionLine: -1, commitLine: -1,
	}
}

// setField records one `key: value` line of the entry.
func setField(entry *Entry, field string, line int) error {
	key, value, err := splitField(field, line)
	if err != nil {
		return err
	}

	switch key {
	case fieldName:
		entry.Name = value
	case fieldRenovate:
		entry.Renovate = strings.Fields(value)
		entry.renovateLine = line
	case fieldExtractVersion:
		entry.ExtractVersion = value
		entry.extractVersionLine = line
	case fieldVersioning:
		entry.Versioning = value
		entry.versioningLine = line
	case fieldVersion:
		entry.Version = value
		entry.versionLine = line
	case fieldCommit:
		entry.Commit = value
		entry.commitLine = line
	case fieldURL:
		entry.URL = value
	case fieldVerify:
		entry.Verify = strings.Fields(value)
	default:
		return fmt.Errorf("%w: line %d: unknown field %q", ErrEntry, line+1, key)
	}

	return nil
}

// setDigestField records one line of the digest mapping.
func setDigestField(entry *Entry, field string, line int) error {
	key, value, err := splitField(field, line)
	if err != nil {
		return err
	}

	switch key {
	case fieldVersion:
		entry.DigestVersion = value
		entry.digestVersionLine = line
	case fieldCommit:
		entry.DigestCommit = value
		entry.digestCommitLine = line
	case fieldSource:
		entry.DigestSource = value
		entry.digestSourceLine = line
	case fieldSHA256:
		entry.SHA256 = value
		entry.sha256Line = line
	default:
		return fmt.Errorf("%w: line %d: unknown digest field %q", ErrEntry, line+1, key)
	}

	return nil
}

// splitField splits `key: value`, dropping a trailing comment.
func splitField(field string, line int) (key, value string, err error) {
	key, value, found := strings.Cut(field, ":")
	if !found || strings.TrimSpace(key) == "" {
		return "", "", fmt.Errorf("%w: line %d: expected `key: value`, got %q", ErrSyntax, line+1, field)
	}

	value = strings.TrimSpace(value)
	if hash := strings.Index(value, " #"); hash >= 0 {
		value = strings.TrimSpace(value[:hash])
	}

	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') &&
		value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}

	return strings.TrimSpace(key), value, nil
}

// validate is the entry's shape: every field present, well-formed, and the
// verification method known with its arity.
func (e Entry) validate() error {
	label := e.Name
	if label == "" {
		label = "(unnamed)"
	}

	switch {
	case !nameRE.MatchString(e.Name):
		return fmt.Errorf("%w: %s: name must match %s", ErrEntry, label, nameRE)
	case e.Version == "":
		return fmt.Errorf("%w: %s: no version", ErrEntry, label)
	case len(e.Renovate) == 2 && e.Renovate[0] == RenovateManual:
		return fmt.Errorf(
			"%w: %s: renovate %s takes no depName: the version moves by hand",
			ErrEntry,
			label,
			RenovateManual,
		)
	case len(e.Renovate) != 2 && !e.ManualBump():
		return fmt.Errorf("%w: %s: renovate must be `<datasource> <depName>`, or `%s` for a pin no datasource"+
			" serves (extract-version and versioning are their own lines)", ErrEntry, label, RenovateManual)
	case e.URL == "":
		return fmt.Errorf("%w: %s: no url", ErrEntry, label)
	case len(e.Verify) == 0:
		return fmt.Errorf("%w: %s: no verify method (one of %s)", ErrEntry, label, strings.Join(Methods(), ", "))
	case (e.digestVersionLine < 0) != (e.sha256Line < 0):
		return fmt.Errorf("%w: %s: digest needs both version and sha256, or neither"+
			" (leave digest out and `limen pins refresh` writes it)", ErrEntry, label)
	case e.Pinned() && !sha256RE.MatchString(e.SHA256):
		return fmt.Errorf("%w: %s: sha256 must be 64 hex characters", ErrEntry, label)
	case e.commitLine >= 0 && !commitRE.MatchString(e.Commit):
		return fmt.Errorf("%w: %s: commit must be 40 hex characters", ErrEntry, label)
	case e.digestCommitLine >= 0 && e.commitLine < 0:
		return fmt.Errorf("%w: %s: digest.commit without a commit line", ErrEntry, label)
	case e.digestSourceLine >= 0 && !sha256RE.MatchString(e.DigestSource):
		return fmt.Errorf("%w: %s: digest.source must be 64 hex characters (`limen pins refresh` writes it)",
			ErrEntry, label)
	}

	want, known := verifyArity[e.Verify[0]]
	if !known {
		return fmt.Errorf("%w: %s: unknown verify method %q (one of %s)",
			ErrEntry, label, e.Verify[0], strings.Join(Methods(), ", "))
	}

	if got := len(e.Verify) - 1; got < want.min || got > want.max {
		// The three an entry written before the ref was required lacks one of.
		if e.Verify[0] == VerifyGitHubAttestation {
			return fmt.Errorf("%w: %s: verify %s takes the repository (owner/repo), the signer workflow and the"+
				" ref that workflow ran on (`refs/tags/v${version}`), got %d argument(s)",
				ErrEntry, label, VerifyGitHubAttestation, got)
		}

		return fmt.Errorf("%w: %s: verify %s takes %d to %d argument(s), got %d",
			ErrEntry, label, e.Verify[0], want.min, want.max, got)
	}

	if err := e.validateMethodArguments(label); err != nil {
		return err
	}

	if ref := e.unknownVariable(); ref != "" {
		return fmt.Errorf("%w: %s: %s is not a template variable (${version}, ${major}, ${commit} of a"+
			" commit pin, or a named group of a regex: versioning that matches the version)", ErrEntry, label, ref)
	}

	return e.validateOrder()
}

// validateMethodArguments holds a method's arguments to their shapes: the
// PGP fingerprint; the cms signer regexp, which compiles, and its SHA-256
// fingerprint; the cosign repository where the identity is a lane's.
func (e Entry) validateMethodArguments(label string) error {
	switch e.Verify[0] {
	case VerifyGitHubAttestation:
		return e.validateAttestation(label)
	case VerifyCosignSums:
		return e.validateCosign(label)
	case VerifyPGPSums, VerifyPGPDetached:
		if !fingerprintRE.MatchString(e.Verify[3]) {
			return fmt.Errorf("%w: %s: verify %s: the fingerprint must be 40 hex digits without spaces, got %q",
				ErrEntry, label, e.Verify[0], e.Verify[3])
		}
	case VerifyCMS:
		return e.validateCMS(label)
	}

	return nil
}

// validateAttestation holds github-attestation's arguments to gh's shapes:
// the repository owner/repo, the signer a workflow path, the ref a ref.
func (e Entry) validateAttestation(label string) error {
	if !repositoryRE.MatchString(e.Verify[1]) {
		return fmt.Errorf("%w: %s: verify %s: the repository must be owner/repo, got %q",
			ErrEntry, label, VerifyGitHubAttestation, e.Verify[1])
	}

	if !signerWorkflowRE.MatchString(e.Verify[2]) {
		return fmt.Errorf("%w: %s: verify %s: the signer workflow must be owner/repo/.github/workflows/<file>.yaml"+
			" (an @ref may follow), got %q", ErrEntry, label, VerifyGitHubAttestation, e.Verify[2])
	}

	return validateRef(label, VerifyGitHubAttestation, e.Verify[3])
}

// validateCosign holds cosign-sha256sums' arguments to their shapes: the
// identity a regexp that compiles, the repository and the ref together or
// not at all, and both when the issuer is GitHub Actions'.
func (e Entry) validateCosign(label string) error {
	// cosign's regexp syntax is Go's.
	if _, err := regexp.Compile(e.Verify[3]); err != nil {
		return fmt.Errorf("%w: %s: verify %s: the identity regexp does not compile: %w",
			ErrEntry, label, VerifyCosignSums, err)
	}

	// The issuer is read as cosign is given it. A certificate of GitHub
	// Actions' says which repository and which ref it was issued for, and
	// what the entry does not require of it is accepted: any repository's
	// release, and any tag's, where the identity is a reusable workflow.
	switch given := len(e.Verify) - 1; {
	case given == cosignRef:
		return fmt.Errorf("%w: %s: verify %s: the repository comes with the ref the workflow ran on"+
			" (`refs/tags/v${version}`) as the sixth argument", ErrEntry, label, VerifyCosignSums)
	case given < cosignRef && e.expand(e.Verify[4]) == actionsIssuer:
		return fmt.Errorf("%w: %s: verify %s: the issuer is GitHub Actions', whose certificate says which"+
			" repository and which ref it was issued for; name the repository (owner/repo) as the fifth"+
			" argument and the ref (`refs/tags/v${version}`) as the sixth", ErrEntry, label, VerifyCosignSums)
	case given < cosignRef:
		return nil
	}

	if !repositoryRE.MatchString(e.Verify[5]) {
		return fmt.Errorf("%w: %s: verify %s: the repository must be owner/repo, got %q",
			ErrEntry, label, VerifyCosignSums, e.Verify[5])
	}

	return validateRef(label, VerifyCosignSums, e.Verify[6])
}

// validateRef holds a method's ref argument to a ref's shape, in full: the
// verifier is given it as written.
func validateRef(label, method, ref string) error {
	if !refRE.MatchString(ref) {
		return fmt.Errorf("%w: %s: verify %s: the ref must be a tag or a branch in full"+
			" (`refs/tags/v${version}`), got %q", ErrEntry, label, method, ref)
	}

	return nil
}

// validateCMS is the cms method's arguments.
func (e Entry) validateCMS(label string) error {
	if _, err := regexp.Compile(e.Verify[2]); err != nil {
		return fmt.Errorf("%w: %s: verify %s: the signer subject regexp does not compile: %w",
			ErrEntry, label, VerifyCMS, err)
	}

	if !sha256RE.MatchString(strings.ToLower(e.Verify[4])) {
		return fmt.Errorf("%w: %s: verify %s: the root fingerprint must be 64 hex digits without colons, got %q",
			ErrEntry, label, VerifyCMS, e.Verify[4])
	}

	return nil
}

// validateOrder holds the Renovate block to the order the preset's regex
// reads: renovate, then extract-version and versioning when present, then
// version, then commit when present, with nothing but blank and comment
// lines between. An entry written in another order parses, and Renovate
// never moves it.
func (e Entry) validateOrder() error {
	order := []int{e.renovateLine, e.extractVersionLine, e.versioningLine, e.versionLine, e.commitLine}

	previous := -1

	for _, line := range order {
		if line < 0 {
			continue
		}

		if line < previous {
			return fmt.Errorf("%w: %s: renovate, extract-version, versioning, version and commit must come in"+
				" that order, one after the other", ErrEntry, e.Name)
		}

		previous = line
	}

	return nil
}

// Methods lists the verification methods, sorted.
func Methods() []string {
	methods := make([]string, 0, len(verifyArity))
	for method := range verifyArity {
		methods = append(methods, method)
	}

	slices.Sort(methods)

	return methods
}

// Get serves one field of one pin to a build: version, commit, url
// (resolved), sha256.
func (m Manifest) Get(name, field string) (string, error) {
	for _, entry := range m.Entries {
		if entry.Name != name {
			continue
		}

		switch field {
		case fieldVersion:
			return entry.Version, nil
		case fieldCommit:
			if entry.Commit == "" {
				return "", fmt.Errorf("%w: %s pins no commit", ErrNoSuchField, name)
			}

			return entry.Commit, nil
		case fieldURL:
			return entry.ResolvedURL(), nil
		case fieldSHA256:
			if !entry.Pinned() {
				return "", fmt.Errorf("%w: %s", ErrUnpinned, name)
			}

			return entry.SHA256, nil
		default:
			return "", fmt.Errorf("%w: %q (one of version, commit, url, sha256)", ErrNoSuchField, field)
		}
	}

	return "", fmt.Errorf("%w: %q", ErrNoSuchPin, name)
}

// Stale lists the entries whose digest is not theirs as they stand: computed
// for another version or commit, from another url or through another
// verification, or never.
func (m Manifest) Stale() []string {
	var names []string

	for _, entry := range m.Entries {
		if entry.Stale() {
			names = append(names, entry.Name)
		}
	}

	return names
}

// Unpinned lists the entries that carry no digest yet.
func (m Manifest) Unpinned() []string {
	var names []string

	for _, entry := range m.Entries {
		if !entry.Pinned() {
			names = append(names, entry.Name)
		}
	}

	return names
}

// Text is the manifest as a file.
func (m Manifest) Text() string { return strings.Join(m.lines, "\n") + "\n" }

// String names the manifest's entries, for messages.
func (m Manifest) String() string { return strconv.Itoa(len(m.Entries)) + " pin(s)" }

// withDigest returns the manifest text with one entry's digest rewritten in
// place: its lines change, everything else is byte for byte the file the
// project wrote. An entry without one gets its digest block after its last
// line (or under its bare `digest:`), a commit pin whose digest has no
// `commit` line yet gets that line, a digest written before the source was
// recorded gets its `source` line, and the manifest is then parsed again,
// since every later line moved.
func (m Manifest) withDigest(index int, sum string) (Manifest, error) {
	entry := m.Entries[index]
	lines := slices.Clone(m.lines)
	indent := strings.Repeat(" ", digestIndent)

	source := indent + fieldSource + ": " + entry.Source()

	if !entry.Pinned() {
		block := []string{indent + fieldVersion + ": " + entry.Version}
		if entry.Commit != "" {
			block = append(block, indent+fieldCommit+": "+entry.Commit)
		}

		block = append(block, source, indent+fieldSHA256+": "+sum)

		insertAt := entry.digestLine + 1
		if entry.digestLine < 0 {
			block = append([]string{strings.Repeat(" ", fieldIndent) + fieldDigest + ":"}, block...)
			insertAt = entry.lastLine + 1
		}

		return Parse([]byte(strings.Join(slices.Insert(lines, insertAt, block...), "\n") + "\n"))
	}

	lines[entry.digestVersionLine] = rewriteScalar(lines[entry.digestVersionLine], entry.Version)
	lines[entry.sha256Line] = rewriteScalar(lines[entry.sha256Line], sum)

	// The lines the block lacks go after the ones it has: a commit pin's
	// `commit`, and the `source` of a digest written before it was recorded.
	var missing []string

	switch {
	case entry.Commit != "" && entry.digestCommitLine < 0:
		missing = append(missing, indent+fieldCommit+": "+entry.Commit)
	case entry.Commit != "":
		lines[entry.digestCommitLine] = rewriteScalar(lines[entry.digestCommitLine], entry.Commit)
	}

	if entry.digestSourceLine < 0 {
		missing = append(missing, source)
	} else {
		lines[entry.digestSourceLine] = rewriteScalar(lines[entry.digestSourceLine], entry.Source())
	}

	if len(missing) > 0 {
		after := max(entry.digestVersionLine, entry.digestCommitLine) + 1

		return Parse([]byte(strings.Join(slices.Insert(lines, after, missing...), "\n") + "\n"))
	}

	out := Manifest{lines: lines, Entries: slices.Clone(m.Entries)}
	out.Entries[index].DigestVersion = entry.Version
	out.Entries[index].DigestCommit = entry.Commit
	out.Entries[index].DigestSource = entry.Source()
	out.Entries[index].SHA256 = sum

	return out, nil
}

// rewriteScalar replaces the value of a `key: value` line, keeping its
// indentation and any trailing comment.
func rewriteScalar(line, value string) string {
	key, rest, _ := strings.Cut(line, ":")

	comment := ""
	if hash := strings.Index(rest, " #"); hash >= 0 {
		comment = rest[hash:]
	}

	return key + ": " + value + comment
}

// blockIsContiguous rejects a line between the Renovate block's first and
// last lines that is not one of the block's own, blank, or a comment — the
// preset's regex would stop matching there.
func (m Manifest) blockIsContiguous(entry Entry) error {
	own := map[int]bool{
		entry.renovateLine: true, entry.extractVersionLine: true, entry.versioningLine: true, entry.versionLine: true,
	}

	end := max(entry.versionLine, entry.commitLine)

	for line := entry.renovateLine + 1; line < end; line++ {
		trimmed := strings.TrimSpace(m.lines[line])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || own[line] {
			continue
		}

		return fmt.Errorf("%w: %s: %q sits inside the renovate block (renovate to version, or to commit);"+
			" only extract-version and versioning may", ErrEntry, entry.Name, trimmed)
	}

	return nil
}
