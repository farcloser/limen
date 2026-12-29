# `limen github`: reference

What `limen github check` and `limen github fix` read and write, kept beside the code that
does it: two tests hold this page to the checks and to the endpoints the code calls. Why each
setting is what it is, is the engineering book's
[GitHub chapter](https://github.com/farcloser/regula/blob/main/book/github.md).

## Every declarable identifier

A repository that deviates from a check says so in `.lint-github.yaml`, at its root, as
`check-identifier: reason`. Every identifier that file takes, grouped
(`TestReferenceEntriesAreChecks` and `TestReferenceCoversEveryCheck` hold the list to the
check catalog):

```yaml
# .lint-github.yaml — every declarable identifier
# --- Repository: security posture ---
# secret-scanning: <reason>
# secret-scanning-push-protection: <reason>
# dependabot-alerts: <reason>
# dependabot-security-updates: <reason>  # baseline is OFF (Renovate is the one bot); exempt to keep Dependabot's own PRs
# private-vulnerability-reporting: <reason>
# code-scanning: <reason>  # OPT-IN: listing this REQUIRES CodeQL default setup (a stricter floor), never exempts
# --- Repository: Actions hardening ---
# actions-workflow-permissions: <reason>
# actions-approve-pull-requests: <reason>
# actions-allowed: <reason>
# actions-fork-pr-approval: <reason>
# actions-access-level: <reason>
# --- Repository: merge & branch workflow ---
# merge-methods: <reason>
# squash-commit-defaults: <reason>
# delete-branch-on-merge: <reason>
# auto-merge: <reason>
# update-branch-suggestions: <reason>
# default-branch: <reason>
# web-commit-signoff: <reason>
# --- Repository: rulesets ---
# ruleset-default-branch: <reason>
# ruleset-version-tags: <reason>
# legacy-branch-protection: <reason>
# --- Repository: hygiene & surface ---
# description: <reason>
# homepage: <reason>
# topics: <reason>
# issues: <reason>
# wiki: <reason>
# projects: <reason>
# discussions: <reason>
# forking: <reason>
# pages: <reason>
# community-health-files: <reason>  # a fork keeping upstream's security policy, say
# outside-collaborators: <reason>
# webhooks: <reason>
# deploy-keys: <reason>
# actions-secrets: <reason>
# environments: <reason>
# agents-team: <reason>
# renovate-processing: <reason>  # self-hosted Renovate without a dashboard, say
# --- Organization (only read by `limen github … -org <name>`) ---
# org-two-factor-requirement: <reason>
# org-default-repository-permission: <reason>
# org-members-create-public-repositories: <reason>
# org-members-fork-private-repositories: <reason>
# org-members-change-repository-visibility: <reason>
# org-members-delete-repositories: <reason>
# org-members-create-public-pages: <reason>
# org-web-commit-signoff: <reason>
# org-admins: <owner logins>  # the roster declaration: every actual owner login must appear here
# org-actions-enabled-repositories: <reason>
# org-actions-allowed: <reason>
# org-actions-sha-pinning: <reason>
# org-actions-workflow-permissions: <reason>
# org-actions-approve-pull-requests: <reason>
# org-actions-fork-pr-approval: <reason>
# org-actions-self-hosted-runners: <reason>
# org-code-security-configuration: <reason>
# org-dependabot-security-updates: <reason>  # Dependabot raises the fix PRs here, not Renovate, say
# org-installed-apps: <reason>
# org-renovate-installed: <reason>  # Renovate is self-hosted from <repo>, say
# org-webhooks: <reason>
# org-actions-secrets: <reason>
# org-teams: <reason>
# org-agents-team: <reason>
# org-personal-access-tokens: <reason>  # read by GitHub App tokens only: declared where the audit runs with a personal token
# org-profile-description: <reason>
# org-community-health-repo: <reason>
# org-community-health-content: <reason>
```

## The token's permissions

The fine-grained permissions, by what the code calls (`internal/github`; a full audit's reads are
held to this table by `TestAuditEndpointFamilies`, so a new read moves it): `check` needs the read
column, `fix` the write column, each on the repositories audited or the organization. A permission
the token lacks fails nothing up front: the checks it serves answer `unverifiable`.

| Scope | Permission | `check` | `fix` | What it serves |
|---|---|---|---|---|
| repository | Metadata | read | read | the repository object, its rulesets, outside collaborators, the private vulnerability reporting flag; every repository permission grants it |
| repository | Administration | read | write | Actions permissions and allow-list, vulnerability alerts and automated fixes, code scanning default setup, teams, deploy keys; `fix` writes the repository's settings, its topics, its rulesets, the `release` environment and its deployment branch policies, and the agents team's grant |
| repository | Actions | read | read | the environments list |
| repository | Environments | read | read | an environment's secrets |
| repository | Secrets | read | read | the repository's Actions secrets |
| repository | Webhooks | read | read | the webhooks |
| repository | Pages | read | read | the Pages site |
| repository | Contents | read | write | the workflow files, the repository's declaration, the default branch's object, the community-health files in the tree; `fix` renames the default branch |
| repository | Issues | read | read | Renovate's open issues, the dashboard |
| organization | Administration | read | write | the Actions policy, code security configurations, app installations; `fix` writes the organization's settings, its Actions policy and its configurations |
| organization | Members | read | read | members, teams, a team's members and repositories; the agents team's grant is the repository's Administration write with this |
| organization | Secrets | read | read | the organization's Actions secrets |
| organization | Self-hosted runners | read | read | the runners |
| organization | Webhooks | read | read | the webhooks |
| organization | Personal access tokens | read | read | the fine-grained tokens granted access, an App token's only: GitHub serves this endpoint to no fine-grained personal access token, so under one the check is `unverifiable` |

`GET /orgs/{org}` and `GET /users/{login}` need no permission; the organization's governed
fields are in the response for an owner's token only. A classic token's scope is each
endpoint's own, not one per row: the organization's webhooks need `admin:org_hook`, the
collaborators list `read:org` beside `repo`, and the token inventory is read by no classic
token. `gh auth login`'s minimum scopes, `repo`, `read:org` and `gist`, read the repository
rows and leave the organization's governed fields unread.
