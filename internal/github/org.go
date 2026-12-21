package github

import (
	"context"
	"errors"
	"strconv"
	"strings"

	api "go.farcloser.world/fragglerock/github"
)

// Org-level check identifiers (design/LIMEN-GITHUB.md, O1–O7). Same naming
// doctrine as the repository checks: explicit, org-prefixed, readable without
// a syllabus. They are also override-file keys.
const (
	checkOrgTwoFactor           = "org-two-factor-requirement"
	checkOrgDefaultRepoPerm     = "org-default-repository-permission"
	checkOrgCreatePublicRepos   = "org-members-create-public-repositories"
	checkOrgForkPrivateRepos    = "org-members-fork-private-repositories"
	checkOrgChangeVisibility    = "org-members-change-repository-visibility"
	checkOrgDeleteRepos         = "org-members-delete-repositories"
	checkOrgCreatePublicPages   = "org-members-create-public-pages"
	checkOrgWebCommitSignoff    = "org-web-commit-signoff"
	checkOrgAdmins              = "org-admins"
	checkOrgActionsEnabledRepos = "org-actions-enabled-repositories"
	checkOrgActionsAllowed      = "org-actions-allowed"
	checkOrgActionsShaPinning   = "org-actions-sha-pinning"
	checkOrgActionsWorkflow     = "org-actions-workflow-permissions"
	checkOrgActionsApprovePRs   = "org-actions-approve-pull-requests"
	checkOrgForkPRApproval      = "org-actions-fork-pr-approval"
	checkOrgSelfHostedRunners   = "org-actions-self-hosted-runners"
	checkOrgSecurityConfig      = "org-code-security-configuration"
	checkOrgDependabotFixes     = "org-dependabot-security-updates"
	checkOrgInstalledApps       = "org-installed-apps"
	checkOrgRenovateInstalled   = "org-renovate-installed"
	checkOrgWebhooks            = "org-webhooks"
	checkOrgActionsSecrets      = "org-actions-secrets" // #nosec G101 -- a check identifier, not a credential.
	checkOrgTeams               = "org-teams"
	checkOrgPATGrants           = "org-personal-access-tokens"
	checkOrgProfileDescription  = "org-profile-description"
	checkOrgCommunityHealthRepo = "org-community-health-repo"
	checkOrgCommunityHealthSet  = "org-community-health-content"
	checkOrgAgentsTeam          = "org-agents-team"
)

// securityConfigOrgTarget is the target_type of a configuration this
// organization owns, and so the only one it may PATCH.
const securityConfigOrgTarget = "organization"

// The configuration the fixer creates for an organization that has no
// default: its name, and where new repositories take it from.
const (
	securityConfigName        = "limen"
	securityConfigDescription = "limen floor; Renovate is the one dependency bot"
	securityConfigDefaultFor  = "all"
	securityConfigNotSet      = "not_set"
	securityConfigEnforced    = "enforced"
)

// knownOrgChecks is every org-level identifier, merged into knownChecks for
// override-file validation.
func knownOrgChecks() map[string]bool {
	return map[string]bool{
		checkOrgTwoFactor:           true,
		checkOrgDefaultRepoPerm:     true,
		checkOrgCreatePublicRepos:   true,
		checkOrgForkPrivateRepos:    true,
		checkOrgChangeVisibility:    true,
		checkOrgDeleteRepos:         true,
		checkOrgCreatePublicPages:   true,
		checkOrgWebCommitSignoff:    true,
		checkOrgAdmins:              true,
		checkOrgActionsEnabledRepos: true,
		checkOrgActionsAllowed:      true,
		checkOrgActionsShaPinning:   true,
		checkOrgActionsWorkflow:     true,
		checkOrgActionsApprovePRs:   true,
		checkOrgForkPRApproval:      true,
		checkOrgSelfHostedRunners:   true,
		checkOrgSecurityConfig:      true,
		checkOrgDependabotFixes:     true,
		checkOrgInstalledApps:       true,
		checkOrgRenovateInstalled:   true,
		checkOrgWebhooks:            true,
		checkOrgActionsSecrets:      true,
		checkOrgTeams:               true,
		checkOrgPATGrants:           true,
		checkOrgProfileDescription:  true,
		checkOrgCommunityHealthRepo: true,
		checkOrgCommunityHealthSet:  true,
		checkOrgAgentsTeam:          true,
	}
}

// Endpoint-specific unverifiable hints (static errors per err113).
var (
	errOrgHookScope = errors.New(
		"the org webhooks API needs the admin:org_hook scope (gh auth refresh -h github.com -s admin:org_hook)",
	)
	// Renders after a "cannot verify: " prefix. It sends nobody to a setting:
	// an earlier wording blamed the 404 on a token policy the organization had
	// "not chosen", and an owner who went and chose one got the same 404. No
	// setting of the organization changes who the endpoint answers.
	errPATInventoryAppsOnly = errors.New(
		"GitHub serves an organization's fine-grained token grants to GitHub App tokens only, and" +
			" answers a personal token 404, whatever the organization's token policy. Audit with an" +
			" App's token, or declare the check in " + OverridePath + " with that reason",
	)
)

// The org-level baselines (floors).
const (
	orgPermissionRead = "read"
	orgPermissionNone = "none"
	enabledReposNone  = "none"
	enabledReposAll   = "all"
)

