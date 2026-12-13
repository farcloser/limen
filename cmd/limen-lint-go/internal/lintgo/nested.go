package lintgo

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
)

// excludeNestedModules keeps the formatters of dir's module out of the
// modules beneath it that the Go lanes enter on their own: a command that is
// a module (cmd/<name>/go.mod) and a test module (internal/<name>/go.mod),
// the list go_modules_init builds in .limen/just/lib.just. golangci-lint's
// linters load packages and stop at a nested go.mod; its formatters walk the
// directories and do not, so a file of such a module would be formatted
// twice, under this module's configuration and under its own, and the two
// need not agree: gci's localmodule section is the module the configuration
// is rendered for.
func excludeNestedModules(base *baseline, dir string) error {
	var nested []string

	for _, pattern := range []string{"cmd/*/" + goModFile, "internal/*/" + goModFile} {
		// The pattern is a constant: Glob fails on a malformed one alone.
		found, _ := filepath.Glob(filepath.Join(dir, filepath.FromSlash(pattern)))
		for _, mod := range found {
			rel, err := filepath.Rel(dir, filepath.Dir(mod))
			if err != nil {
				return fmt.Errorf("%w: %w", ErrModule, err)
			}

			nested = append(nested, "^"+regexp.QuoteMeta(filepath.ToSlash(rel))+"/")
		}
	}

	if len(nested) == 0 {
		return nil
	}

	slices.Sort(nested)

	path := keyGolangci + keyJoin + keyFormatters

	formatters, err := section(base.golangci, keyFormatters, ErrBaseline)
	if err != nil {
		return err
	}

	exclusions, err := section(formatters, keyExclusions, ErrBaseline)
	if err != nil {
		return err
	}

	current, err := list(exclusions[keyPaths], path+keyJoin+keyExclusions+keyJoin+keyPaths)
	if err != nil {
		return err
	}

	exclusions[keyPaths] = append(current, anyList(nested)...)
	formatters[keyExclusions] = exclusions
	base.golangci[keyFormatters] = formatters

	return nil
}
