package rules_test

import (
	"path/filepath"
	"strings"
	"testing"

	"go.farcloser.world/xos"

	"github.com/farcloser/limen"
	"github.com/farcloser/limen/internal/rules"
)

const releaseWorkflow = ".github/workflows/release.yaml"

// lane is one of limen's reusable release lanes: the workflow it is, and the
// release.yaml of a project on it.
type lane struct {
	reusable string
	caller   func(repository, revision, version string) string
}

// lanes are the release lanes, by name.
func lanes() map[string]lane {
	return map[string]lane{
		"apple":  {reusable: "limen-release-apple.yaml", caller: rules.CanonicalAppleCallerFor},
		"matrix": {reusable: "limen-release-matrix.yaml", caller: rules.CanonicalMatrixCallerFor},
	}
}

// files is a compliant repository whose release.yaml calls the lane at the
// test release's commit.
func (l lane) files() map[string]string {
	files := compliantFiles()
	files[releaseWorkflow] = l.caller(testRepository, testRevision, testVersion)

	return files
}

func releaseOutcomes(t *testing.T, root string, opts rules.FixOptions) []rules.Outcome {
	t.Helper()

	var found []rules.Outcome

	for _, o := range rules.Fix(t.Context(), root, opts) {
		if o.Path == releaseWorkflow {
			found = append(found, o)
		}
	}

	return found
}

// atRelease is a fix by the test release.
func atRelease() rules.FixOptions {
	return rules.FixOptions{Policy: consumer(), SelfRevision: testRevision, SelfVersion: testVersion}
}

// TestLaneCallerCanonicalPasses: a release.yaml calling a lane is held as a
// thin caller; canonical, it passes every rule and fix reports it once,
// untouched.
func TestLaneCallerCanonicalPasses(t *testing.T) {
	t.Parallel()

	for name, lane := range lanes() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root := writeRepo(t, lane.files())

			for _, f := range rules.Check(root, consumer()) {
				if !f.OK() {
					t.Errorf("the canonical caller must pass %s: %s", f.Rule, f.Message)
				}
			}

			outcomes := releaseOutcomes(t, root, atRelease())
			if len(outcomes) != 1 || outcomes[0].Action != rules.ActionNone {
				t.Errorf("release.yaml outcomes: %+v, want one, untouched", outcomes)
			}
		})
	}
}

// TestLaneCallerDriftResetAroundReference: a body edited beside a reference
// Renovate moved fails, and fix resets the body keeping the reference.
func TestLaneCallerDriftResetAroundReference(t *testing.T) {
	t.Parallel()

	for name, lane := range lanes() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			files := lane.files()
			moved := strings.Replace(
				files[releaseWorkflow], testRevision+" # "+testVersion, otherRevision+" # v10.0.0", 1,
			)
			files[releaseWorkflow] = moved + "  stray:\n    runs-on: ubuntu-24.04\n"
			root := writeRepo(t, files)

			if f := findingByRule(rules.Check(root, consumer()), "workflows"); f.OK() ||
				!strings.Contains(f.Message, "canonical caller") {
				t.Errorf("an edited caller must fail: %v %s", f.OK(), f.Message)
			}

			outcomes := releaseOutcomes(t, root, atRelease())
			if len(outcomes) != 1 || outcomes[0].Action != rules.ActionOverwrote {
				t.Errorf("release.yaml outcomes: %+v, want one reset", outcomes)
			}

			data, _ := xos.ReadFile(filepath.Join(root, filepath.FromSlash(releaseWorkflow)))
			if string(data) != moved {
				t.Errorf("fix must reset the body and keep the reference:\n%s", data)
			}
		})
	}
}