// AuditOrg checks the organization's settings against the baseline (O1–O7 of
// design/LIMEN-GITHUB.md). overrides maps exempted check identifiers to reasons,
// exactly as for Audit — org runs read the same override file, from wherever
// the command runs (canonically the org's .github repository). It returns
// the findings and the changes a fix run would apply.
//
// Deliberate v1 scopes, named: the community-health repository reports
// advisories rather than auto-fixes (creating a repository is a human act),
// and org rulesets are absent entirely — their migration from the per-repo
// rulesets is phase 4 of the design.
func (c *Connection) AuditOrg(ctx context.Context, org string, overrides map[string]string) ([]Finding, []Change) {
	aud := &auditor{
		ctx:       ctx,
		client:    c.organization(org),
		owner:     org,
		overrides: overrides,
	}

	aud.auditOrgObject()
	aud.auditOrgAdmins()
	aud.auditOrgActions()
	aud.auditOrgSecurityConfiguration()
	aud.auditOrgDependabotSecurityUpdates()
	aud.auditOrgSurface()
	aud.auditOrgAgentsTeam(org)
	aud.auditOrgCommunityHealth(org)
	aud.flushSettingsPatch()

	return aud.findings, aud.changes
}

// auditOrgObject covers every check answered by GET /orgs/{org}: the O1
// membership floor, the O6 profile, and the org-wide DCO switch. Fixable
// fields stage into the consolidated PATCH /orgs/{org}.
//
// The endpoint answers even anonymously, with the admin-only fields simply
// absent: a governed field GitHub did not give is one the token cannot see,
// which is unverifiable, never a pass.
func (a *auditor) auditOrgObject() {
	settings, err := a.client.read.Organization(a.ctx, a.owner)
	if err != nil {
		a.unverifiable(err,
			checkOrgTwoFactor, checkOrgDefaultRepoPerm, checkOrgCreatePublicRepos,
			checkOrgForkPrivateRepos, checkOrgChangeVisibility, checkOrgDeleteRepos,
			checkOrgCreatePublicPages, checkOrgWebCommitSignoff, checkOrgProfileDescription)

		return
	}

	a.auditOrgMembershipFloor(settings)
	a.auditOrgProfile(settings)
}

// auditOrgMembershipFloor is O1: authentication and what members can do
// unilaterally. Repos are bootstrapped, not clicked — creation of anything
// public, visibility changes, and deletions are owner acts.
func (a *auditor) auditOrgMembershipFloor(settings *api.Organization) {
	switch {
	case settings.TwoFactorRequirementEnabled == nil:
		a.unverifiable(errFieldNotVisible, checkOrgTwoFactor)
	case *settings.TwoFactorRequirementEnabled:
		a.flag(checkOrgTwoFactor, StatusOK, "", "", "two-factor authentication is required", nil)
	default:
		// Advisory, never a fix: enabling it evicts non-compliant members —
		// a human decision (and the field is not writable via the API).
		a.flag(checkOrgTwoFactor, StatusAdvisory, boolFalse, boolTrue,
			"two-factor authentication is not required — enable it by hand (members without 2FA are removed)", nil)
	}

	switch settings.DefaultRepositoryPermission {
	case "":
		a.unverifiable(errFieldNotVisible, checkOrgDefaultRepoPerm)
	case orgPermissionRead, orgPermissionNone:
		a.flag(checkOrgDefaultRepoPerm, StatusOK, "", "",
			"members' default repository permission is "+settings.DefaultRepositoryPermission, nil)
	default:
		a.flag(checkOrgDefaultRepoPerm, StatusFail,
			settings.DefaultRepositoryPermission, orgPermissionRead,
			"members' default repository permission must be read (or none — stricter passes)",
			a.patchSettings(checkOrgDefaultRepoPerm,
				"default repository permission: "+settings.DefaultRepositoryPermission+" → read",
				func(patch *settingsPatch) { patch.organization.DefaultRepositoryPermission = new(orgPermissionRead) }))
	}

	// The CHECK fails only on public creation (a paid-plan org allowing
	// private-only creation passes — stricter than the floor). The FIX turns
	// member repo creation off entirely: "public off, private on" is a
	// paid-plan-only state GitHub rejects on free orgs ("Private-only
	// repository creation policy is not allowed"), and the doctrine is that
	// repos are bootstrapped, not clicked — owners create regardless.
	switch {
	case settings.MembersCanCreatePublicRepositories == nil:
		a.unverifiable(errFieldNotVisible, checkOrgCreatePublicRepos)
	case !*settings.MembersCanCreatePublicRepositories:
		a.flag(checkOrgCreatePublicRepos, StatusOK, "", "", "members cannot create public repositories", nil)
	default:
		a.flag(checkOrgCreatePublicRepos, StatusFail, boolTrue, boolFalse,
			"members must not be able to create public repositories",
			a.patchSettings(
				checkOrgCreatePublicRepos,
				"members_can_create_repositories: → false (creation off entirely — the plan-portable floor; owners still create)",
				func(patch *settingsPatch) { patch.organization.MembersCanCreateRepositories = new(false) },
			))
	}

	a.orgBoolFloor(boolFloor{
		check:       checkOrgForkPrivateRepos,
		value:       settings.MembersCanForkPrivateRepositories,
		compliantIs: false,
		field:       "members_can_fork_private_repositories",
		stage: func(patch *settingsPatch) {
			patch.organization.MembersCanForkPrivateRepositories = new(false)
		},
		okMessage:   "members cannot fork private repositories",
		failMessage: "members must not be able to fork private repositories",
	})
	a.orgBoolFloor(boolFloor{
		check:       checkOrgCreatePublicPages,
		value:       settings.MembersCanCreatePublicPages,
		compliantIs: false,
		field:       "members_can_create_public_pages",
		stage:       func(patch *settingsPatch) { patch.organization.MembersCanCreatePublicPages = new(false) },
		okMessage:   "members cannot create public GitHub Pages sites",
		failMessage: "members must not be able to publish public GitHub Pages sites",
	})
	a.orgBoolFloor(boolFloor{
		check:       checkOrgWebCommitSignoff,
		value:       settings.WebCommitSignoffRequired,
		compliantIs: true,
		field:       "web_commit_signoff_required",
		stage:       func(patch *settingsPatch) { patch.organization.WebCommitSignoffRequired = new(true) },
		okMessage:   "web commits require sign-off org-wide",
		failMessage: "web commits must require sign-off org-wide (DCO — the repo-level twin inherits this)",
	})

	// Read-only via the REST API (present on GET, absent from PATCH) — the
	// design marked these fixable; reality says advisory. Named deviation.
	a.orgReadOnlyFloor(checkOrgChangeVisibility, settings.MembersCanChangeRepoVisibility,
		"members cannot change repository visibility",
		"members can change repository visibility — restrict to admins by hand (not writable via the API)")
	a.orgReadOnlyFloor(checkOrgDeleteRepos, settings.MembersCanDeleteRepositories,
		"members cannot delete or transfer repositories",
		"members can delete or transfer repositories — restrict to admins by hand (not writable via the API)")
}

