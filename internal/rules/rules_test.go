package rules_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/farcloser/limen"
	"github.com/farcloser/limen/internal/rules"
)

const mitText = `Permission is hereby granted, free of charge, to any person.
THE SOFTWARE IS PROVIDED "AS IS".`

// writeRepo creates a temp directory seeded with the given files (name ->
// content) and a .git directory, so it satisfies the git rule. Tests that want
// a non-repo use t.TempDir() directly.
func writeRepo(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatalf("seeding .git: %v", err)
	}

	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("seeding %s: %v", name, err)
		}

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("seeding %s: %v", name, err)
		}
	}

	return dir
}

// compliantFiles returns the file set of a fully compliant repository, which
// individual tests can mutate to exercise a single failing rule.
func compliantFiles() map[string]string {
	files := map[string]string{
		"README.md":        "# Thing",
		".repository.yaml": "description: \"A thing\"\ntopics: []\n",
		"LICENSE":          mitText,
		".editorconfig":    rules.CanonicalEditorconfig,
		".gitignore":       "*.log\n" + requiredGitignore, // the project's own, plus the required patterns
		".gitattributes":   rules.CanonicalGitattributes,
		"AGENTS.md":        rules.CanonicalAgents,
		"CLAUDE.md":        limen.CanonicalClaudeSeed,
		".justfile":        rules.CanonicalJustfileImport + "\n\nsecurity: do::security::default\n",
		// The project's own manifest and its lock, which only hermetic writes.
		".hermetic/hermetic.toml": limen.CanonicalProjectTools,
		".hermetic/hermetic.lock": "schema = 1\n",
		// Every repository declares the Go-built tools the recipes run (the
		// gotools rule); without a root go.mod, the everywhere set is enough.
		".limen/tools/go.mod": goModToolsEverywhere,
		// The canonical tool set, its lock and the lychee config are content-pinned exactly.
		".limen/hermetic.toml": limen.CanonicalTools,
		".limen/hermetic.lock": limen.CanonicalToolsLock,
		".limen/lychee.toml":   rules.CanonicalLychee,
		// The workflows are YAML, so the conditional yamlfmt rule fires; satisfy it
		// with the canonical baseline. The shellcheck config is unconditional.
		".limen/.yamlfmt":      rules.CanonicalYamlfmt,
		".limen/.shellcheckrc": rules.CanonicalShellcheckrc,
		// The .github surface: the content-pinned actions and release notes,
		// the thin callers at a release's commit (a consumer's form), the
		// seeded ci.yaml with its call at that commit.
		".github/actions/setup-hermetic/action.yaml":      limen.CanonicalActionSetupHermetic,
		".github/actions/windows-cache-image/action.yaml": limen.CanonicalActionWindowsCacheImage,
		".github/actions/cache/action.yaml":               limen.CanonicalActionCache,
		".github/release.yml":                             limen.CanonicalReleaseNotes,
		// The shared Renovate configuration, content-pinned, and the seed
		// extending it by the repository's name — what `limen fix` leaves
		// behind (the renovate rule).
		".limen/renovate.json": limen.CanonicalRenovatePreset,
		"renovate.json":        rules.CanonicalRenovateFor(testRepository),
	}
	// Every shared just module (.limen/*.just) must be present.
	for _, m := range limen.JustModules() {
		files[m.Path] = m.Content
	}

	maps.Copy(files, rules.CanonicalCallersFor(testRepository, testRevision, testVersion))

	return files
}

func findingByRule(findings []rules.Finding, rule string) rules.Finding {
	for _, f := range findings {
		if f.Rule == rule {
			return f
		}
	}

	return rules.Finding{Rule: rule, Status: rules.StatusFail, Message: "rule not evaluated"}
}

func TestCheckCompliantRepo(t *testing.T) {
	t.Parallel()

	dir := writeRepo(t, compliantFiles())

	findings := rules.Check(dir, rules.DefaultPolicy())
	if !rules.AllOK(findings) {
		for _, f := range findings {
			if !f.OK() {
				t.Errorf("unexpected failure: %s -> %s", f.Rule, f.Message)
			}
		}
	}

	if got := findingByRule(findings, "license").Message; got != "license MIT" {
		t.Errorf("license message = %q, want %q", got, "license MIT")
	}
}

func TestCheckMissingEverything(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	findings := rules.Check(dir, rules.DefaultPolicy())
	if rules.AllOK(findings) {
		t.Fatal("expected failures for an empty repo")
	}

	for _, rule := range []string{
		"git", "readme", "license", "editorconfig", "gitignore", "gitattributes", "agents", "justfile", "tools", "lychee",
	} {
		if findingByRule(findings, rule).OK() {
			t.Errorf("rule %s unexpectedly passed", rule)
		}
	}
}

func TestCheckDisallowedLicense(t *testing.T) {
	t.Parallel()

	dir := writeRepo(t, map[string]string{
		"README.md":     "# Thing",
		"LICENSE":       "GNU GENERAL PUBLIC LICENSE Version 3",
		".editorconfig": rules.CanonicalEditorconfig,
		".gitignore":    "*.log",
	})

	f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "license")
	if f.OK() {
		t.Fatal("expected GPL LICENSE to fail")
	}
}