// TestLaneCallerLocalOutsideLimen: a project that points its release.yaml at
// a lane by its local path has declared the lane; fix sets the release's
// commit, since the lane lives in limen alone.
func TestLaneCallerLocalOutsideLimen(t *testing.T) {
	t.Parallel()

	for name, lane := range lanes() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			files := compliantFiles()
			files[releaseWorkflow] = "name: release\njobs:\n  release:\n    uses: ./.github/workflows/" +
				lane.reusable + "\n"
			root := writeRepo(t, files)

			if f := findingByRule(rules.Check(root, consumer()), "workflows"); f.OK() ||
				!strings.Contains(f.Message, "farcloser/limen/.github/workflows/"+lane.reusable+"@<commit>") {
				t.Errorf("a local reference outside limen must fail naming the commit form: %v %s", f.OK(), f.Message)
			}

			outcomes := releaseOutcomes(t, root, atRelease())
			if len(outcomes) != 1 || outcomes[0].Action != rules.ActionOverwrote {
				t.Errorf("release.yaml outcomes: %+v, want one reset", outcomes)
			}

			data, _ := xos.ReadFile(filepath.Join(root, filepath.FromSlash(releaseWorkflow)))
			if string(data) != lane.caller(testRepository, testRevision, testVersion) {
				t.Errorf("fix must write the lane's canonical caller at the release's commit:\n%s", data)
			}

			// A development build has no commit to write.
			root = writeRepo(t, files)

			outcomes = releaseOutcomes(t, root, rules.FixOptions{Policy: consumer()})
			if len(outcomes) != 1 || outcomes[0].Action != rules.ActionAdvisory {
				t.Errorf("a development build must leave an advisory: %+v", outcomes)
			}
		})
	}
}

// TestLaneCallerOnRenovateBranch: a drifted lane caller on a Renovate branch
// is left for a hand push, like the other callers.
func TestLaneCallerOnRenovateBranch(t *testing.T) {
	t.Parallel()

	for name, lane := range lanes() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			files := lane.files()
			files[releaseWorkflow] += "  stray:\n    runs-on: ubuntu-24.04\n"
			root := writeRepo(t, files)

			opts := atRelease()
			opts.RenovateBranch = true

			outcomes := releaseOutcomes(t, root, opts)
			if len(outcomes) != 1 || outcomes[0].Action != rules.ActionAdvisory {
				t.Errorf("release.yaml outcomes: %+v, want one advisory", outcomes)
			}

			data, _ := xos.ReadFile(filepath.Join(root, filepath.FromSlash(releaseWorkflow)))
			if string(data) != files[releaseWorkflow] {
				t.Error("a Renovate branch's fix-up must not write a workflow file")
			}
		})
	}
}

// TestPlainReleaseStaysTheProjects: a release.yaml that calls no lane is the
// seeded-once workflow, the project's own once seeded.
func TestPlainReleaseStaysTheProjects(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	files[releaseWorkflow] = strings.Replace(limen.CanonicalWorkflowRelease, "name: release", "name: mine", 1)
	root := writeRepo(t, files)

	if f := findingByRule(rules.Check(root, consumer()), "workflows"); !f.OK() {
		t.Errorf("an edited seeded-once release workflow is the project's: %s", f.Message)
	}

	for _, o := range releaseOutcomes(t, root, atRelease()) {
		if o.Action != rules.ActionNone {
			t.Errorf("fix touched the project's release workflow: %+v", o)
		}
	}
}

// TestLaneCallerReferenceMustBeACommit: a release.yaml naming a lane at a
// branch or a tag has declared the lane, so the caller rule fails it and fix
// pins the line to the release's commit, as for the three callers.
func TestLaneCallerReferenceMustBeACommit(t *testing.T) {
	t.Parallel()

	for name, lane := range lanes() {
		for kind, ref := range map[string]string{"branch": "main # v10.0.0", "tag": "v0.17.0"} {
			t.Run(name+" at a "+kind, func(t *testing.T) {
				t.Parallel()

				files := lane.files()
				files[releaseWorkflow] = strings.Replace(
					files[releaseWorkflow], testRevision+" # "+testVersion, ref, 1,
				)
				root := writeRepo(t, files)

				if f := findingByRule(rules.Check(root, consumer()), "workflows"); f.OK() ||
					!strings.Contains(f.Message, "does not call "+lane.reusable) {
					t.Errorf("a reference that is not a commit must fail: %v %s", f.OK(), f.Message)
				}

				rules.Fix(t.Context(), root, atRelease())

				data, _ := xos.ReadFile(filepath.Join(root, filepath.FromSlash(releaseWorkflow)))
				if string(data) != lane.files()[releaseWorkflow] {
					t.Errorf("fix must pin the line to the release's commit:\n%s", data)
				}
			})
		}
	}
}