// boolFloor is one PATCH-able boolean org setting checked against its
// compliant value (a struct, not positional bools — the toggle doctrine).
type boolFloor struct {
	value       *bool
	stage       func(*settingsPatch)
	check       string
	field       string
	okMessage   string
	failMessage string
	compliantIs bool
}

// orgBoolFloor flags one PATCH-able boolean floor and stages its fix.
func (a *auditor) orgBoolFloor(floor boolFloor) {
	switch {
	case floor.value == nil:
		a.unverifiable(errFieldNotVisible, floor.check)
	case *floor.value == floor.compliantIs:
		a.flag(floor.check, StatusOK, "", "", floor.okMessage, nil)
	default:
		current := strconv.FormatBool(!floor.compliantIs)
		desired := strconv.FormatBool(floor.compliantIs)
		a.flag(floor.check, StatusFail, current, desired, floor.failMessage,
			a.patchSettings(floor.check,
				floor.field+": "+current+" → "+desired,
				floor.stage))
	}
}

// orgReadOnlyFloor flags one boolean floor the API can read but not write:
// compliant passes, non-compliant is an advisory with by-hand guidance.
func (a *auditor) orgReadOnlyFloor(check string, value *bool, okMessage, adviceMessage string) {
	switch {
	case value == nil:
		a.unverifiable(errFieldNotVisible, check)
	case !*value:
		a.flag(check, StatusOK, "", "", okMessage, nil)
	default:
		a.flag(check, StatusAdvisory, boolTrue, boolFalse, adviceMessage, nil)
	}
}

// auditOrgProfile is O6 — low stakes, advisory prose only.
func (a *auditor) auditOrgProfile(settings *api.Organization) {
	if strings.TrimSpace(settings.Description) != "" {
		a.flag(checkOrgProfileDescription, StatusOK, "", "", "the organization has a description", nil)

		return
	}

	a.flag(checkOrgProfileDescription, StatusAdvisory, "(empty)", "a one-line description",
		"the organization has no description — one line of what it is, for people who land on the profile", nil)
}

// auditOrgAdmins inventories the owner roster (O1) — advisory by design:
// membership is people, never auto-fixed. The roster is declared in the
// override file (peribolos-lite), and the declaration is LOAD-BEARING, not a
// blanket exemption: every actual owner login must appear in the declared
// reason, so an owner nobody declared turns the audit red again. Handled
// here rather than through flag()'s generic exemption, which cannot compare
// the declaration against reality.
func (a *auditor) auditOrgAdmins() {
	admins, err := a.client.read.OrganizationOwners(a.ctx, a.owner)
	if err != nil {
		a.unverifiable(err, checkOrgAdmins)

		return
	}

	logins := make([]string, 0, len(admins))
	for _, admin := range admins {
		logins = append(logins, admin.Login)
	}

	roster := strings.Join(logins, listSeparator)

	declaration, declared := a.overrides[checkOrgAdmins]
	if !declared {
		a.findings = append(a.findings, Finding{
			Check:   checkOrgAdmins,
			Status:  StatusAdvisory,
			Current: roster,
			Desired: "a declared roster in " + OverridePath,
			// Deliberately spells out the file, the shape, and the fact that
			// the reason is READ. Calling this "exempting a check" (as it once
			// did) describes the opposite of what happens: the declaration is
			// re-verified on every run, and it is the only entry in the
			// override file that keeps enforcing after it is written.
			Message: "organization owners: " + roster +
				" — declare them in " + OverridePath + " as `" + checkOrgAdmins +
				": <reason naming every owner login>`. The reason is parsed, not just recorded:" +
				" an owner it does not name raises this again",
		})

		return
	}

	var undeclared []string

	for _, login := range logins {
		if !declarationNamesLogin(declaration, login) {
			undeclared = append(undeclared, login)
		}
	}

	if len(undeclared) > 0 {
		a.findings = append(a.findings, Finding{
			Check:   checkOrgAdmins,
			Status:  StatusAdvisory,
			Current: roster,
			Desired: "declared: " + declaration,
			Message: "owner(s) not in the declared roster: " + strings.Join(undeclared, listSeparator) +
				" — an owner was added since the declaration; update it or investigate",
		})

		return
	}

	a.findings = append(a.findings, Finding{
		Check:   checkOrgAdmins,
		Status:  StatusOK,
		Current: roster,
		Message: "owners match the declared roster: " + declaration,
	})
}

// auditOrgActions is O2: the org-wide Actions policy — the org twin of the
// repository R2 checks, so new repositories are born hardened.
func (a *auditor) auditOrgActions() {
	a.auditOrgActionsPermissions()
	a.auditOrgActionsWorkflowDefaults()
	a.auditOrgForkPRApproval()
	a.auditOrgSelfHostedRunners()
}

