package github

import (
	"context"
	"fmt"
	"slices"
	"strings"

	api "go.farcloser.world/fragglerock/github"

	"github.com/farcloser/limen/internal/repository"
)

// What a repository says it is, GitHub's copy of it: the description, the
// homepage and the topics. A repository that declares them (.repository.yaml,
// see internal/repository) is held to its declaration, read from its default
// branch and never from the working directory: an audit may be of another
// repository, or of every repository of an organization, and what GitHub
// shows follows what was merged, not what is being edited. The declaration is
// reviewed text, so a difference is a failure the fixer repairs by copying
// it; a repository that declares nothing keeps the advisories it had, content
// being a human's to write.
const checkHomepage = "homepage"

// declarationFile reads the repository's declaration from its default
// branch, and whether there is one.
func (a *auditor) declarationFile() ([]byte, bool, error) {
	data, err := a.fileContent(repository.File)
	if absent(err) {
		return nil, false, nil
	}

	if err != nil {
		return nil, false, err
	}

	return data, true, nil
}

// auditDeclaration holds the repository's description, homepage and topics
// to what it declares.
func (a *auditor) auditDeclaration(settings *api.Repository) {
	data, found, err := a.declarationFile()
	if err != nil {
		a.unverifiable(err, checkDescription, checkHomepage, checkTopics)

		return
	}

	if !found {
		a.auditUndeclared(settings)

		return
	}

	declared, err := repository.Parse(data)
	if err != nil {
		// Not a failure the fixer repairs: the file is the repository's own,
		// and `limen check` names the line in its checkout.
		for _, check := range []string{checkDescription, checkHomepage, checkTopics} {
			a.flag(check, StatusAdvisory, "", "",
				"the default branch's declaration cannot be read, so nothing is compared with it: "+err.Error(), nil)
		}

		return
	}

	a.auditDeclaredText(checkDescription, "description", settings.Description, declared.Description,
		func(patch *settingsPatch) { patch.repository.Description = new(declared.Description) })
	a.auditDeclaredText(checkHomepage, "homepage", settings.Homepage, declared.Homepage,
		func(patch *settingsPatch) { patch.repository.Homepage = new(declared.Homepage) })
	a.auditDeclaredTopics(settings, declared.Topics)
}

// auditUndeclared judges a repository that declares nothing: that it has a
// description, and topics when it is public.
func (a *auditor) auditUndeclared(settings *api.Repository) {
	if strings.TrimSpace(settings.Description) == "" {
		a.flag(checkDescription, StatusAdvisory, "(empty)", "non-empty",
			"the repository has no description: declare one in "+repository.File+" (content is human work)", nil)
	} else {
		a.flag(checkDescription, StatusOK, "", "", "description present", nil)
	}

	a.flag(checkHomepage, StatusOK, "", "", "no "+repository.File+": the homepage is not judged", nil)

	if !settings.Private && len(settings.Topics) == 0 {
		a.flag(checkTopics, StatusAdvisory, noValue, "at least one",
			"public repositories should carry topics for discoverability: declare them in "+repository.File, nil)
	} else {
		a.flag(checkTopics, StatusOK, "", "", "topics present (or repository is private)", nil)
	}
}

// noValue is how a finding prints a value that is absent.
const noValue = "(none)"

// shown is a value as a finding prints it, an absent one said.
func shown(value string) string {
	if value == "" {
		return noValue
	}

	return value
}

// auditDeclaredText compares one field of the repository object with its
// declaration; the fix rides the consolidated settings PATCH. An empty
// declared value clears the field: GitHub takes "" for none.
func (a *auditor) auditDeclaredText(check, field, live, declared string, stage func(*settingsPatch)) {
	if live == declared {
		a.flag(check, StatusOK, "", "", "the "+field+" is the one "+repository.File+" declares", nil)

		return
	}

	a.flag(check, StatusFail, shown(live), shown(declared),
		"the "+field+" is not the one "+repository.File+" declares",
		a.patchSettings(check, fmt.Sprintf("%s: %q → %q", field, live, declared), stage))
}

// auditDeclaredTopics compares the repository's topics with the declared
// ones, as sets. A public repository that declares none is an advisory, not
// a difference: the list to write is the repository's to choose.
func (a *auditor) auditDeclaredTopics(settings *api.Repository, declared []string) {
	if !settings.Private && len(declared) == 0 {
		a.flag(checkTopics, StatusAdvisory, "(none declared)", "at least one",
			"public repositories should carry topics for discoverability: "+repository.File+" declares none", nil)

		return
	}

	live := slices.Clone(settings.Topics)
	slices.Sort(live)

	if slices.Equal(live, declared) {
		a.flag(checkTopics, StatusOK, "", "", "the topics are the ones "+repository.File+" declares", nil)

		return
	}

	current, desired := shown(strings.Join(live, " ")), shown(strings.Join(declared, " "))
	names := slices.Clone(declared)

	a.flag(checkTopics, StatusFail, current, desired,
		"the topics are not the ones "+repository.File+" declares",
		&Change{
			Check:   checkTopics,
			Summary: "topics: " + current + " → " + desired,
			apply: func(ctx context.Context, target client) error {
				return target.write.ReplaceTopics(ctx, target.owner, target.repo, names)
			},
		})
}
