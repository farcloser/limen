package rules

import "github.com/farcloser/limen/internal/repository"

// checkRepository judges .repository.yaml when the repository carries one:
// the file has the shape, and what it declares is something GitHub takes. A
// repository without the file declares nothing, and has no finding. Offline,
// like every check: whether GitHub shows what the file says is `limen github
// check`'s to answer.
func checkRepository(root string) (Finding, bool) {
	const rule = "repository"

	_, found, err := repository.Load(root)
	if !found && err == nil {
		return Finding{}, false
	}

	if err != nil {
		return fail(rule, repository.File, err.Error()), true
	}

	return Finding{
		Rule:    rule,
		Status:  StatusOK,
		Path:    repository.File,
		Message: repository.File + " declares a description and topics GitHub takes",
	}, true
}