// auditOrgActionsPermissions covers the enabled-repositories policy, the
// allowed-actions policy, and org-wide SHA pinning. The PUT replaces the
// whole object, so a fix must send every field — but the target is built from
// the CURRENT state with only the FAILING fields moved to the baseline: a
// compliant policy (a "selected" allowlist someone curated, or "local_only")
// must survive a fix that only tightens another field. Sending the canonical
// target for passing fields once wiped an org's pattern allowlist when only
// SHA pinning was being fixed.
// orgActionsFix is the PUT that moves the org's Actions permissions to the
// computed targets, then defines the selected-actions allowlist only when
// this fix is the one restricting the policy to "selected": an
// already-restricted policy keeps whatever allowlist (or local_only
// semantics) it has.
func orgActionsFix(
	permissions *api.OrganizationActionsPermissions,
	targetScope, targetAllowed string,
	shaFixes, allowedFixes bool,
) func(context.Context, client) error {
	return func(ctx context.Context, target client) error {
		payload := api.OrganizationActionsPermissions{
			EnabledRepositories: targetScope,
			AllowedActions:      targetAllowed,
		}
		// Written back only when the token could read it (nil means the field
		// was invisible and its check went unverifiable — never guess a value
		// into a whole-object PUT).
		if permissions.SHAPinningRequired != nil {
			payload.SHAPinningRequired = new(shaFixes || *permissions.SHAPinningRequired)
		}

		if err := target.write.SetOrganizationActionsPermissions(ctx, target.owner, payload); err != nil {
			return err //nolint:wrapcheck // the client's error names the call.
		}

		if !allowedFixes {
			return nil
		}

		return target.setSelectedActions(ctx, allowlist(api.SelectedActions{}))
	}
}

func (a *auditor) auditOrgActionsPermissions() {
	permissions, err := a.client.read.OrganizationActionsPermissions(a.ctx, a.owner)
	if err != nil {
		a.unverifiable(err,
			checkOrgActionsEnabledRepos, checkOrgActionsAllowed, checkOrgActionsShaPinning)

		return
	}

	// A field moves to the baseline only when its own check both fails AND is
	// not exempted — flag() below suppresses an exempted check's plan, so its
	// field keeping the current value here is what keeps plan and PUT equal.
	enabledFixes := permissions.EnabledRepositories == enabledReposNone &&
		!a.exempted(checkOrgActionsEnabledRepos)
	allowedFixes := (permissions.AllowedActions == allowedActionsAll ||
		(permissions.AllowedActions == allowedActionsLocal && a.needsLimenPattern())) &&
		!a.exempted(checkOrgActionsAllowed)
	shaFixes := permissions.SHAPinningRequired != nil && !*permissions.SHAPinningRequired &&
		!a.exempted(checkOrgActionsShaPinning)

	targetScope := permissions.EnabledRepositories
	if enabledFixes {
		// "none" would keep CI dead org-wide; the floor is "all".
		targetScope = enabledReposAll
	}

	targetAllowed := permissions.AllowedActions
	if allowedFixes {
		targetAllowed = allowedActionsSelected
	}

	fixPermissions := orgActionsFix(permissions, targetScope, targetAllowed, shaFixes, allowedFixes)

	if permissions.EnabledRepositories == enabledReposNone {
		a.flag(checkOrgActionsEnabledRepos, StatusFail, enabledReposNone, enabledReposAll,
			"Actions are disabled org-wide — every repository's CI is dead; enable all (or a selected list)",
			&Change{
				Check:   checkOrgActionsEnabledRepos,
				Summary: "Actions enabled repositories: none → all",
				apply:   fixPermissions,
			})
	} else {
		a.flag(checkOrgActionsEnabledRepos, StatusOK, "", "",
			"Actions are enabled ("+permissions.EnabledRepositories+" repositories)", nil)
	}

	a.auditOrgAllowedActions(permissions.AllowedActions, fixPermissions)

	switch {
	case permissions.SHAPinningRequired == nil:
		a.unverifiable(errFieldNotVisible, checkOrgActionsShaPinning)
	case *permissions.SHAPinningRequired:
		a.flag(checkOrgActionsShaPinning, StatusOK, "", "",
			"actions must be pinned to a full commit SHA org-wide", nil)
	default:
		a.flag(
			checkOrgActionsShaPinning,
			StatusFail,
			boolFalse,
			boolTrue,
			"org-wide SHA pinning for actions must be required — tags are movable, SHAs are not (the canonical workflows already comply)",
			&Change{
				Check:   checkOrgActionsShaPinning,
				Summary: "require SHA-pinned actions org-wide: false → true",
				apply:   fixPermissions,
			},
		)
	}
}

// auditOrgAllowedActions judges the org-wide allowed-actions policy: never
// "all"; outside farcloser `local_only` cannot admit limen's reusable
// workflows and a `selected` policy must name them.
func (a *auditor) auditOrgAllowedActions(allowed string, fixPermissions func(context.Context, client) error) {
	switch allowed {
	case allowedActionsAll:
		a.flag(
			checkOrgActionsAllowed,
			StatusFail,
			allowedActionsAll,
			"selected",
			"the org-wide allowed-actions policy must not be \"all\" — restrict to GitHub-owned plus limen's reusable workflows",
			&Change{
				Check:   checkOrgActionsAllowed,
				Summary: "org allowed actions: all → selected (GitHub-owned and limen's reusable workflows)",
				apply:   fixPermissions,
			},
		)
	case allowedActionsLocal:
		if !a.needsLimenPattern() {
			a.flag(checkOrgActionsAllowed, StatusOK, "", "", "the org-wide allowed-actions policy is restricted", nil)

			break
		}

		a.flag(
			checkOrgActionsAllowed,
			StatusFail,
			allowedActionsLocal,
			"selected",
			"the org-wide allowed-actions policy admits the organization's actions alone: the shared lanes are reusable "+
				"workflows in "+limenRepository+", another organisation's, which it must name",
			&Change{
				Check:   checkOrgActionsAllowed,
				Summary: "org allowed actions: local_only → selected (GitHub-owned and limen's reusable workflows)",
				apply:   fixPermissions,
			},
		)
	default:
		if !a.needsLimenPattern() {
			a.flag(checkOrgActionsAllowed, StatusOK, "", "", "the org-wide allowed-actions policy is restricted", nil)

			break
		}

		a.auditAllowlist(checkOrgActionsAllowed, "the org-wide")
	}
}

