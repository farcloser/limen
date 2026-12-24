# Creating and onboarding an organization

A new GitHub organization, from nothing to one whose repositories are born governed and
whose pull requests the bot can open: the steps in order, who takes each, and why it stands
where it does. The reasoning behind each setting is in [GitHub settings](./github.md) and
[identity and keys](./identity.md); this page is the order.

The order is the point. An organization's settings decide what every *new* repository is
born with, so they are set before the first repository exists, and the first repository is
the organization's own `.github`. Steps 1 to 6 are the human's, with an owner's token, a
browser and the machine, but for the invitation the bot accepts in step 2; its first pull
request is in step 7.

## The steps

1. **The human creates the organization**, and is its owner.

2. **The human brings the bot in, and the bot accepts.** The human creates a team named
   `agents` and adds the bot's account to it, which invites the bot to the organization in
   the same act:

   ```
   gh api -X POST orgs/<org>/teams -f name=agents -f privacy=closed
   gh api -X PUT orgs/<org>/teams/agents/memberships/<bot> -f role=member
   ```

   The bot's only access anywhere is what that team is granted
   ([the bot's identity](./identity.md#the-bots-identity)), and limen reports a missing or
   empty team but never creates or fills one: membership is a human's decision. Until the
   invitation is accepted the bot's membership reads `pending`, of the organization and of
   the team alike, and the team counts nobody. A session accepts it, as the bot, without
   being asked:

   ```
   gh api -X PATCH user/memberships/orgs/<org> -f state=active
   ```

   Both then read `active` (`gh api orgs/<org>/memberships/<bot>`). The team itself the
   bot's token cannot read: it answers 404, as the list of installed Apps does, so a
   session cannot confirm the next step and the human's check in step 4 does.

3. **The human installs Renovate on the organization**, for all repositories, so that one
   created later is covered without a second visit. It is a consent flow in a browser, and
   the one GitHub App the baseline depends on: without it no pin moves in any repository of
   the organization, silently.

4. **The human sets the organization's floor:** `limen github check -org <name>`, read,
   then `limen github fix -org <name>`, with an owner's token
   ([authentication](./github.md#authentication): the governed fields are absent from the
   answer to anyone else, and read as `unverifiable`). It is run from any directory at this
   point: the exceptions file it would read lives in a repository that does not exist yet.
   On an organization GitHub had just created (packcloser, 2026-11-26) the first check
   found five failures and the fix wrote all five: members creating public repositories
   (it turns member repository creation off altogether, the one form every plan has),
   members creating public Pages sites, the organization-wide sign-off, Actions allowed to
   all, and `uses:` not required to be pinned. The members' default permission, forking of
   private repositories, the workflow token and the approval of fork pull requests were
   already as the floor wants them. The agents team's grant has no repository to apply to
   yet. That run came after steps 2 and 3, and found the team and Renovate in place; the
   fix run before them was not tried.

   The same fix creates the default code security configuration, where the organization
   has none, and makes it the default for new repositories: without one, each repository
   created from here on is born unconfigured. What it carries and why is in
   [GitHub settings](./github.md). packcloser's was created by hand, by the two requests
   the fixer now makes, before the fixer made them.

5. **The human sets by hand what the fixer does not write.** After the fix the check still
   fails, on advisories: it exits non-zero on any of them, so each is done, here or in a
   later step, before the organization reads clean. In the organization's settings:
   - two-factor authentication required, once every member has it: turning it on removes
     the members who do not;
   - members may not change a repository's visibility, nor delete or transfer one: the API
     reads both and writes neither;
   - the profile's description, one line.

   The other advisories of that run are a later step's own: the owner roster and the
   `.github` repository (step 7). The check of the tokens granted on the organization
   reads `unverifiable` until then too, under any setting: its declaration is in that
   repository.

6. **The human tells the machine**, from a clone of limen-install at its latest release.
   The commands as they stand on this rig, the new organization's name the one thing added
   to the last:

   ```
   ./limen-install && ./limen-install --status
   taciturn key list -format ssh > "$TMPDIR/closer-claudio.pub"
   ./limen-install-agent --write ~/Library/Caches/ossein \
     --org corecloser --org duncanite --org farcloser --org forkcloser --org mycophonic \
     --org packcloser \
     closer-claudio claudio@farcloser.world "$TMPDIR/closer-claudio.pub"
   ```

   - The first brings the machine's toolset to that release now, without waiting for the
     nightly run, and says whether the machine is where the release puts it. The `--org`
     option needs a release that has it.
   - The second writes the bot's public key as its agent prints it: on this rig one line,
     the key the bot's commits are signed with (packcloser, 2026-11-26). It is run from
     the human's terminal: in a session's sandbox it fails on taciturn's key store lock.
     The installer reads the file's first line and no other. Where taciturn holds more
     than one key, the bot's is the one every repository lists for it in `.lint-signers`
     with no `valid-before`, and this writes that one alone, from the limen-install clone
     itself:

     ```
     awk '$1 == "claudio@farcloser.world" && $2 !~ /valid-before/ { print $3, $4, "closer-claudio" }' \
       .lint-signers > "$TMPDIR/closer-claudio.pub"
     ```

   - The third names every organization and every `--write` directory, not the new one
     alone: both lists are the run's own, and what is not named again is dropped
     ([the bot's sandbox](./identity.md#the-bots-sandbox)). The list above is the rig's
     whole list; a new organization adds its name to it here, in the change that onboards
     it. The bot's own account is not in it: no session pushes to a repository there.

   What says it took (packcloser, 2026-11-26):
   - the last entry of `autoMode.environment` in `~/.claude/settings.json` names every
     organization of the list, the new one last: `Source control: github.com/…,
     github.com/<org> and all repos under them`. It is the one entry the installer writes;
     the entries above it are kept by hand, and it leaves them as they are.
   - `./limen-install --status` reads `✓ pins: the root holds this script's`. It reads the
     root `HERMETIC_ROOT_DIR` names, which under a session is the sessions' own; `env -u
     HERMETIC_ROOT_DIR ./limen-install --status` reads the human's there. A session can run
     both, and both then exit non-zero on the nightly job, reported as not loaded while its
     file is in place under `~/Library/LaunchAgents`: that one line is the human's
     terminal's to read.
   - nothing appears in a `--write` directory: the option lets the sandbox write there, and
     writes nothing itself.

   Where sessions run under the command classifier, the `--org` list is what tells it the
   organization's repositories are the machine's own source control, so this comes before
   the bot's first push. The human's part of the next step does not wait for it.

7. **The organization's `.github` repository, its first.** Created as
   [any repository is](./github.md#creating-a-repository), in that order: the human creates
   it empty and **public** (GitHub ignores a private one as a source of community-health
   files) and runs `limen github fix -repo <name>/.github`, which grants the `agents` team
   write; the bot pushes the empty `Birth` commit that creates `main`; the bootstrap is the
   bot's first pull request; the human approves it and runs the fixer again. Beside what
   `limen bootstrap` seeds, that first pull request carries what makes it the
   organization's:
   - the community-health files, under `.github/`: `SECURITY.md`, `CONTRIBUTING.md` with
     the sign-off terms, and the rest of the set a sibling organization's `.github`
     carries;
   - what that set's own check needs. The sibling's `.justfile` validates the issue forms
     in `lint`, with `yq`: the pull request pins it (`just do tools add mikefarah/yq
     <version>`), or `lint` stops at "yq is not runnable". And the seeded `ci.yaml` calls
     the shared lanes on one linux leg, `with: os: '["ubuntu-24.04"]'`, as the sibling's
     does: the repository ships no code, and the aqua registry packages no `yq` for
     windows on arm64, where the canonical matrix ends at "yq: command not found";
   - the profile, `profile/README.md`;
   - `.lint-github.yaml`, with two declarations: the owner roster, which limen goes on
     checking and is no exemption, and the token inventory's, the one check a personal
     token can never read ([GitHub settings](./github.md)):

     ```yaml
     org-admins: <login> is the sole owner of this organization
     org-personal-access-tokens: read by GitHub App tokens only; audited with a personal token
     ```

   - `.lint-signers`, copied from a sibling repository, as in every repository.

8. **The human runs the check again, from a checkout of that repository:** `limen github
   check -org <name>`. It reads the declarations there, and it is the first run that can
   come back clean. What it still reports is what is still missing.

9. **Each account watches the organization.** `limen github watch -org <name>` subscribes
   the account the token belongs to, so it is run twice: by a session, for the bot, and by
   the human, for the human's account ([watching an organization](./github.md#watching-an-organization)).
   It is run again whenever repositories have been added. The installed limen has to be a
   release that carries the command: the one on the rig when packcloser was onboarded
   (2026-11-26) answered `unknown github command "watch"`, and the step waited for the
   next.

10. **limen's Renovate preset learns the name.** The shared preset names our organizations
    in five rules of `.limen/renovate.json`: the one that proposes an own release as soon as
    it exists, the two that keep own releases out of the third-party groups, the one
    that reads a fork's rebuild tag, and the one that reads our pins against the releases
    alone. An organization missing from them has its releases held
    for the cooldown in every repository that consumes them, grouped with third parties,
    a rebuild tag of its own never proposed, and a pin proposed from a tag whose release
    never came out. One change in limen, and the release that carries it.

11. **Repositories.** A new one is created as [any repository is](./github.md#creating-a-repository).
    One that exists elsewhere is transferred, which is the next section.

## Moving a repository in

A transfer changes a repository's owner, and every place that names the old one. The human
makes it, with an owner's token in both organizations, and then runs the fixer on the new
name, from a directory that is no repository:

```
gh api -X POST repos/<old org>/<repo>/transfer -f new_owner=<org>
limen github fix -repo <org>/<repo>
```

The organization's `.github` repository does not have to exist first. What a rename of
seven repositories showed on 2026-11-26, and the transfer of three from one of our
organizations to another (curl, openssh and testbin, 2026-11-27):

- **The transfer answers before it has finished.** A fix run straight after it was refused
  on the ruleset, `HTTP 403: Repository has been locked`, and the old name still answered
  as itself, not yet as a redirect. The fix is run once `gh api repos/<old org>/<repo> -q
  .full_name` reads the new name; a few seconds later it had nothing left to fix.
- **What the organization grants does not travel.** The `agents` team is the old
  organization's. That fix grants the new one's, before the bot pushes, as for a new
  repository, and `limen github check -repo` says what else the move left behind.
- **GitHub redirects most of the old name, not all of it.** The repository's page, its pull
  requests, its workflow runs and its release downloads answered with a redirect; a link to
  an issue under an old name answered 404, and the link check failed on it in every
  repository that cited it. Links are moved to the new name, the ones that redirect with the
  ones that do not.
- **A release's attestation stays in the organization it was built in.** After the
  transfer, the attestation of a release cut before it is listed under the old organization
  and under neither name of the repository: `gh attestation verify --owner <old org>`
  passes, and `--repo` answers 404 for the old name and for the new. A registry entry with
  a signer workflow is verified by repository, so the pinned release is refused on every
  install that no cache answers, in every repository that pins it
  (https://github.com/packcloser/graphviz/actions/runs/45977108062). A repository that
  others pin with such an entry therefore cuts a release in its new organization as the
  first thing after the move, and the entry, the pin's name and the checksums move to that
  release at once.
- **A signature names the workflow it was made by.** A registry entry that verifies a
  signer identity built from `owner/repo` (cosign's certificate identity) goes on verifying
  the releases cut before a rename, and fails the first one cut after it. The entry, the
  pin's name and the checksums move with that first release, not before and not after.
- **A path that carries the name is a grant somewhere.** A tool installed from a release is
  stored under its owner's name. Where something is bound to that path, as the bot key's
  peers are to the ssh the installer puts on the machine
  ([the bot's sandbox](./identity.md#the-bots-sandbox)), the binding is widened by the
  human before the pin moves, or what it guards stops for every session at once.
- **A Go module path is its own name.** Released versions keep the path they were tagged
  with; the move to a new path is a change of `go.mod` and of every import, in one commit,
  and Renovate does not propose it, since to it the new path is another module.