// TestCheckInheritedBSD3License: a fork of a BSD-licensed upstream keeps the
// upstream's LICENSE — here with the personalized clause 3 older projects
// carry — and the check must pass it. Bootstrap still refuses to create one;
// that side of the asymmetry is pinned in the license package's tests.
func TestCheckInheritedBSD3License(t *testing.T) {
	t.Parallel()

	dir := writeRepo(t, map[string]string{
		"README.md": "# Thing",
		"LICENSE": `Copyright (c) 2014-2022  Ulrich Kunitz
All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

* Redistributions of source code must retain the above copyright notice.

* My name, Ulrich Kunitz, may not be used to endorse or promote products
  derived from this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS".`,
		".editorconfig": rules.CanonicalEditorconfig,
		".gitignore":    "*.log",
	})

	f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "license")
	if !f.OK() {
		t.Fatalf("inherited BSD-3-Clause LICENSE failed: %s", f.Message)
	}

	if f.Message != "license BSD-3-Clause" {
		t.Errorf("license message = %q, want %q", f.Message, "license BSD-3-Clause")
	}
}

// TestCheckInheritedUnlicense: a fork of an upstream that dedicated its work
// to the public domain keeps the Unlicense, and the check must pass it; the
// policy, not only the recognizer, has to list it. Bootstrap still refuses to
// create one, pinned in the license package's tests.
func TestCheckInheritedUnlicense(t *testing.T) {
	t.Parallel()

	dir := writeRepo(t, map[string]string{
		"README.md": "# Thing",
		"LICENSE": `This is free and unencumbered software released into the public domain.

Anyone is free to copy, modify, publish, use, compile, sell, or
distribute this software, either in source code form or as a compiled
binary, for any purpose, commercial or non-commercial, and by any
means.

In jurisdictions that recognize copyright laws, the author or authors
of this software dedicate any and all copyright interest in the
software to the public domain.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND.

For more information, please refer to <https://unlicense.org/>`,
		".editorconfig": rules.CanonicalEditorconfig,
		".gitignore":    "*.log",
	})

	f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "license")
	if !f.OK() {
		t.Fatalf("inherited Unlicense LICENSE failed: %s", f.Message)
	}
}

func TestCheckReadmeVariantAccepted(t *testing.T) {
	t.Parallel()

	dir := writeRepo(t, map[string]string{
		"README":        "plain readme",
		"LICENSE":       mitText,
		".editorconfig": rules.CanonicalEditorconfig,
		".gitignore":    "*.log",
	})

	f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "readme")
	if !f.OK() {
		t.Errorf("plain README should be accepted, got: %s", f.Message)
	}

	if f.Path != "README" {
		t.Errorf("path = %q, want README", f.Path)
	}
}

// TestCheckReadmeAndLicenseCaseInsensitive: readme.md and license.md are the
// canonical files under another spelling, found by their on-disk name. The
// exact lookup used to miss them on a case-sensitive filesystem, and the fixer
// then planted a second README beside the real one.
func TestCheckReadmeAndLicenseCaseInsensitive(t *testing.T) {
	t.Parallel()

	dir := writeRepo(t, map[string]string{
		"readme.md":     "# lower case",
		"license.md":    mitText,
		".editorconfig": rules.CanonicalEditorconfig,
		".gitignore":    "*.log",
	})

	findings := rules.Check(dir, rules.DefaultPolicy())

	readme := findingByRule(findings, "readme")
	if !readme.OK() {
		t.Errorf("readme.md should be accepted, got: %s", readme.Message)
	}

	if readme.Path != "readme.md" {
		t.Errorf("readme path = %q, want readme.md", readme.Path)
	}

	if !strings.Contains(readme.Message, "README.md is the canonical name") {
		t.Errorf("readme message should name the canonical spelling, got: %s", readme.Message)
	}

	lic := findingByRule(findings, "license")
	if !lic.OK() {
		t.Errorf("license.md should be accepted, got: %s", lic.Message)
	}

	if lic.Path != "license.md" {
		t.Errorf("license path = %q, want license.md", lic.Path)
	}

	if lic.Message != "license MIT" {
		t.Errorf("license message = %q, want %q", lic.Message, "license MIT")
	}
}