// auditOrgActionsWorkflowDefaults is the org twin of the repository workflow
// token checks: read-only GITHUB_TOKEN, no PR approvals from workflows.
func (a *auditor) auditOrgActionsWorkflowDefaults() {
	workflow, err := a.client.read.OrganizationWorkflowPermissions(a.ctx, a.owner)
	if err != nil {
		a.unverifiable(err, checkOrgActionsWorkflow, checkOrgActionsApprovePRs)

		return
	}

	// The PUT replaces both fields, so the target starts from the current
	// state and moves only the fields whose checks fail unexempted — same
	// doctrine as auditOrgActionsPermissions.
	targetPerms := workflow.DefaultWorkflowPermissions
	if targetPerms != baselineWorkflowPerms && !a.exempted(checkOrgActionsWorkflow) {
		targetPerms = baselineWorkflowPerms
	}

	targetApprove := workflow.CanApprovePullRequestReviews && a.exempted(checkOrgActionsApprovePRs)

	fixWorkflow := func(ctx context.Context, target client) error {
		return target.write.SetOrganizationWorkflowPermissions(ctx, target.owner, api.WorkflowPermissions{
			DefaultWorkflowPermissions:   targetPerms,
			CanApprovePullRequestReviews: targetApprove,
		})
	}

	if workflow.DefaultWorkflowPermissions == baselineWorkflowPerms {
		a.flag(checkOrgActionsWorkflow, StatusOK, "", "",
			"the org default workflow token is read-only", nil)
	} else {
		a.flag(checkOrgActionsWorkflow, StatusFail,
			workflow.DefaultWorkflowPermissions, baselineWorkflowPerms,
			"the org default workflow token must be read-only",
			&Change{
				Check:   checkOrgActionsWorkflow,
				Summary: "org workflow token permissions: " + workflow.DefaultWorkflowPermissions + " → read",
				apply:   fixWorkflow,
			})
	}

	if !workflow.CanApprovePullRequestReviews {
		a.flag(checkOrgActionsApprovePRs, StatusOK, "", "",
			"workflows cannot approve pull requests org-wide", nil)
	} else {
		a.flag(checkOrgActionsApprovePRs, StatusFail, boolTrue, boolFalse,
			"workflows must not be able to approve pull requests org-wide",
			&Change{
				Check:   checkOrgActionsApprovePRs,
				Summary: "org workflows can approve pull requests: true → false",
				apply:   fixWorkflow,
			})
	}
}

// auditOrgForkPRApproval is the org twin of the repository fork-PR approval
// floor: approval only for accounts new to GitHub is below the floor.
func (a *auditor) auditOrgForkPRApproval() {
	approval, err := a.client.read.OrganizationForkApproval(a.ctx, a.owner)

	switch {
	case err != nil:
		a.unverifiable(err, checkOrgForkPRApproval)
	case approval == approvalWeakest:
		a.flag(checkOrgForkPRApproval, StatusFail, approvalWeakest, approvalBaseline+" (or stricter)",
			"fork pull requests must require approval for all first-time contributors org-wide",
			&Change{
				Check:   checkOrgForkPRApproval,
				Summary: "org fork PR approval: " + approvalWeakest + " → " + approvalBaseline,
				apply: func(ctx context.Context, target client) error {
					return target.write.SetOrganizationForkApproval(ctx, target.owner, approvalBaseline)
				},
			})
	default:
		a.flag(checkOrgForkPRApproval, StatusOK, "", "",
			"fork pull requests require contributor approval org-wide ("+approval+")", nil)
	}
}

// auditOrgSelfHostedRunners: the baseline has no self-hosted runners — an
// advisory inventory when any exist. Deliberately runners, not runner
// GROUPS: GitHub's built-in "Default" group always exists, so counting
// groups flags every org forever. Plan-gated (404) counts as none.
func (a *auditor) auditOrgSelfHostedRunners() {
	runners, err := a.client.read.OrganizationRunners(a.ctx, a.owner)

	switch {
	case absent(err):
		a.flag(checkOrgSelfHostedRunners, StatusOK, "", "",
			"no self-hosted runners (unavailable on this plan)", nil)
	case err != nil:
		a.unverifiable(err, checkOrgSelfHostedRunners)
	case len(runners) == 0:
		a.flag(checkOrgSelfHostedRunners, StatusOK, "", "", "no self-hosted runners", nil)
	default:
		names := make([]string, 0, len(runners))
		for _, runner := range runners {
			names = append(names, runner.Name)
		}

		a.flag(checkOrgSelfHostedRunners, StatusAdvisory, strings.Join(names, listSeparator), noValue,
			"self-hosted runner(s) exist — a standing execution surface; review by hand", nil)
	}
}

// auditOrgSecurityConfiguration is O3: a code security configuration is the
// default for new repositories. GitHub is closing the legacy per-org security
// fields down in favor of configurations, so this is where a repository
// created tomorrow gets its settings from. An organization with no default
// fails, and the fix creates the canonical configuration and sets it: its
// fields were a human's to decide once, and are canonicalSecurityConfiguration's.
// An organization that has a default of its own, whatever its name, passes.
func (a *auditor) auditOrgSecurityConfiguration() {
	defaults, err := a.client.read.SecurityConfigurationDefaults(a.ctx, a.owner)

	switch {
	case err != nil:
		a.unverifiable(err, checkOrgSecurityConfig)
	case len(defaults) == 0:
		a.flag(
			checkOrgSecurityConfig,
			StatusFail,
			noValue,
			"one canonical configuration, default for new repositories",
			"no default code security configuration — new repositories are born unconfigured",
			&Change{
				Check: checkOrgSecurityConfig,
				Summary: "code security configuration " + securityConfigName +
					": set as the default for new repositories, created first unless the organization owns one",
				apply: setDefaultSecurityConfiguration,
			},
		)
	default:
		var described []string
		for _, entry := range defaults {
			described = append(described, entry.Configuration.Name+" ("+entry.DefaultForNewRepos+")")
		}

		a.flag(checkOrgSecurityConfig, StatusOK, "", "",
			"default code security configuration: "+strings.Join(described, listSeparator), nil)
	}
}

