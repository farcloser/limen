// agents.go — the agents team: the one team grant the baseline asserts.
//
// Coding agents contribute through a dedicated account that is an
// organization member and holds write access through the organization's
// `agents` team (book/identity.md). A repository created without that grant is
// one the agents can read but not push to — which is what every repository
// created by hand looked like until this check existed: the bot's work
// failed at push time, on a 403 nobody had arranged.
//
// The grant is baseline apparatus, not a person: the audit asserts it and fix
// applies it — the one narrow exception to "team grants are never auto-fixed"
// (design/LIMEN-GITHUB.md), and only ever additive: write for the canonical
// team, never a removal, never a human. The team itself and its members stay
// human work: a missing team is a failing finding with the commands printed,
// never a planned change.

package github

import (
	"context"
	"errors"
	"slices"
	"strings"

	api "go.farcloser.world/fragglerock/github"
)

const (
	// agentsTeamSlug is the canonical team through which coding agents hold
	// write access on every governed repository.
	agentsTeamSlug = "agents"
	// teamPermissionPush is GitHub's API name for the "Write" team role.
	teamPermissionPush = "push"
	// The team roles, as the team-repositories list names them, that carry
	// write: GitHub's roles nest.
	roleWrite    = "write"
	roleMaintain = "maintain"
	roleAdmin    = "admin"
	// teamPath is the prefix of one team's resources, as a printed command
	// names them.
	teamPath = "/teams/"
)

var (
	errTeamGrantsScope = errors.New(
		"reading a repository's team grants needs admin on it (GitHub answers 404 without)",
	)
	errOrgTeamsScope = errors.New(
		"reading the organization's teams needs an org-scoped token (GitHub answers 404 without)",
	)
)

// grantsWrite reports whether a team-repository permission name includes
// push: GitHub's roles nest, so maintain and admin carry write as well.
func grantsWrite(permission string) bool {
	switch permission {
	case teamPermissionPush, roleMaintain, roleAdmin:
		return true
	default:
		return false
	}
}

// roleGrantsWrite reports whether a team's role on a repository, as the
// team-repositories list names it (read, triage, write, maintain, admin),
// includes write.
func roleGrantsWrite(role string) bool {
	switch role {
	case roleWrite, roleMaintain, roleAdmin:
		return true
	default:
		return false
	}
}

// teamGrantPath is the team-repository grant resource under an organization.
func teamGrantPath(owner, name string) string {
	return teamPath + agentsTeamSlug + "/repos/" + owner + "/" + name
}

// grantWriteCommand is the exact gh invocation that grants the agents team
// write on one repository — printed on the finding, and what fix runs.
func grantWriteCommand(owner, name string) string {
	return "gh api -X PUT orgs/" + owner + teamGrantPath(owner, name) + " -f permission=" + teamPermissionPush
}

// teamMissingMessage explains a missing agents team and how to create it.
// Teams and their members are people management, never auto-fixed.
func teamMissingMessage(owner string) string {
	return "the organization has no " + agentsTeamSlug + " team, so no repository can grant coding agents" +
		" write access through it: create it (gh api -X POST orgs/" + owner + "/teams -f name=" +
		agentsTeamSlug + " -f privacy=closed) and add the agents' account (gh api -X PUT orgs/" + owner +
		teamPath + agentsTeamSlug + "/memberships/<login>) — a team and its members are people," +
		" never auto-fixed"
}

// findAgentsTeam looks the canonical team up in an organization's team list.
// The list, not the team endpoint: both answer 404 to a token that cannot see
// teams at all, and only the list separates "no such team" from "cannot tell"
// — an unreadable list is unverifiable, a readable one without the team is a
// finding. found is meaningful only when there is no error.
func findAgentsTeam(ctx context.Context, target client) (bool, error) {
	teams, err := target.read.OrganizationTeams(ctx, target.owner)
	if absent(err) {
		return false, errOrgTeamsScope
	}

	if err != nil {
		return false, err //nolint:wrapcheck // the client's error names the call.
	}

	return slices.ContainsFunc(teams, func(team api.Team) bool { return team.Slug == agentsTeamSlug }), nil
}