func TestEditorconfigMustMatchExactly(t *testing.T) {
	t.Parallel()

	// The exact canonical passes.
	if f := findingByRule(rules.Check(writeRepo(t, compliantFiles()), rules.DefaultPolicy()), "editorconfig"); !f.OK() {
		t.Errorf("the exact canonical .editorconfig should pass: %s", f.Message)
	}

	// It is content-pinned: even the canonical plus an extra section fails.
	extra := compliantFiles()

	extra[".editorconfig"] = rules.CanonicalEditorconfig + "\n[*.lua]\nindent_size = 2\n"
	if f := findingByRule(rules.Check(writeRepo(t, extra), rules.DefaultPolicy()), "editorconfig"); f.OK() {
		t.Error("canonical + an extra section should fail (content-pinned, no extras)")
	}

	// A changed value fails.
	changed := compliantFiles()

	changed[".editorconfig"] = strings.Replace(rules.CanonicalEditorconfig, "indent_size = 2", "indent_size = 4", 1)
	if f := findingByRule(rules.Check(writeRepo(t, changed), rules.DefaultPolicy()), "editorconfig"); f.OK() {
		t.Error("a changed indent_size should fail")
	}

	// A missing section (truncated canonical) fails.
	partial := compliantFiles()

	cut := strings.Index(rules.CanonicalEditorconfig, "[*.md]")
	if cut < 0 {
		t.Fatal("canonical .editorconfig no longer contains a [*.md] section — update this test")
	}

	partial[".editorconfig"] = rules.CanonicalEditorconfig[:cut]
	if f := findingByRule(rules.Check(writeRepo(t, partial), rules.DefaultPolicy()), "editorconfig"); f.OK() {
		t.Error("a truncated .editorconfig should fail")
	}
}

func TestAgentsPinnedAndClaudeSeeded(t *testing.T) {
	t.Parallel()

	if f := findingByRule(rules.Check(writeRepo(t, compliantFiles()), rules.DefaultPolicy()), "agents"); !f.OK() {
		t.Errorf("the canonical AGENTS.md plus a CLAUDE.md should pass: %s", f.Message)
	}

	missing := compliantFiles()
	delete(missing, "AGENTS.md")

	if f := findingByRule(rules.Check(writeRepo(t, missing), rules.DefaultPolicy()), "agents"); f.OK() {
		t.Error("a missing AGENTS.md should fail")
	}

	drifted := compliantFiles()
	drifted["AGENTS.md"] = rules.CanonicalAgents + "\n- my own rule\n"

	if f := findingByRule(rules.Check(writeRepo(t, drifted), rules.DefaultPolicy()), "agents"); f.OK() {
		t.Error("a drifted AGENTS.md should fail (content-pinned)")
	}

	noClaude := compliantFiles()
	delete(noClaude, "CLAUDE.md")

	if f := findingByRule(rules.Check(writeRepo(t, noClaude), rules.DefaultPolicy()), "agents"); f.OK() {
		t.Error("a missing CLAUDE.md should fail (the import is what makes AGENTS.md load)")
	}

	// CLAUDE.md is the project's own after the seed: any content passes.
	own := compliantFiles()
	own["CLAUDE.md"] = "@AGENTS.md\n\n## This repository\n\n- something specific\n"

	if f := findingByRule(rules.Check(writeRepo(t, own), rules.DefaultPolicy()), "agents"); !f.OK() {
		t.Errorf("a project-owned CLAUDE.md should pass: %s", f.Message)
	}
}

func TestGitattributesMustMatchExactly(t *testing.T) {
	t.Parallel()

	// The exact canonical passes.
	canonical := findingByRule(rules.Check(writeRepo(t, compliantFiles()), rules.DefaultPolicy()), "gitattributes")
	if !canonical.OK() {
		t.Errorf("the exact canonical .gitattributes should pass: %s", canonical.Message)
	}

	// Missing fails.
	missing := compliantFiles()
	delete(missing, ".gitattributes")

	if f := findingByRule(rules.Check(writeRepo(t, missing), rules.DefaultPolicy()), "gitattributes"); f.OK() {
		t.Error("a missing .gitattributes should fail")
	}

	// Any drift fails: the file is content-pinned, extras included — an extra
	// attribute line would reintroduce the line-ending magic the pin removes.
	extra := compliantFiles()
	extra[".gitattributes"] = rules.CanonicalGitattributes + "\n*.md text\n"

	if f := findingByRule(rules.Check(writeRepo(t, extra), rules.DefaultPolicy()), "gitattributes"); f.OK() {
		t.Error("a drifted .gitattributes should fail (content-pinned)")
	}
}

func TestLycheeMustMatchExactly(t *testing.T) {
	t.Parallel()

	// The exact canonical passes.
	if f := findingByRule(rules.Check(writeRepo(t, compliantFiles()), rules.DefaultPolicy()), "lychee"); !f.OK() {
		t.Errorf("the exact canonical .limen/lychee.toml should pass: %s", f.Message)
	}

	// The rule is unconditional: a repo without the file fails.
	missing := compliantFiles()
	delete(missing, ".limen/lychee.toml")

	if f := findingByRule(rules.Check(writeRepo(t, missing), rules.DefaultPolicy()), "lychee"); f.OK() {
		t.Error("a missing .limen/lychee.toml should fail")
	}

	// It is content-pinned: even the canonical plus an extra setting fails — a
	// project's own exclusions belong in a root .lint-links.toml.
	extra := compliantFiles()

	extra[".limen/lychee.toml"] = rules.CanonicalLychee + "\ncache = true\n"
	if f := findingByRule(rules.Check(writeRepo(t, extra), rules.DefaultPolicy()), "lychee"); f.OK() {
		t.Error("canonical + an extra setting should fail (content-pinned, no extras)")
	}

	// A root .lint-links.toml is the project's own: its presence changes nothing.
	own := compliantFiles()

	own[".lint-links.toml"] = "exclude = ['https://example\\.internal/']\n"
	if f := findingByRule(rules.Check(writeRepo(t, own), rules.DefaultPolicy()), "lychee"); !f.OK() {
		t.Errorf("a project's own root .lint-links.toml should not affect the rule: %s", f.Message)
	}
}