// setDefaultSecurityConfiguration makes the canonical configuration the
// default for new repositories, creating it first when the organization does
// not own one of that name: a run that created it and failed on the second
// request leaves one behind, which the next run sets and does not duplicate.
func setDefaultSecurityConfiguration(ctx context.Context, target client) error {
	configurations, err := target.read.SecurityConfigurations(ctx, target.owner)
	if err != nil {
		return err //nolint:wrapcheck // the client's error names the call.
	}

	var canonical int64

	for _, configuration := range configurations {
		if configuration.Name == securityConfigName && configuration.TargetType == securityConfigOrgTarget {
			canonical = configuration.ID
		}
	}

	if canonical == 0 {
		made, err := target.write.CreateSecurityConfiguration(ctx, target.owner, canonicalSecurityConfiguration())
		if err != nil {
			return err //nolint:wrapcheck // the client's error names the call.
		}

		canonical = made.ID
	}

	//nolint:wrapcheck // the client's error names the call.
	return target.write.SetSecurityConfigurationDefault(ctx, target.owner, canonical, securityConfigDefaultFor)
}

// canonicalSecurityConfiguration is the configuration the fixer creates, as
// GitHub takes it. AdvancedSecurity is not ours to leave out: with secret
// scanning enabled and that field absent, or carried by the newer
// secret_protection field in its place, GitHub refuses the request ("GitHub
// advanced security must be enabled when any GHAS feature is set to
// enabled", 400; a free-plan organization). Dependabot security updates are
// disabled, the floor auditOrgDependabotSecurityUpdates asserts. Code
// scanning is left unset: it is a repository's opt-in.
func canonicalSecurityConfiguration() api.SecurityConfigurationSettings {
	return api.SecurityConfigurationSettings{
		Name:                          securityConfigName,
		Description:                   securityConfigDescription,
		AdvancedSecurity:              enabledValue,
		DependencyGraph:               enabledValue,
		DependabotAlerts:              enabledValue,
		DependabotSecurityUpdates:     disabledValue,
		SecretScanning:                enabledValue,
		SecretScanningPushProtection:  enabledValue,
		PrivateVulnerabilityReporting: enabledValue,
		CodeScanningDefaultSetup:      securityConfigNotSet,
		Enforcement:                   securityConfigEnforced,
	}
}

// auditOrgDependabotSecurityUpdates is the organization half of R1's "one
// dependency bot". A code security configuration that turns Dependabot
// security updates on overrides the repository toggle outright: while such a
// configuration is enforced, GitHub answers the repository-level DELETE with
// 422, so the repository check can never reach the baseline on its own and
// the org object is the only place the setting can be moved.
//
// The target is "disabled", not "not_set": leaving it unset merely unlocks
// the repository toggle, handing the setting back to per-repository
// reconciliation and to every repository created after this run. Disabled at
// the org is the floor asserted once, where new repositories inherit it.
func (a *auditor) auditOrgDependabotSecurityUpdates() {
	configurations, err := a.client.read.SecurityConfigurations(a.ctx, a.owner)
	if err != nil {
		a.unverifiable(err, checkOrgDependabotFixes)

		return
	}

	var writable, frozen []api.SecurityConfiguration

	for _, configuration := range configurations {
		if configuration.DependabotSecurityUpdates != enabledValue {
			continue
		}

		// "organization" is a configuration this organization owns, "global"
		// the GitHub-provided ones, "enterprise" inherited: only the first is
		// writable, the others answer PATCH with 403.

		if configuration.TargetType == securityConfigOrgTarget {
			writable = append(writable, configuration)
		} else {
			frozen = append(frozen, configuration)
		}
	}

	switch {
	case len(writable) > 0:
		a.flag(checkOrgDependabotFixes, StatusFail,
			describeConfigurations(append(writable, frozen...)), disabledValue,
			"code security configuration(s) enable Dependabot security updates, which overrides the "+
				"repository setting — Renovate is the one dependency bot"+describeFrozen(frozen),
			&Change{
				Check: checkOrgDependabotFixes,
				Summary: "dependabot security updates in " + describeConfigurations(writable) +
					": enabled → disabled",
				apply: func(ctx context.Context, c client) error { return disableDependabotFixes(ctx, c, writable) },
			})
	case len(frozen) > 0:
		// Advisory, never a fix: a global or enterprise configuration is not
		// this organization's to edit. Detaching the repositories from it is
		// the human's call.
		a.flag(checkOrgDependabotFixes, StatusAdvisory,
			describeConfigurations(frozen), disabledValue,
			"configuration(s) not owned by this organization enable Dependabot security updates"+
				describeFrozen(frozen), nil)
	default:
		a.flag(checkOrgDependabotFixes, StatusOK, "", "",
			"no code security configuration enables Dependabot security updates", nil)
	}
}

// disableDependabotFixes patches every offending configuration; the first
// failure stops the run, so a partial apply is reported rather than hidden.
func disableDependabotFixes(ctx context.Context, target client, configurations []api.SecurityConfiguration) error {
	for _, configuration := range configurations {
		err := target.write.UpdateSecurityConfiguration(ctx, target.owner, configuration.ID,
			api.SecurityConfigurationSettings{DependabotSecurityUpdates: disabledValue})
		if err != nil {
			return err //nolint:wrapcheck // the client's error names the call.
		}
	}

	return nil
}

// describeConfigurations names configurations the way a finding reads them:
// the name a human sees in the settings UI, not the numeric id.
func describeConfigurations(configurations []api.SecurityConfiguration) string {
	names := make([]string, 0, len(configurations))
	for _, configuration := range configurations {
		names = append(names, configuration.Name)
	}

	return strings.Join(names, listSeparator)
}

