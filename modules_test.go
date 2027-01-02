package limen_test

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.farcloser.world/xos"
)

// TestGoModuleStatementCopiesAgree: the statement that lists the Go modules a
// lane enters is lib.just's go_modules_init for the commands handed to
// _per-platform and written out in every recipe body, since the shell lane
// lints a body with its interpolations opaque. The copies must be the one
// statement.
func TestGoModuleStatementCopiesAgree(t *testing.T) {
	t.Parallel()

	lib, err := xos.ReadFile(filepath.Join(".limen", "just", "lib.just"))
	if err != nil {
		t.Fatal(err)
	}

	match := regexp.MustCompile(`(?m)^go_modules_init := '(.*)'$`).FindStringSubmatch(string(lib))
	if match == nil {
		t.Fatal("lib.just has no go_modules_init")
	}

	want := match[1]
	copies := 0

	files, err := filepath.Glob(filepath.Join(".limen", "just", "*.just"))
	if err != nil {
		t.Fatal(err)
	}

	for _, file := range files {
		data, err := xos.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}

		for i, line := range strings.Split(string(data), "\n") {
			if !strings.Contains(line, "modules=(.)") || strings.Contains(line, "go_modules_init :=") {
				continue
			}

			copies++

			if got := strings.TrimSpace(line); got != want {
				t.Errorf(
					"%s:%d writes the module statement as\n  %s\nlib.just's go_modules_init is\n  %s",
					file,
					i+1,
					got,
					want,
				)
			}
		}
	}

	if copies == 0 {
		t.Error("no recipe body writes the module statement out")
	}
}

// TestLimenRequiresNoExternalModule: limen has zero external dependencies.
// Its go.mod requires our own modules, and the Go project's golang.org/x
// where one of them needs it, the toolchain's own authors; nothing else,
// directly or not. go.sum, which also names what those modules bring into
// the build, holds no other either: an external module arriving through one
// of ours fails here.
func TestLimenRequiresNoExternalModule(t *testing.T) {
	t.Parallel()

	admitted := func(module string) bool {
		return strings.HasPrefix(module, "go.farcloser.world/") || strings.HasPrefix(module, "golang.org/x/")
	}

	gomod, err := xos.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}

	required := 0

	for _, match := range regexp.MustCompile(`(?m)^(?:require\s+|\t)([^\s()]+)\s+v\S+`).FindAllStringSubmatch(
		string(gomod), -1,
	) {
		required++

		if !admitted(match[1]) {
			t.Errorf("go.mod requires %s, which is neither ours nor the Go project's", match[1])
		}
	}

	if required == 0 {
		t.Error("go.mod was read as requiring nothing: the test no longer reads it")
	}

	gosum, err := xos.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}

	for line := range strings.SplitSeq(strings.TrimSpace(string(gosum)), "\n") {
		if module, _, _ := strings.Cut(line, " "); !admitted(module) {
			t.Errorf("go.sum names %s, which is neither ours nor the Go project's", module)
		}
	}
}
