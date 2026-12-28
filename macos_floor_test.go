package limen_test

import (
	"debug/macho"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.farcloser.world/xos"
)

// loadBuildVersion is LC_BUILD_VERSION, the load command in which a Mach-O
// file says the oldest system it runs on; debug/macho has no name for it.
const loadBuildVersion = 0x32

// The floor of build-go.just, and one below it that the tests build for
// first: as LC_BUILD_VERSION holds a version (the major in the high half,
// then a byte for the minor and one for the patch), and as the C compiler
// says it of the system an object was compiled for.
const (
	macOSFloor     = 15 << 16
	macOSFloorC    = "150000"
	macOSBelow     = "14.0"
	macOSBelowLoad = 14 << 16
	macOSBelowC    = "140000"
)

// floorPure is a program Go links by itself.
const floorPure = "package main\n\nvar version = \"dev\"\n\nfunc main() { println(version) }\n"

// floorCgo is a program that calls into C, which hands the link to the C
// compiler, and prints the system its C was compiled for.
const floorCgo = `package main

/*
int built_for(void) { return __ENVIRONMENT_MAC_OS_X_VERSION_MIN_REQUIRED__; }
*/
import "C"

import "fmt"

var version = "dev"

func main() { fmt.Println(C.built_for()) }
`

// minOS returns the oldest macOS the Mach-O file at path says it runs on.
func minOS(t *testing.T, path string) uint32 {
	t.Helper()

	file, err := macho.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() {
		if err := file.Close(); err != nil {
			t.Error(err)
		}
	}()

	for _, load := range file.Loads {
		raw := load.Raw()

		// cmd, cmdsize, platform, minos: four bytes each.
		const need = 16
		if len(raw) >= need && file.ByteOrder.Uint32(raw) == loadBuildVersion {
			return file.ByteOrder.Uint32(raw[12:])
		}
	}

	t.Fatalf("%s holds no LC_BUILD_VERSION", path)

	return 0
}

// builtFor runs the floorCgo binary at path and returns what it prints.
func builtFor(t *testing.T, path string) string {
	t.Helper()

	out, err := command(t, filepath.Dir(path), nil, path).Output()
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}

	return strings.TrimSpace(string(out))
}