// describeFrozen appends the unfixable tail to a message, when there is one.
func describeFrozen(frozen []api.SecurityConfiguration) string {
	if len(frozen) == 0 {
		return ""
	}

	return " (" + describeConfigurations(frozen) + " is not owned by this organization: detach by hand)"
}

// auditOrgSurface is O4: standing inventories, reviewable rather than
// enforceable — apps, webhooks, secrets, teams, and fine-grained PAT grants.
func (a *auditor) auditOrgSurface() {
	a.auditOrgInstalledApps()
	a.auditOrgWebhooks()
	a.auditOrgActionsSecrets()
	a.auditOrgTeams()
	a.auditOrgPATGrants()
}

// renovateAppSlug is the app_slug of the hosted Renovate GitHub App
// (github.com/apps/renovate).
const renovateAppSlug = "renovate"

// auditOrgInstalledApps inventories GitHub App installations, and asserts the
// one installation the baseline depends on.
//
// The inventory is informational (ok with the list): the grant already
// happened through a human; the value is that the roster is visible on every
// audit.
//
// The Renovate assertion is a floor. Every repository limen governs carries a
// seeded renovate.json and a content-pinned checksum-refresh workflow that
// exists only to serve Renovate's branches; without the app installed on the
// organization none of it runs, and every pin — tool versions in aqua.yaml,
// action SHAs in the workflows — silently stops moving. Installing a GitHub
// App is a browser-only consent flow (there is no API for it), so the finding
// carries no fix. A self-hosted Renovate is a legitimate exemption: declare it
// in .lint-github.yaml.
func (a *auditor) auditOrgInstalledApps() {
	installations, err := a.client.read.Installations(a.ctx, a.owner)
	if err != nil {
		a.unverifiable(err, checkOrgInstalledApps, checkOrgRenovateInstalled)

		return
	}

	slugs := make([]string, 0, len(installations))
	renovateInstalled := false

	for _, installation := range installations {
		slugs = append(slugs, installation.AppSlug)

		if installation.AppSlug == renovateAppSlug {
			renovateInstalled = true
		}
	}

	if len(slugs) == 0 {
		a.flag(checkOrgInstalledApps, StatusOK, "", "", "no GitHub Apps installed", nil)
	} else {
		a.flag(checkOrgInstalledApps, StatusOK, "", "",
			"installed GitHub Apps: "+strings.Join(slugs, listSeparator), nil)
	}

	if renovateInstalled {
		a.flag(checkOrgRenovateInstalled, StatusOK, renovateAppSlug, renovateAppSlug,
			"the Renovate GitHub App is installed", nil)

		return
	}

	a.flag(checkOrgRenovateInstalled, StatusFail, "(not installed)", renovateAppSlug,
		"the Renovate GitHub App is not installed on this organization: the seeded renovate.json"+
			" and the checksum-refresh workflow in every repository do nothing without it, and no pin"+
			" ever moves. Install it at https://github.com/apps/renovate/installations/new (choose"+
			" this organization, all repositories) — GitHub offers no API for app installation, so"+
			" limen cannot fix this. A self-hosted Renovate is an exemption to declare in "+OverridePath,
		nil)
}

// auditOrgWebhooks is the org twin of the repository webhook hygiene check.
func (a *auditor) auditOrgWebhooks() {
	hooks, err := a.client.read.OrganizationHooks(a.ctx, a.owner)
	if err != nil {
		// Org webhooks live behind their own classic scope, which admin:org
		// does not cover — and GitHub answers 404, not 403, without it.
		if absent(err) {
			err = errOrgHookScope
		}

		a.unverifiable(err, checkOrgWebhooks)

		return
	}

	offenders := insecureHooks(hooks)
	if len(offenders) > 0 {
		a.flag(checkOrgWebhooks, StatusAdvisory,
			strings.Join(offenders, listSeparator), "https + secret + TLS verification",
			"org webhook(s) without HTTPS, a secret, or TLS verification — review and fix by hand", nil)

		return
	}

	a.flag(checkOrgWebhooks, StatusOK, "", "", "org webhooks are compliant (or none exist)", nil)
}

// auditOrgActionsSecrets: an organization secret is one every write account
// in a covered repository reads from a branch of its own, so any present is
// an advisory naming the move (names only — the API never exposes values).
func (a *auditor) auditOrgActionsSecrets() {
	secrets, err := a.client.read.OrganizationSecrets(a.ctx, a.owner)
	if err != nil {
		a.unverifiable(err, checkOrgActionsSecrets)

		return
	}

	if len(secrets) == 0 {
		a.flag(checkOrgActionsSecrets, StatusOK, "", "", "no org-level Actions secrets", nil)

		return
	}

	names := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		names = append(names, secret.Name)
	}

	a.flag(checkOrgActionsSecrets, StatusAdvisory, strings.Join(names, listSeparator), "(none: an environment's)",
		"an organization secret is read by any workflow run in a repository it covers, so every account with "+
			"write access there prints it from a branch of its own: each belongs to an environment of the repository "+
			"that uses it, gated to the refs that may (`gh secret set "+names[0]+" --env <environment> --repo "+
			a.owner+"/<repository>`, then `gh secret delete "+names[0]+" --org "+a.owner+"`)", nil)
}

// auditOrgTeams inventories teams — management is deliberately out of scope
// while the org is one person (peribolos territory, per the design).
func (a *auditor) auditOrgTeams() {
	teams, err := a.client.read.OrganizationTeams(a.ctx, a.owner)
	if err != nil {
		a.unverifiable(err, checkOrgTeams)

		return
	}

	if len(teams) == 0 {
		a.flag(checkOrgTeams, StatusOK, "", "", "no teams", nil)

		return
	}

	slugs := make([]string, 0, len(teams))
	for _, team := range teams {
		slugs = append(slugs, team.Slug)
	}

	a.flag(checkOrgTeams, StatusOK, "", "",
		"teams: "+strings.Join(slugs, listSeparator), nil)
}