func TestCheckGitRepoRequired(t *testing.T) {
	t.Parallel()

	// A directory with all files but no .git fails the git rule.
	dir := t.TempDir()
	for name, content := range compliantFiles() {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "git"); f.OK() {
		t.Error("a non-git directory should fail the git rule")
	}

	// writeRepo seeds .git, so the same files now pass.
	repo := writeRepo(t, compliantFiles())
	if f := findingByRule(rules.Check(repo, rules.DefaultPolicy()), "git"); !f.OK() {
		t.Errorf("a directory with .git should pass: %s", f.Message)
	}
}

func TestGitRepoAcceptsGitFile(t *testing.T) {
	t.Parallel()

	// A worktree/submodule has .git as a file, not a directory.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: ../.git/worktrees/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "git"); !f.OK() {
		t.Errorf("a .git file (worktree) should satisfy the git rule: %s", f.Message)
	}
}

// requiredGitignore carries the required patterns, spelled as a project
// might: anchored or not, with or without the trailing slash.
const requiredGitignore = ".build/\n**/_scratch\n/.claude\n.idea/\n"

func TestGitignoreRequiredPatterns(t *testing.T) {
	t.Parallel()

	// Beyond the required patterns, the file is the project's own: one that
	// shares nothing else with the canonical seed passes.
	files := compliantFiles()
	files[".gitignore"] = "# the project's own\nbin/\n" + requiredGitignore

	f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gitignore")
	if !f.OK() {
		t.Errorf("a .gitignore with the required patterns should pass, got: %s", f.Message)
	}

	// A missing pattern fails, named; a comment or a negation does not count.
	files[".gitignore"] = "# /.build\n!/_scratch\n.claude\n.idea\n"

	f = findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gitignore")
	if f.OK() || !strings.Contains(f.Message, "/.build, /_scratch") {
		t.Errorf("missing /.build and /_scratch should fail naming both, got: %+v", f)
	}

	// The last matching line wins, as in git: a later negation cancels a
	// required pattern, and a pattern after the negation restores it.
	files[".gitignore"] = requiredGitignore + "!.build\n"

	f = findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gitignore")
	if f.OK() || !strings.Contains(f.Message, "/.build") {
		t.Errorf("/.build negated after it should fail naming it, got: %+v", f)
	}

	files[".gitignore"] = "!/.build/\n" + requiredGitignore

	f = findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gitignore")
	if !f.OK() {
		t.Errorf("/.build ignored again after its negation should pass, got: %s", f.Message)
	}
}

func TestGitignoreAbsentFails(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	delete(files, ".gitignore")

	f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gitignore")
	if f.OK() {
		t.Error("a repository with no .gitignore should fail")
	}
}

func TestJustfileRequiresImport(t *testing.T) {
	t.Parallel()

	// A Justfile without the shared-baseline import fails.
	files := compliantFiles()
	files[".justfile"] = "info:\n\t@echo hand-rolled\n"

	f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "justfile")
	if f.OK() {
		t.Fatal("a Justfile without the shared-baseline import should fail")
	}

	// The import plus any amount of the project's own content passes: the
	// root Justfile is the project's own.
	files = compliantFiles()

	files[".justfile"] = "# mine\n" + rules.CanonicalJustfileImport + "\n\nstray:\n\t@echo x\n\nsecurity: stray\n"
	if f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "justfile"); !f.OK() {
		t.Errorf("a Justfile with the import and its own recipes should pass: %s", f.Message)
	}
}

func TestJustfileRequiresSharedModules(t *testing.T) {
	t.Parallel()

	mods := limen.JustModules()
	if len(mods) == 0 {
		t.Skip("no shared just modules to exercise")
	}

	first := mods[0]

	// A missing shared module fails, naming it.
	files := compliantFiles()
	delete(files, first.Path)

	f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "justfile")
	if f.OK() {
		t.Fatalf("a missing %s should fail", first.Path)
	}

	if !strings.Contains(f.Message, first.Path) {
		t.Errorf("message did not name the missing module: %s", f.Message)
	}

	// A shared module that drifts from the baseline fails.
	files = compliantFiles()

	files[first.Path] = first.Content + "\nextra:\n\t@echo x\n"
	if f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "justfile"); f.OK() {
		t.Errorf("a drifted %s should fail: %s", first.Path, f.Message)
	}
}

func TestJustfileOwnRecipesNotJudged(t *testing.T) {
	t.Parallel()

	// Whatever the project puts around the import line is its own business.
	files := compliantFiles()
	files[".justfile"] = rules.CanonicalJustfileImport + "\n\nwhatever:\n\t@echo project-specific\n\nsecurity *args: whatever\n"

	if f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "justfile"); !f.OK() {
		t.Errorf("project recipes in the root Justfile must not be judged: %s", f.Message)
	}
}

