package github

import "context"

// Change is one planned remediation: which check it repairs, a human-readable
// summary ("wiki: on → off"), and the API write that applies it. Changes are
// produced by Audit or AuditOrg and applied — after the caller has shown the
// plan and obtained consent — by Apply. The target client (repository or
// organization) is captured when the change is planned, so applying needs no
// re-derivation of what the audit was looking at.
type Change struct {
	apply  func(ctx context.Context, c client) error
	client client
	// settings is this change's contribution to the consolidated settings
	// PATCH (see patchSettings). It rides on the change and is staged into
	// the payload by flag() only when the change is actually planned — an
	// exempted check's fields must never reach a PATCH another check carries.
	settings func(*settingsPatch)
	// Target names what this change applies to; set only by AuditMany, for
	// the same reason as Finding.Target.
	Target  string
	Check   string
	Summary string
}

// Apply performs the change against the audited target and returns the API
// error, if any.
func (ch Change) Apply(ctx context.Context) error {
	if ch.apply == nil {
		return nil
	}

	return ch.client.refusal(ch.apply(ctx, ch.client))
}