// TestALaneCallerIsItsOwnLanes: the callers differ, so a release.yaml is
// held to the lane it names and to no other, and one naming both lanes is
// neither's.
func TestALaneCallerIsItsOwnLanes(t *testing.T) {
	t.Parallel()

	apple, matrix := lanes()["apple"], lanes()["matrix"]
	if apple.caller(testRepository, testRevision, testVersion) ==
		matrix.caller(testRepository, testRevision, testVersion) {
		t.Fatal("the two lanes' callers are one file")
	}

	// The matrix lane's body under the Apple lane's name.
	files := compliantFiles()
	files[releaseWorkflow] = strings.ReplaceAll(matrix.files()[releaseWorkflow], matrix.reusable, apple.reusable)
	root := writeRepo(t, files)

	if f := findingByRule(rules.Check(root, consumer()), "workflows"); f.OK() ||
		!strings.Contains(f.Message, "canonical caller") {
		t.Errorf("one lane's body calling the other must fail: %v %s", f.OK(), f.Message)
	}

	rules.Fix(t.Context(), root, atRelease())

	data, _ := xos.ReadFile(filepath.Join(root, filepath.FromSlash(releaseWorkflow)))
	if string(data) != apple.files()[releaseWorkflow] {
		t.Errorf("fix must write the caller of the lane the file names:\n%s", data)
	}

	// Both lanes in one file.
	files = matrix.files()
	files[releaseWorkflow] += "  apple:\n    uses: farcloser/limen/.github/workflows/" + apple.reusable +
		"@" + testRevision + " # " + testVersion + "\n"
	root = writeRepo(t, files)

	if f := findingByRule(rules.Check(root, consumer()), "workflows"); f.OK() {
		t.Error("a release.yaml that calls two lanes must fail")
	}
}

// TestTheMatrixCallerStartsByHandAndTheAppleOneDoesNot: a manual run is the
// matrix lane's dry run, so its caller carries the trigger; the Apple lane
// has none, its sign job holding credentials a manual run must never reach.
func TestTheMatrixCallerStartsByHandAndTheAppleOneDoesNot(t *testing.T) {
	t.Parallel()

	const manual = "\n  workflow_dispatch:\n"

	if caller := lanes()["matrix"].files()[releaseWorkflow]; !strings.Contains(caller, manual) {
		t.Errorf("the matrix lane's caller has no manual trigger, its dry run:\n%s", caller)
	}

	if caller := lanes()["apple"].files()[releaseWorkflow]; strings.Contains(caller, "workflow_dispatch") {
		t.Errorf("the Apple lane's caller can be started by hand:\n%s", caller)
	}
}

// TestTheMatrixCallersDryRunStandsApartFromItsRelease: a dry run can be
// started on a tag, and a group keeps one pending run. Keyed by the ref
// alone, a second dry run would replace a release waiting behind the first.
func TestTheMatrixCallersDryRunStandsApartFromItsRelease(t *testing.T) {
	t.Parallel()

	const group = "\n  group: ${{ github.workflow }}-${{ github.event_name }}-${{ github.ref }}\n"

	if caller := lanes()["matrix"].files()[releaseWorkflow]; !strings.Contains(caller, group) {
		t.Errorf("the matrix lane's caller does not key its concurrency by the event:\n%s", caller)
	}
}
