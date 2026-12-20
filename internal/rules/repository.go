package rules

import "github.com/farcloser/limen/internal/repository"

const ruleRepository = "repository"

// Declaration is what a repository says it is: what its .repository.yaml
// holds.
type Declaration = repository.Declaration

// checkRepository judges .repository.yaml: every repository carries one, the
// file has the shape, and what it declares is something GitHub takes.
// Offline, like every check: whether GitHub shows what the file says is
// `limen github check`'s to answer.
func checkRepository(root string) Finding {
	_, found, err := repository.Load(root)
	if err != nil {
		return fail(ruleRepository, repository.File, err.Error())
	}

	if !found {
		return fail(ruleRepository, "", "no "+repository.File+
			": a repository declares its description and topics (see book/mandatory-files.md)")
	}

	return Finding{
		Rule:    ruleRepository,
		Status:  StatusOK,
		Path:    repository.File,
		Message: repository.File + " declares a description and topics GitHub takes",
	}
}

// remediateRepository writes the declaration bootstrap was given. What a
// repository is, is its author's to say: fix has no declaration and writes
// none, and a file that is not the shape is never rewritten.
func remediateRepository(root string, declared Declaration) Outcome {
	finding := checkRepository(root)
	if finding.OK() {
		return Outcome{Rule: ruleRepository, Action: ActionNone, Path: finding.Path, Message: finding.Message}
	}

	if finding.Path != "" || declared.Description == "" {
		return Outcome{Rule: ruleRepository, Action: ActionAdvisory, Path: finding.Path, Message: finding.Message}
	}

	data, err := repository.Format(declared)
	if err != nil {
		return Outcome{Rule: ruleRepository, Action: ActionAdvisory, Message: err.Error()}
	}

	if err := writeFile(root, repository.File, string(data)); err != nil {
		return failed(ruleRepository, repository.File, err)
	}

	return Outcome{
		Rule: ruleRepository, Action: ActionCreated, Path: repository.File, Message: "wrote " + repository.File,
	}
}