// TestJustfileRequiresSecurityRecipe: the canonical security workflow runs
// `just security`, so a Justfile without that recipe fails, and an assignment
// named security does not count.
func TestJustfileRequiresSecurityRecipe(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	files[".justfile"] = rules.CanonicalJustfileImport + "\n\nsecurity := \"x\"\n"

	f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "justfile")
	if f.OK() || !strings.Contains(f.Message, "security") {
		t.Fatalf("a Justfile without a security recipe should fail naming it: %v %s", f.OK(), f.Message)
	}
}

func TestYamlfmtConditional(t *testing.T) {
	t.Parallel()

	// No YAML anywhere: the yamlfmt rule produces no finding.
	noYAML := compliantFiles()
	for _, y := range []string{
		".github/workflows/relock.yaml", ".github/actions/setup-hermetic/action.yaml", ".github/workflows/ci.yaml",
		".github/actions/windows-cache-image/action.yaml",
		".github/actions/cache/action.yaml",
		".github/workflows/limen-verify.yaml",
		".github/workflows/security.yaml",
		".github/workflows/caches.yaml",
		".github/release.yml",
		".repository.yaml",
	} {
		delete(noYAML, y) // remove every *.yaml/*.yml in the set
	}

	if findingByRule(
		rules.Check(writeRepo(t, noYAML), rules.DefaultPolicy()),
		"yamlfmt",
	).Message != "rule not evaluated" {
		t.Error("yamlfmt rule should not appear when there is no YAML")
	}

	// A YAML file without .limen/.yamlfmt fails.
	noConfig := compliantFiles()
	delete(noConfig, ".limen/.yamlfmt")

	if f := findingByRule(rules.Check(writeRepo(t, noConfig), rules.DefaultPolicy()), "yamlfmt"); f.OK() {
		t.Errorf("YAML present without .limen/.yamlfmt should fail, got: %s", f.Message)
	}

	// A .limen/.yamlfmt that differs from the canonical fails.
	wrong := compliantFiles()

	wrong[".limen/.yamlfmt"] = "formatter:\n  type: basic\n"
	if f := findingByRule(rules.Check(writeRepo(t, wrong), rules.DefaultPolicy()), "yamlfmt"); f.OK() {
		t.Errorf("a .limen/.yamlfmt that differs from the canonical should fail, got: %s", f.Message)
	}

	// It is content-pinned: even the canonical plus an extra directive fails.
	extra := compliantFiles()

	extra[".limen/.yamlfmt"] = rules.CanonicalYamlfmt + "\nline_ending: lf\n"
	if f := findingByRule(rules.Check(writeRepo(t, extra), rules.DefaultPolicy()), "yamlfmt"); f.OK() {
		t.Error("a .limen/.yamlfmt with an extra directive should fail (content-pinned, no extras)")
	}

	// The exact canonical passes.
	exact := compliantFiles() // compliantFiles seeds the canonical .limen/.yamlfmt
	if f := findingByRule(rules.Check(writeRepo(t, exact), rules.DefaultPolicy()), "yamlfmt"); !f.OK() {
		t.Errorf("the exact canonical .limen/.yamlfmt should pass: %s", f.Message)
	}
}

func TestShellcheckContentPinned(t *testing.T) {
	t.Parallel()

	// The rule is unconditional: a repository with no shell at all still needs
	// the config, because `lint shell` passes --rcfile unconditionally and warns
	// when it cannot read it.
	files := compliantFiles()
	delete(files, ".limen/.shellcheckrc")

	if f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "shellcheck"); f.OK() {
		t.Errorf("a missing .limen/.shellcheckrc must fail even with no shell, got: %s", f.Message)
	}

	// Shell present and still missing: same failure.
	files["build.sh"] = "#!/bin/sh\necho hi\n"
	if f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "shellcheck"); f.OK() {
		t.Errorf("shell present without .limen/.shellcheckrc should fail, got: %s", f.Message)
	}

	// A .limen/.shellcheckrc that differs from the canonical fails.
	files[".limen/.shellcheckrc"] = "disable=SC2034\n"
	if f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "shellcheck"); f.OK() {
		t.Errorf("a .limen/.shellcheckrc that differs from the canonical should fail, got: %s", f.Message)
	}

	// It is content-pinned: even the canonical plus an extra directive fails.
	files[".limen/.shellcheckrc"] = rules.CanonicalShellcheckrc + "\ndisable=SC2034\n"
	if f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "shellcheck"); f.OK() {
		t.Error("a .limen/.shellcheckrc with an extra directive should fail (content-pinned, no extras)")
	}

	// The exact canonical passes.
	files[".limen/.shellcheckrc"] = rules.CanonicalShellcheckrc
	if f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "shellcheck"); !f.OK() {
		t.Errorf("the exact canonical .limen/.shellcheckrc should pass: %s", f.Message)
	}
}