// auditAgentsTeam asserts the agents team holds write on the repository. An
// owner that is a user account has no teams: not applicable, ok.
func (a *auditor) auditAgentsTeam(owner, name string) {
	_, err := a.client.read.Organization(a.ctx, owner)

	switch {
	case absent(err):
		a.flag(checkAgentsTeam, StatusOK, "", "",
			"not applicable: the owner is a user account, which has no teams", nil)

		return
	case err != nil:
		a.unverifiable(err, checkAgentsTeam)

		return
	}

	found, err := findAgentsTeam(a.ctx, a.client)

	switch {
	case err != nil:
		a.unverifiable(err, checkAgentsTeam)

		return
	case !found:
		a.flag(checkAgentsTeam, StatusFail, "(no such team)", agentsTeamSlug+" with "+teamPermissionPush,
			teamMissingMessage(owner), nil)

		return
	}

	grants, err := a.client.read.Teams(a.ctx, owner, name)

	switch {
	case absent(err):
		a.unverifiable(errTeamGrantsScope, checkAgentsTeam)

		return
	case err != nil:
		a.unverifiable(err, checkAgentsTeam)

		return
	}

	current := "(no access)"

	for _, grant := range grants {
		if grant.Slug != agentsTeamSlug {
			continue
		}

		if grantsWrite(grant.Permission) {
			a.flag(checkAgentsTeam, StatusOK, grant.Permission, teamPermissionPush,
				"the "+agentsTeamSlug+" team has write access", nil)

			return
		}

		current = grant.Permission
	}

	a.flag(checkAgentsTeam, StatusFail, current, teamPermissionPush,
		"the "+agentsTeamSlug+" team cannot push: coding agents can read this repository but not contribute"+
			" to it ("+grantWriteCommand(owner, name)+")",
		&Change{
			Check:   checkAgentsTeam,
			Summary: agentsTeamSlug + " team: " + current + " → " + teamPermissionPush,
			apply: func(ctx context.Context, target client) error {
				return target.write.SetTeamRepository(ctx, owner, agentsTeamSlug, owner, name, teamPermissionPush)
			},
		})
}

// auditOrgAgentsTeam asserts the agents team exists, has members, and holds
// write on every repository that is not archived — the organization-wide
// view of auditAgentsTeam, so one audit lists every repository created
// without the grant. Archived repositories are skipped: GitHub refuses
// permission changes on them, and nothing is contributed to them anyway.
func (a *auditor) auditOrgAgentsTeam(org string) {
	found, err := findAgentsTeam(a.ctx, a.client)

	switch {
	case err != nil:
		a.unverifiable(err, checkOrgAgentsTeam)

		return
	case !found:
		a.flag(checkOrgAgentsTeam, StatusFail, "(no such team)", agentsTeamSlug+" with "+teamPermissionPush,
			teamMissingMessage(org), nil)

		return
	}

	members, err := a.client.read.TeamMembers(a.ctx, org, agentsTeamSlug)
	if err != nil {
		a.unverifiable(err, checkOrgAgentsTeam)

		return
	}

	// The team's role is the entry's role_name: its permissions object is the
	// caller's own access to the repository.
	granted, err := a.client.read.TeamRepositories(a.ctx, org, agentsTeamSlug)
	if err != nil {
		a.unverifiable(err, checkOrgAgentsTeam)

		return
	}

	repos, err := a.client.read.OrganizationRepositories(a.ctx, org)
	if err != nil {
		a.unverifiable(err, checkOrgAgentsTeam)

		return
	}

	missing := reposWithoutWrite(granted, repos)

	noMembers := ""

	if len(members) == 0 {
		noMembers = " — and the team has no members: add the agents' account (gh api -X PUT orgs/" + org +
			teamPath + agentsTeamSlug + "/memberships/<login>)"
	}

	switch {
	case len(missing) > 0:
		a.flag(checkOrgAgentsTeam, StatusFail, strings.Join(missing, listSeparator),
			teamPermissionPush+" on every repository",
			"repositories the "+agentsTeamSlug+" team cannot push to"+noMembers,
			&Change{
				Check: checkOrgAgentsTeam,
				Summary: agentsTeamSlug + " team: grant " + teamPermissionPush + " on " + strings.Join(
					missing,
					listSeparator,
				),
				apply: func(ctx context.Context, target client) error {
					for _, name := range missing {
						err := target.write.SetTeamRepository(ctx, org, agentsTeamSlug, org, name, teamPermissionPush)
						if err != nil {
							return err //nolint:wrapcheck // the client's error names the call.
						}
					}

					return nil
				},
			})
	case len(members) == 0:
		a.flag(checkOrgAgentsTeam, StatusAdvisory, "(no members)", "the agents' account",
			"the "+agentsTeamSlug+" team has write on every repository but no members"+noMembers, nil)
	default:
		a.flag(checkOrgAgentsTeam, StatusOK, "", "",
			"the "+agentsTeamSlug+" team has write on every repository", nil)
	}
}

// reposWithoutWrite is every live repository the grants give no write on,
// sorted: write, maintain or admin all count as write.
func reposWithoutWrite(granted []api.TeamRepository, repos []api.Repository) []string {
	writable := map[string]bool{}

	for _, grant := range granted {
		if roleGrantsWrite(grant.RoleName) {
			writable[grant.Name] = true
		}
	}

	var missing []string

	for _, repo := range repos {
		if !repo.Archived && !writable[repo.Name] {
			missing = append(missing, repo.Name)
		}
	}

	slices.Sort(missing)

	return missing
}