// floorFiles writes the files of a scratch module into repo.
func floorFiles(t *testing.T, repo string, files map[string]string) {
	t.Helper()

	for name, content := range files {
		path := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := xos.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestBuildNamesTheMacOSFloor: a darwin binary of the build recipes says the
// floor is the oldest macOS it runs on, whichever linker wrote it, and its C
// was compiled for the floor. The cgo binary is built for an older system
// first, which a project asks for by name: the build cache then holds every
// object of that build, and a floor the go command does not key its cache on
// would link them as they are under a header that says 15.
func TestBuildNamesTheMacOSFloor(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("the floor is a darwin binary's")
	}

	scratch := func(t *testing.T, source string) string {
		t.Helper()

		repo := t.TempDir()

		if err := xos.CopyFS(
			filepath.Join(repo, ".limen", "just"),
			xos.DirFS(filepath.Join(".limen", "just")),
		); err != nil {
			t.Fatal(err)
		}

		floorFiles(t, repo, map[string]string{
			".justfile":         "import '.limen/just/main.just'\n",
			"go.mod":            "module floor.invalid\n\ngo 1.27.0\n",
			"cmd/floor/main.go": source,
		})

		return repo
	}

	t.Run("linked by go", func(t *testing.T) {
		t.Parallel()

		repo := scratch(t, floorPure)
		run(t, repo, []string{"CGO_ENABLED=0"}, "just", "do", "build", "go", "release")

		if got := minOS(t, filepath.Join(repo, ".build", "floor")); got != macOSFloor {
			t.Errorf("the binary runs on macOS %d.%d and later, want 15.0", got>>16, got>>8&0xff)
		}
	})

	for _, recipe := range []struct{ name, suffix string }{
		{name: "release"},
		{name: "debug", suffix: "-debug"},
		{name: "race", suffix: "-race"},
	} {
		t.Run(recipe.name+" with C", func(t *testing.T) {
			t.Parallel()

			repo := scratch(t, floorCgo)
			binary := filepath.Join(repo, ".build", "floor"+recipe.suffix)

			run(
				t,
				repo,
				[]string{"CGO_ENABLED=1", "BUILD_GO_MACOS=" + macOSBelow},
				"just",
				"do",
				"build",
				"go",
				recipe.name,
			)

			if got, c := minOS(t, binary), builtFor(t, binary); got != macOSBelowLoad || c != macOSBelowC {
				t.Fatalf("asked for %s, the binary says %d.%d and its C %s", macOSBelow, got>>16, got>>8&0xff, c)
			}

			run(t, repo, []string{"CGO_ENABLED=1"}, "just", "do", "build", "go", recipe.name)

			if got := minOS(t, binary); got != macOSFloor {
				t.Errorf("the binary runs on macOS %d.%d and later, want 15.0", got>>16, got>>8&0xff)
			}

			if c := builtFor(t, binary); c != macOSFloorC {
				t.Errorf("the binary's C was compiled for %s, want %s", c, macOSFloorC)
			}
		})
	}
}

// releaseGoCgo is a goreleaser configuration that builds one cgo binary for
// this machine and nothing else, with -trimpath as a release has it: the
// flag under which the go command takes a C object from its cache whatever
// the environment it was compiled in.
const releaseGoCgo = `version: 2
project_name: floor
dist: .build/release
builds:
  - main: .
    binary: floor
    env:
      - CGO_ENABLED=1
    flags:
      - -trimpath
    goos:
      - darwin
    goarch:
      - ` + runtime.GOARCH + `
archives: []
checksum:
  disable: true
release:
  disable: true
changelog:
  disable: true
`

// TestReleaseNamesTheMacOSFloor: a darwin binary that calls into C, built by
// goreleaser through the release recipe, says the floor and has its C
// compiled for it, with nothing about it in the repository's own
// configuration; built for an older system first, as in the test above.
func TestReleaseNamesTheMacOSFloor(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("the floor is a darwin binary's")
	}

	repo := releaseTree(t)

	floorFiles(t, repo, map[string]string{
		".release-go.yaml": releaseGoCgo,
		"go.mod":           "module floor.invalid\n\ngo 1.27.0\n",
		"main.go":          floorCgo,
	})

	run(t, repo, nil, "git", "add", "-A")
	run(t, repo, nil, "git", "commit", "-q", "-m", "a cgo binary")

	built := func() string {
		t.Helper()

		found, err := filepath.Glob(filepath.Join(repo, ".build", "release", "*", "floor"))
		if err != nil {
			t.Fatal(err)
		}

		if len(found) != 1 {
			t.Fatalf("the release built %d binaries named floor, want 1: %v", len(found), found)
		}

		return found[0]
	}

	run(t, repo, []string{"BUILD_GO_MACOS=" + macOSBelow}, "just", "do", "release", "--local", "--dry-run")

	if got, c := minOS(t, built()), builtFor(t, built()); got != macOSBelowLoad || c != macOSBelowC {
		t.Fatalf("asked for %s, the binary says %d.%d and its C %s", macOSBelow, got>>16, got>>8&0xff, c)
	}

	run(t, repo, nil, "just", "do", "release", "--local", "--dry-run")

	if got := minOS(t, built()); got != macOSFloor {
		t.Errorf("the binary runs on macOS %d.%d and later, want 15.0", got>>16, got>>8&0xff)
	}

	if c := builtFor(t, built()); c != macOSFloorC {
		t.Errorf("the binary's C was compiled for %s, want %s", c, macOSFloorC)
	}
}