// The source walk must not look inside .git: a repository's object store and
// hooks samples are not the project's content. Exercised through the yamlfmt
// rule, the remaining conditional one (shellcheck became unconditional, so it
// no longer walks the tree at all).
func TestSourceWalkIgnoresGit(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	for name := range files {
		if strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml") {
			delete(files, name)
		}
	}

	delete(files, ".limen/.yamlfmt")

	// The only YAML lives under .git: the rule must not fire.
	dir := writeRepo(t, files)
	if err := os.WriteFile(filepath.Join(dir, ".git", "config.yaml"), []byte("a: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if findingByRule(rules.Check(dir, rules.DefaultPolicy()), "yamlfmt").Message != "rule not evaluated" {
		t.Error("YAML under .git must not trigger the yamlfmt rule")
	}
}

func TestDirectoryNamedLikeFileIsNotAccepted(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "LICENSE"), 0o700); err != nil {
		t.Fatal(err)
	}

	f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "license")
	if f.OK() {
		t.Error("a directory named LICENSE should not satisfy the license rule")
	}
}

func TestWorkflowsRule(t *testing.T) {
	t.Parallel()

	// The compliant set passes (pinned pieces canonical, seeded pieces present).
	if f := findingByRule(rules.Check(writeRepo(t, compliantFiles()), rules.DefaultPolicy()), "workflows"); !f.OK() {
		t.Errorf("compliant workflows should pass, got: %s", f.Message)
	}

	// A drifted pinned piece fails — the write-capable workflow is machinery.
	drifted := compliantFiles()
	drifted[".github/workflows/relock.yaml"] += "  stray:\n    runs-on: ubuntu-24.04\n"

	if f := findingByRule(rules.Check(writeRepo(t, drifted), rules.DefaultPolicy()), "workflows"); f.OK() {
		t.Error("a drifted relock workflow should fail (content-pinned)")
	}

	// The security workflow is pinned too: a project's scans live in its recipe.
	driftedSecurity := compliantFiles()
	driftedSecurity[".github/workflows/security.yaml"] += "  stray:\n    runs-on: ubuntu-24.04\n"

	if f := findingByRule(rules.Check(writeRepo(t, driftedSecurity), rules.DefaultPolicy()), "workflows"); f.OK() {
		t.Error("a drifted security workflow should fail (content-pinned)")
	}

	// Seeded pieces are presence-only: any content satisfies the rule.
	custom := compliantFiles()
	custom[".github/workflows/ci.yaml"] = "name: my-own-ci\n"
	custom["renovate.json"] = "{}\n"

	if f := findingByRule(rules.Check(writeRepo(t, custom), rules.DefaultPolicy()), "workflows"); !f.OK() {
		t.Errorf("customized seeded files should pass, got: %s", f.Message)
	}

	// A missing seeded piece fails.
	missing := compliantFiles()
	delete(missing, ".github/workflows/ci.yaml")

	if f := findingByRule(rules.Check(writeRepo(t, missing), rules.DefaultPolicy()), "workflows"); f.OK() {
		t.Error("a missing CI workflow should fail")
	}

	noSecurity := compliantFiles()
	delete(noSecurity, ".github/workflows/security.yaml")

	if f := findingByRule(rules.Check(writeRepo(t, noSecurity), rules.DefaultPolicy()), "workflows"); f.OK() {
		t.Error("a missing security workflow should fail")
	}

	// The release workflow is required exactly when goreleaser config exists.
	releasing := compliantFiles()
	releasing[".release-go.yaml"] = releaseGoHeader + "\nversion: 2\n\n" + releaseSections
	releasing[".github/release.yml"] = limen.CanonicalReleaseNotes

	if f := findingByRule(rules.Check(writeRepo(t, releasing), rules.DefaultPolicy()), "workflows"); f.OK() {
		t.Error(".release-go.yaml without a release workflow should fail")
	}

	releasing[".github/workflows/release.yaml"] = limen.CanonicalWorkflowRelease
	if f := findingByRule(rules.Check(writeRepo(t, releasing), rules.DefaultPolicy()), "workflows"); !f.OK() {
		t.Errorf("goreleaser with a release workflow should pass, got: %s", f.Message)
	}
}

// releaseGoHeader is the schema pointer .release-go.yaml opens with.
const releaseGoHeader = "# yaml-language-server: $schema=https://goreleaser.com/static/schema.json"

// testRevision and testVersion stand for the release the fixtures' workflow
// callers reference.
const (
	testRevision = "0123456789abcdef0123456789abcdef01234567"
	testVersion  = "v9.9.9"
)

// changelogSection, sbomsSection and signsSection are the three sections limen
// holds .release-go.yaml to; a compliant fixture carries all three.
const (
	changelogSection = "changelog:\n  use: github-native\n"
	sbomsSection     = "sboms:\n" +
		"  - artifacts: archive\n" +
		"    env:\n" +
		"      - SYFT_FILE_METADATA_CATALOGER_ENABLED=true\n" +
		"      - SYFT_CHECK_FOR_APP_UPDATE=false\n"
	signsSection = "signs:\n" +
		"  - cmd: just\n" +
		"    artifacts: checksum\n" +
		"    signature: \"${artifact}.sigstore.json\"\n" +
		"    args:\n" +
		"      - do\n" +
		"      - release-sign\n" +
		"      - \"${artifact}\"\n" +
		"      - \"${signature}\"\n"
	releaseSections = changelogSection + "\n" + sbomsSection + "\n" + signsSection
)