// auditOrgPATGrants inventories fine-grained personal-access-token grants
// into the org. An inventory, never a requirement: no grants at all is the
// passing state, and the desirable one — the check exists so a grant nobody
// remembers making has nowhere to hide. The API is availability-gated; gated
// reads report unverifiable, per the design.
func (a *auditor) auditOrgPATGrants() {
	grants, err := a.client.read.PersonalAccessTokens(a.ctx, a.owner)
	if err != nil {
		if absent(err) {
			a.unreadableByThisToken(errPATInventoryAppsOnly, checkOrgPATGrants)

			return
		}

		a.unverifiable(err, checkOrgPATGrants)

		return
	}

	if len(grants) == 0 {
		a.flag(checkOrgPATGrants, StatusOK, "", "", "no fine-grained personal-access-token grants", nil)

		return
	}

	owners := make([]string, 0, len(grants))
	for _, grant := range grants {
		owners = append(owners, grant.Owner.Login)
	}

	a.flag(checkOrgPATGrants, StatusOK, "", "",
		"fine-grained personal-access-token grants by: "+strings.Join(owners, listSeparator), nil)
}

// declarationNamesLogin reports whether the roster declaration names the
// login as a whole token. Token-wise, never substring containment: a login
// that merely appears INSIDE the prose ("post" inside "apostasie") must not
// count as declared — this check exists to catch surprise owners. Tokens are
// runs of GitHub's login alphabet (alphanumerics and hyphens), compared
// case-insensitively (logins are case-insensitive). Residual limit, accepted:
// an owner whose login equals an English word used in the prose ("owner")
// still matches — write declarations with the logins verbatim.
func declarationNamesLogin(declaration, login string) bool {
	notLoginChar := func(char rune) bool {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z':
			return false
		case char >= '0' && char <= '9', char == '-':
			return false
		default:
			return true
		}
	}

	for _, token := range strings.FieldsFunc(declaration, notLoginChar) {
		if strings.EqualFold(token, login) {
			return true
		}
	}

	return false
}

// communityHealthFiles is the canonical fallback set the org .github
// repository must carry (O7): the security policy (pairs with the repos'
// private vulnerability reporting), the contribution terms (DCO — where
// contributors actually look), and the org profile README.
func communityHealthFiles() []string {
	return []string{"SECURITY.md", "CONTRIBUTING.md", "profile/README.md"}
}

// communityHealthLocations is everywhere GitHub resolves a community health
// file from within a repository: the root, .github/, and docs/. The org
// profile README is the exception — GitHub only reads it at profile/README.md.
func communityHealthLocations(file string) []string {
	if strings.Contains(file, "/") {
		return []string{file}
	}

	return []string{file, ".github/" + file, "docs/" + file}
}

// auditOrgCommunityHealth is O7: the org .github repository — the fallback
// mechanism GitHub resolves community health files from. Advisory verdicts
// throughout: creating repositories and authoring policy documents are human
// acts, and the repository's own compliance is enforced where it always is —
// by `limen check` inside that repository.
func (a *auditor) auditOrgCommunityHealth(org string) {
	settings, err := a.client.read.Repository(a.ctx, org, healthRepoName)

	switch {
	case absent(err):
		a.flag(
			checkOrgCommunityHealthRepo,
			StatusAdvisory,
			"(missing)",
			org+"/.github, public",
			"no org .github repository — bootstrap one with limen (it carries SECURITY.md, CONTRIBUTING.md, and the org profile README for every repo that lacks its own)",
			nil,
		)
		a.flag(checkOrgCommunityHealthSet, StatusAdvisory, "(missing)",
			strings.Join(communityHealthFiles(), listSeparator),
			"the canonical community-health set does not exist without the org .github repository", nil)

		return
	case err != nil:
		a.unverifiable(err, checkOrgCommunityHealthRepo, checkOrgCommunityHealthSet)

		return
	case settings.Private:
		// GitHub only resolves community-health fallbacks from a PUBLIC
		// .github repository; a private one silently does nothing.
		// Advisory, not a fix: flipping visibility exposes history.
		a.flag(
			checkOrgCommunityHealthRepo,
			StatusAdvisory,
			"private",
			"public",
			"the org .github repository is private — GitHub ignores it as a fallback; make it public by hand (review the history first)",
			nil,
		)
	default:
		a.flag(checkOrgCommunityHealthRepo, StatusOK, "", "", "the org .github repository exists and is public", nil)
	}

	missing, err := a.communityHealthMissing(org)
	if err != nil {
		a.unverifiable(err, checkOrgCommunityHealthSet)

		return
	}

	if len(missing) > 0 {
		a.flag(
			checkOrgCommunityHealthSet,
			StatusAdvisory,
			"missing: "+strings.Join(missing, listSeparator),
			strings.Join(communityHealthFiles(), listSeparator),
			"the org .github repository is missing: "+strings.Join(
				missing,
				listSeparator,
			)+" (looked in the root, .github/, and docs/)",
			nil,
		)

		return
	}

	a.flag(checkOrgCommunityHealthSet, StatusOK, "", "",
		"the org .github repository carries the canonical community-health set", nil)
}

// communityHealthMissing is the canonical community-health files the org
// .github repository lacks at every location GitHub resolves them from; the
// first lookup that fails for a reason other than absence is the error.
func (a *auditor) communityHealthMissing(org string) ([]string, error) {
	var missing []string

	for _, file := range communityHealthFiles() {
		found := false

		for _, location := range communityHealthLocations(file) {
			_, err := a.client.read.File(a.ctx, org, healthRepoName, location, "")
			if absent(err) {
				continue
			}

			if err != nil {
				return nil, err //nolint:wrapcheck // the client's error names the call.
			}

			found = true

			break
		}

		if !found {
			missing = append(missing, file)
		}
	}

	return missing, nil
}