// releasingWith returns compliant files with a .release-go.yaml whose content
// is the canonical signs section and then releaseGo, for the tests of the
// other two sections.
func releasingWith(releaseGo string) map[string]string {
	files := compliantFiles()
	files[".release-go.yaml"] = releaseGoHeader + "\n" + signsSection + "\n" + releaseGo
	files[".github/workflows/release.yaml"] = limen.CanonicalWorkflowRelease

	return files
}

// TestReleaseSBOM: a release configuration that makes archives carries the
// canonical `sboms:` section, comments allowed; fix appends or replaces it
// with the rest of the file intact; `archives: []` needs none.
func TestReleaseSBOM(t *testing.T) {
	t.Parallel()

	for name, passing := range map[string]string{
		"commented":           "version: 2\n\n" + changelogSection + "\nsboms: # per archive\n  - artifacts: archive # syft\n    env:\n      - SYFT_FILE_METADATA_CATALOGER_ENABLED=true\n      - SYFT_CHECK_FOR_APP_UPDATE=false\n",
		"no archives":         "version: 2\n\narchives: []\n\n" + changelogSection,
		"no archives, spaced": "version: 2\n\narchives: [ ]  # nothing shipped\n\n" + changelogSection,
	} {
		if f := findingByRule(
			rules.Check(writeRepo(t, releasingWith(passing)), rules.DefaultPolicy()),
			"workflows",
		); !f.OK() {
			t.Errorf("%s: should pass: %s", name, f.Message)
		}
	}

	// names is the section the check reports first: with both missing, the
	// changelog's, and fix appends both, the changelog's first.
	for name, tc := range map[string]struct{ before, after, names string }{
		"missing": {
			before: "version: 2\n\n" + changelogSection,
			after:  "version: 2\n\n" + changelogSection + "\n" + sbomsSection,
			names:  "sboms",
		},
		"other": {
			before: "version: 2\n\n" + changelogSection + "\nsboms:\n  - artifacts: binary\n\nrelease:\n  draft: true\n",
			after:  "version: 2\n\n" + changelogSection + "\n" + sbomsSection + "\nrelease:\n  draft: true\n",
			names:  "sboms",
		},
		"both missing": {
			before: "version: 2\n",
			after:  "version: 2\n\n" + changelogSection + "\n" + sbomsSection,
			names:  "changelog",
		},
	} {
		dir := writeRepo(t, releasingWith(tc.before))

		if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "workflows"); f.OK() ||
			!strings.Contains(f.Message, tc.names) {
			t.Errorf("%s: should fail naming the %s section: %v %s", name, tc.names, f.OK(), f.Message)
		}

		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy()})

		if data, _ := os.ReadFile(
			filepath.Join(dir, ".release-go.yaml"),
		); string(
			data,
		) != releaseGoHeader+"\n"+signsSection+"\n"+tc.after {
			t.Errorf("%s: after fix: %q", name, data)
		}

		if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "workflows"); !f.OK() {
			t.Errorf("%s: after fix: %s", name, f.Message)
		}
	}
}

// TestReleaseSigns: a release configuration carries the canonical `signs:`
// section, comments allowed; fix appends it, or replaces another one (a key
// lane, a bare cosign call) with the rest of the file intact.
func TestReleaseSigns(t *testing.T) {
	t.Parallel()

	const base = "version: 2\n\n" + changelogSection + "\n" + sbomsSection

	releasing := func(releaseGo string) map[string]string {
		files := compliantFiles()
		files[".release-go.yaml"] = releaseGoHeader + "\n" + releaseGo
		files[".github/workflows/release.yaml"] = limen.CanonicalWorkflowRelease

		return files
	}

	commented := base + "\nsigns: # keyless\n  - cmd: just # retried\n    artifacts: checksum\n" +
		"    signature: \"${artifact}.sigstore.json\"\n    args:\n      # the recipe\n      - do\n" +
		"      - release-sign\n      - \"${artifact}\"\n      - \"${signature}\"\n"
	if f := findingByRule(
		rules.Check(writeRepo(t, releasing(commented)), rules.DefaultPolicy()),
		"workflows",
	); !f.OK() {
		t.Errorf("a canonical section with comments should pass: %s", f.Message)
	}

	for name, tc := range map[string]struct{ before, after string }{
		"missing": {
			before: base,
			after:  base + "\n" + signsSection,
		},
		"bare cosign": {
			before: base + "\nsigns:\n  - cmd: cosign\n    artifacts: checksum\n" +
				"    signature: \"${artifact}.sigstore.json\"\n" +
				"    args: [sign-blob, --yes, --bundle, \"${signature}\", \"${artifact}\"]\n\nrelease:\n  draft: true\n",
			after: base + "\n" + signsSection + "\nrelease:\n  draft: true\n",
		},
		"key lane": {
			before: base + "\nsigns:\n  - cmd: sh\n    artifacts: checksum\n    args:\n      - -c\n" +
				"      - 'cosign sign-blob --yes --key \"${COSIGN_KEY}\" --bundle \"${signature}\" \"${artifact}\"'\n",
			after: base + "\n" + signsSection,
		},
	} {
		dir := writeRepo(t, releasing(tc.before))

		if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "workflows"); f.OK() ||
			!strings.Contains(f.Message, "signs") {
			t.Errorf("%s: should fail naming the signs section: %v %s", name, f.OK(), f.Message)
		}

		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy()})

		if data, _ := os.ReadFile(
			filepath.Join(dir, ".release-go.yaml"),
		); string(
			data,
		) != releaseGoHeader+"\n"+tc.after {
			t.Errorf("%s: after fix: %q", name, data)
		}

		if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "workflows"); !f.OK() {
			t.Errorf("%s: after fix: %s", name, f.Message)
		}
	}
}

// TestReleaseNotes: where a project releases, its .release-go.yaml carries
// the canonical `changelog:` section (comments in it allowed) and its
// .github/release.yml is limen's byte for byte everywhere; fix appends or
// replaces the section with the rest of the file intact, and writes release.yml.
func TestReleaseNotes(t *testing.T) {
	t.Parallel()

	commented := "version: 2\n\nchangelog: # GitHub's\n  # from pull-request titles\n  use: github-native # grouped\n\n" +
		sbomsSection
	if f := findingByRule(
		rules.Check(writeRepo(t, releasingWith(commented)), rules.DefaultPolicy()),
		"workflows",
	); !f.OK() {
		t.Errorf("a canonical section with comments should pass: %s", f.Message)
	}

	for name, tc := range map[string]struct{ before, after string }{
		"missing": {
			before: "version: 2\n\n" + sbomsSection,
			after:  "version: 2\n\n" + sbomsSection + "\n" + changelogSection,
		},
		"other": {
			before: "version: 2\nchangelog:\n  use: git\n  filters:\n    exclude:\n      - '^docs:'\n\nrelease:\n  draft: true\n\n" +
				sbomsSection,
			after: "version: 2\n" + changelogSection + "\nrelease:\n  draft: true\n\n" + sbomsSection,
		},
	} {
		dir := writeRepo(t, releasingWith(tc.before))

		if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "workflows"); f.OK() ||
			!strings.Contains(f.Message, "changelog") {
			t.Errorf("%s: should fail naming the changelog section: %v %s", name, f.OK(), f.Message)
		}

		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy()})

		if data, _ := os.ReadFile(
			filepath.Join(dir, ".release-go.yaml"),
		); string(
			data,
		) != releaseGoHeader+"\n"+signsSection+"\n"+tc.after {
			t.Errorf("%s: after fix: %q", name, data)
		}

		if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "workflows"); !f.OK() {
			t.Errorf("%s: after fix: %s", name, f.Message)
		}
	}

	drifted := releasingWith("version: 2\n\n" + changelogSection + "\n" + sbomsSection)
	drifted[".github/release.yml"] = limen.CanonicalReleaseNotes + "# local edit\n"
	dir := writeRepo(t, drifted)

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "workflows"); f.OK() {
		t.Error("a drifted release.yml should fail (content-pinned)")
	}

	rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy()})

	if data, _ := os.ReadFile(
		filepath.Join(dir, filepath.FromSlash(".github/release.yml")),
	); string(
		data,
	) != limen.CanonicalReleaseNotes {
		t.Error("fix should reset release.yml")
	}

	// Not releasing artifacts: release.yml is still required, since every
	// tag has a release page.
	noNotes := compliantFiles()
	delete(noNotes, ".github/release.yml")

	if f := findingByRule(rules.Check(writeRepo(t, noNotes), rules.DefaultPolicy()), "workflows"); f.OK() {
		t.Error("a repository without release.yml should fail (content-pinned everywhere)")
	}
}

// TestReleaseGoHeader: a goreleaser configuration under a default name
// fails naming .release-go.yaml, as does a .release-go.yaml without its
// schema header; fix renames the first and adds the header to both, content
// intact; with both names present fix leaves them for a hand merge.
func TestReleaseGoHeader(t *testing.T) {
	t.Parallel()

	const body = "version: 2\nproject_name: x\n\n" + releaseSections

	headless := compliantFiles()
	headless[".release-go.yaml"] = body
	headless[".github/workflows/release.yaml"] = limen.CanonicalWorkflowRelease
	dir := writeRepo(t, headless)

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "workflows"); f.OK() {
		t.Error("a .release-go.yaml without the schema header should fail")
	}

	rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy()})

	if data, _ := os.ReadFile(filepath.Join(dir, ".release-go.yaml")); string(data) != releaseGoHeader+"\n"+body {
		t.Errorf("fix should add the header, content intact: %q", data)
	}
}
