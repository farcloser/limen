// Black-box tests of a repository's declaration, read through the exported
// API: what the shape takes, and each thing it refuses, by what it says.

package repository_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.farcloser.world/xos"

	"github.com/farcloser/limen/internal/repository"
)

// whole is a declaration with every key, as a repository writes it.
const whole = `# What this repository is, as GitHub shows it.
description: "BLAKE3 for Go: hashing, keyed hashing and Bao, with AVX-512 on amd64"
homepage: "https://example.org/blake3"
topics:
  - blake3
  - go
`

func TestParseTakesTheShape(t *testing.T) {
	t.Parallel()

	// Longer than a description may be: the bound is the description's.
	longHomepage := "https://example.org/" + strings.Repeat("a", 400)

	cases := []struct {
		name    string
		content string
		want    repository.Declaration
	}{
		{
			name:    "every key",
			content: whole,
			want: repository.Declaration{
				Description: "BLAKE3 for Go: hashing, keyed hashing and Bao, with AVX-512 on amd64",
				Homepage:    "https://example.org/blake3",
				Topics:      []string{"blake3", "go"},
			},
		},
		{
			name:    "no homepage",
			content: "description: \"A thing\"\ntopics:\n  - thing\n",
			want:    repository.Declaration{Description: "A thing", Topics: []string{"thing"}},
		},
		{
			name:    "no topic",
			content: "description: \"A thing\"\ntopics: []\n",
			want:    repository.Declaration{Description: "A thing", Topics: []string{}},
		},
		{
			// What a plain YAML scalar could not hold, and a description may.
			name: "a description's characters",
			content: `description: "Go's \"strict\" client: https only (TLS 1.3 + PQ), 100% 'safe' # no comment, a \\ too — é"` +
				"\ntopics: []\n",
			want: repository.Declaration{
				Description: `Go's "strict" client: https only (TLS 1.3 + PQ), 100% 'safe' # no comment, a \ too — é`,
				Topics:      []string{},
			},
		},
		{
			name:    "comments and blank lines",
			content: "# first\n\ndescription: \"A thing\"\n# between\n\ntopics:\n\n  - a\n\n  - b\n# after\n\n# last\n",
			want:    repository.Declaration{Description: "A thing", Topics: []string{"a", "b"}},
		},
		{
			// YAML reads these as a number, a boolean and a null; they are topics.
			name:    "topics YAML would not read as text",
			content: "description: \"A thing\"\ntopics:\n  - 1337\n  - null\n  - true\n",
			want:    repository.Declaration{Description: "A thing", Topics: []string{"1337", "null", "true"}},
		},
		{
			// A family (three people joined) and a Persian word (a non-joiner).
			name: "the joiners of an emoji sequence and of Persian spelling",
			content: "description: \"\U0001f468\u200d\U0001f469\u200d\U0001f467 \u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645\"\n" +
				"topics: []\n",
			want: repository.Declaration{
				Description: "\U0001f468\u200d\U0001f469\u200d\U0001f467 \u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645",
				Topics:      []string{},
			},
		},
		{
			name:    "a homepage longer than a description may be",
			content: "description: \"A thing\"\nhomepage: \"" + longHomepage + "\"\ntopics: []\n",
			want:    repository.Declaration{Description: "A thing", Homepage: longHomepage, Topics: []string{}},
		},
		{
			name:    "a description at GitHub's limit",
			content: "description: \"" + strings.Repeat("é", 350) + "\"\ntopics: []\n",
			want:    repository.Declaration{Description: strings.Repeat("é", 350), Topics: []string{}},
		},
		{
			name:    "twenty topics, one of fifty characters",
			content: "description: \"A thing\"\ntopics:\n" + topicLines(19) + "  - " + strings.Repeat("z", 50) + "\n",
			want: repository.Declaration{
				Description: "A thing",
				Topics:      append(topicNames(19), strings.Repeat("z", 50)),
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			got, err := repository.Parse([]byte(testCase.content))
			if err != nil {
				t.Fatalf("refused: %v", err)
			}

			if got.Description != testCase.want.Description || got.Homepage != testCase.want.Homepage ||
				!slices.Equal(got.Topics, testCase.want.Topics) || got.Topics == nil {
				t.Errorf("read %+v, not %+v", got, testCase.want)
			}

			// What was read is written back as a file that reads the same.
			written, err := repository.Format(got)
			if err != nil {
				t.Fatalf("not written back: %v", err)
			}

			again, err := repository.Parse(written)
			if err != nil {
				t.Fatalf("what was written is refused: %v\n%s", err, written)
			}

			if again.Description != got.Description || again.Homepage != got.Homepage ||
				!slices.Equal(again.Topics, got.Topics) {
				t.Errorf("written back as %+v, not %+v:\n%s", again, got, written)
			}
		})
	}
}

func TestFormatWritesTheShape(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		give repository.Declaration
		want string
	}{
		{
			name: "every key",
			give: repository.Declaration{
				Description: `A "quoted" thing, a \ too`,
				Homepage:    "https://example.org/thing",
				Topics:      []string{"go", "thing"},
			},
			want: `description: "A \"quoted\" thing, a \\ too"` + "\n" +
				"homepage: \"https://example.org/thing\"\ntopics:\n  - go\n  - thing\n",
		},
		{
			name: "no homepage, no topic",
			give: repository.Declaration{Description: "A thing"},
			want: "description: \"A thing\"\ntopics: []\n",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			got, err := repository.Format(testCase.give)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}

			if string(got) != testCase.want {
				t.Errorf("wrote:\n%s\nnot:\n%s", got, testCase.want)
			}
		})
	}
}

func TestFormatRefuses(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		give repository.Declaration
		says string
	}{
		{"no description", repository.Declaration{}, "description"},
		{
			"topics out of order",
			repository.Declaration{Description: "A thing", Topics: []string{"thing", "go"}},
			"sorted",
		},
		{
			"a topic GitHub refuses",
			repository.Declaration{Description: "A thing", Topics: []string{"Thing"}},
			`"Thing"`,
		},
		{
			"a homepage that is no https URL",
			repository.Declaration{Description: "A thing", Homepage: "example.org"},
			"not an https URL",
		},
		{
			// Written as it stands, it would be a file declaring two topics.
			"a topic holding a line break",
			repository.Declaration{Description: "A thing", Topics: []string{"go\n  - thing"}},
			"line break",
		},
		{
			"a description holding a line break",
			repository.Declaration{Description: "A thing\ntopics: []"},
			"line break",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			got, err := repository.Format(testCase.give)
			if err == nil || got != nil {
				t.Fatalf("wrote:\n%s", got)
			}

			if !errors.Is(err, repository.ErrSyntax) && !errors.Is(err, repository.ErrValue) {
				t.Errorf("an error that is neither of the package's: %v", err)
			}

			if !strings.Contains(err.Error(), testCase.says) {
				t.Errorf("says %q, not %q", err, testCase.says)
			}
		})
	}
}

// topicNames is count sorted topics, t00 onwards.
func topicNames(count int) []string {
	names := make([]string, 0, count)
	for index := range count {
		names = append(names, "t"+string(rune('0'+index/10))+string(rune('0'+index%10)))
	}

	return names
}

// topicLines is topicNames as the lines of a list.
func topicLines(count int) string {
	var lines strings.Builder
	for _, name := range topicNames(count) {
		lines.WriteString("  - " + name + "\n")
	}

	return lines.String()
}

func TestParseRefuses(t *testing.T) {
	t.Parallel()

	const (
		head = "description: \"A thing\"\n"
		tail = "topics:\n  - thing\n"
	)

	cases := []struct {
		name    string
		content string
		kind    error
		says    string
	}{
		{"an empty file", "", repository.ErrSyntax, "newline"},
		{"no final newline", head + "topics: []", repository.ErrSyntax, "newline"},
		{"carriage returns", "description: \"A thing\"\r\ntopics: []\r\n", repository.ErrSyntax, "carriage return"},
		{"bytes that are not UTF-8", "description: \"\xff\"\n" + tail, repository.ErrSyntax, "UTF-8"},
		{"a document start", "---\n" + head + tail, repository.ErrSyntax, "line 1: expected `description:`"},
		{"no description", tail, repository.ErrSyntax, "line 1: expected `description:`"},
		{"no topics", head, repository.ErrSyntax, "line 2: no `topics:`"},
		{"only comments", "# nothing\n", repository.ErrSyntax, "no `description:`"},
		{"the keys out of order", tail + head, repository.ErrSyntax, "line 1: expected `description:`"},
		{
			"the homepage after the topics",
			head + tail + "homepage: \"https://example.org/\"\n",
			repository.ErrSyntax,
			"line 4",
		},
		{"a key twice", head + head + tail, repository.ErrSyntax, "line 2: expected `topics:`"},
		{"an unknown key", head + "license: \"MIT\"\n" + tail, repository.ErrSyntax, "line 2: expected `topics:`"},
		{"an indented key", "  " + head + tail, repository.ErrSyntax, "line 1: expected `description:`"},
		{"an indented comment", head + "  # no\n" + tail, repository.ErrSyntax, "line 2: expected `topics:`"},

		{"a plain description", "description: A thing\n" + tail, repository.ErrSyntax, "double-quoted"},
		{
			"a description with a colon, unquoted",
			"description: BLAKE3 for Go: hashing\n" + tail,
			repository.ErrSyntax,
			"double-quoted",
		},
		{"a single-quoted description", "description: 'A thing'\n" + tail, repository.ErrSyntax, "double-quoted"},
		{
			"no space after the colon",
			"description:\"A thing\"\n" + tail,
			repository.ErrSyntax,
			"expected `description:`",
		},
		{"two spaces after the colon", "description:  \"A thing\"\n" + tail, repository.ErrSyntax, "double-quoted"},
		{
			"a description on the next line",
			"description:\n  \"A thing\"\n" + tail,
			repository.ErrSyntax,
			"double-quoted",
		},
		{"an unclosed quote", "description: \"A thing\n" + tail, repository.ErrSyntax, "closing quote is missing"},
		{
			"a quote closed by an escaped one",
			"description: \"A thing\\\"\n" + tail,
			repository.ErrSyntax,
			"closing quote is missing",
		},
		{
			"a comment after the value",
			"description: \"A thing\" # no\n" + tail,
			repository.ErrSyntax,
			"follows the closing quote",
		},
		{
			"a space after the value",
			"description: \"A thing\" \n" + tail,
			repository.ErrSyntax,
			"follows the closing quote",
		},
		{
			"a quote in the value, unescaped",
			"description: \"A \"thing\"\"\n" + tail,
			repository.ErrSyntax,
			"follows the closing quote",
		},
		{"another escape", "description: \"A\\nthing\"\n" + tail, repository.ErrSyntax, "backslash"},
		{
			"a backslash before the closing quote",
			"description: \"A thing\\\n" + tail,
			repository.ErrSyntax,
			"backslash",
		},

		{"an empty description", "description: \"\"\n" + tail, repository.ErrValue, "empty"},
		{"a description that starts with a space", "description: \" A thing\"\n" + tail, repository.ErrValue, "space"},
		{"a description that ends with a space", "description: \"A thing \"\n" + tail, repository.ErrValue, "space"},
		{"a tab in the description", "description: \"A\tthing\"\n" + tail, repository.ErrValue, "U+0009"},
		{
			"a no-break space in the description",
			"description: \"A\u00a0thing\"\n" + tail,
			repository.ErrValue,
			"U+00A0",
		},
		{
			"a line separator in the description",
			"description: \"A\u2028thing\"\n" + tail,
			repository.ErrValue,
			"U+2028",
		},
		{
			"a byte order mark in the description",
			"description: \"\ufeffA thing\"\n" + tail,
			repository.ErrValue,
			"U+FEFF",
		},
		{
			"a description over GitHub's limit",
			"description: \"" + strings.Repeat("é", 351) + "\"\n" + tail,
			repository.ErrValue, "351 characters",
		},

		{"an empty homepage", head + "homepage: \"\"\n" + tail, repository.ErrValue, "line 2: `homepage`"},
		{
			"a homepage over http",
			head + "homepage: \"http://example.org/\"\n" + tail,
			repository.ErrValue,
			"line 2: `homepage`",
		},
		{
			"a homepage with no host",
			head + "homepage: \"https:///path\"\n" + tail,
			repository.ErrValue,
			"not an https URL",
		},
		{
			"a homepage that is not a URL",
			head + "homepage: \"example.org\"\n" + tail,
			repository.ErrValue,
			"not an https URL",
		},
		{
			"a homepage with a space",
			head + "homepage: \"https://example.org/a b\"\n" + tail,
			repository.ErrValue,
			"not an https URL",
		},
		{"a plain homepage", head + "homepage: https://example.org/\n" + tail, repository.ErrSyntax, "double-quoted"},
		{
			"a homepage after a comment",
			head + "# here\nhomepage: \"ftp://example.org/\"\n" + tail,
			repository.ErrValue,
			"line 3: `homepage`",
		},

		{"topics on the line", head + "topics: go mdns\n", repository.ErrSyntax, "one a line below"},
		{"a flow list of topics", head + "topics: [go, mdns]\n", repository.ErrSyntax, "one a line below"},
		{"an empty list written with a space", head + "topics: [ ]\n", repository.ErrSyntax, "one a line below"},
		{"an empty list with no space before it", head + "topics:[]\n", repository.ErrSyntax, "expected `topics:`"},
		{"a space after `topics:`", head + "topics: \n  - go\n", repository.ErrSyntax, "one a line below"},
		{"a list of nothing", head + "topics:\n", repository.ErrSyntax, "lists nothing"},
		{"a list that is not indented", head + "topics:\n- go\n", repository.ErrSyntax, "lists nothing"},
		{"a list indented by four", head + "topics:\n    - go\n", repository.ErrSyntax, "lists nothing"},
		{
			"a second topic indented by four",
			head + "topics:\n  - go\n    - mdns\n",
			repository.ErrSyntax,
			"after the topics",
		},
		{
			"a comment before the first topic",
			head + "topics:\n# why\n  - go\n",
			repository.ErrSyntax,
			"line 3: a comment among the topics",
		},
		{
			"a comment between two topics",
			head + "topics:\n  - go\n# why\n  - mdns\n",
			repository.ErrSyntax,
			"line 4: a comment among the topics",
		},
		{
			"a comment between two topics, after a blank line",
			head + "topics:\n  - go\n\n# why\n\n  - mdns\n",
			repository.ErrSyntax,
			"line 5: a comment among the topics",
		},
		{
			"an indented comment among the topics",
			head + "topics:\n  - go\n  # why\n  - mdns\n",
			repository.ErrSyntax,
			"after the topics",
		},
		{
			"a joiner alone",
			"description: \"\u200d\"\n" + tail,
			repository.ErrValue,
			"zero-width joiner",
		},
		{
			"a joiner at the end",
			"description: \"A thing\u200c\"\n" + tail,
			repository.ErrValue,
			"zero-width joiner",
		},
		{
			"a joiner in the homepage",
			head + "homepage: \"https://exa\u200dmple.org/\"\n" + tail,
			repository.ErrValue,
			`\u200d`,
		},
		{
			"a direction override",
			"description: \"A \u202ething\"\n" + tail,
			repository.ErrValue,
			"U+202E",
		},
		{"a quoted topic", head + "topics:\n  - \"go\"\n", repository.ErrValue, "topic"},
		{"a topic in capitals", head + "topics:\n  - Go\n", repository.ErrValue, "lowercase"},
		{"a topic with a space", head + "topics:\n  - go lang\n", repository.ErrValue, "lowercase"},
		{"a topic followed by a space", head + "topics:\n  - go \n", repository.ErrValue, "lowercase"},
		{"a topic with an underscore", head + "topics:\n  - go_lang\n", repository.ErrValue, "lowercase"},
		{
			"a topic that starts with a hyphen",
			head + "topics:\n  - -go\n",
			repository.ErrValue,
			"a letter or a digit first",
		},
		{"an empty topic", head + "topics:\n  - \n", repository.ErrValue, "topic"},
		{
			"a topic of fifty-one characters",
			head + "topics:\n  - " + strings.Repeat("a", 51) + "\n",
			repository.ErrValue,
			"fifty",
		},
		{
			"topics out of order",
			head + "topics:\n  - mdns\n  - go\n",
			repository.ErrValue,
			"line 4: topic \"go\" after \"mdns\"",
		},
		{"a topic twice", head + "topics:\n  - go\n  - go\n", repository.ErrValue, "each once"},
		{"twenty-one topics", head + "topics:\n" + topicLines(21), repository.ErrValue, "21 topics"},
		{
			"a key after the topics",
			head + tail + "license: \"MIT\"\n",
			repository.ErrSyntax,
			"line 4: \"license: \\\"MIT\\\"\" after the topics",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			got, err := repository.Parse([]byte(testCase.content))
			if err == nil {
				t.Fatalf("taken, as %+v", got)
			}

			if !errors.Is(err, testCase.kind) {
				t.Errorf("refused as %v, not as %v", err, testCase.kind)
			}

			if !strings.Contains(err.Error(), testCase.says) {
				t.Errorf("refused with %q, which does not say %q", err, testCase.says)
			}
		})
	}
}

func TestLoad(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	if _, found, err := repository.Load(root); found || err != nil {
		t.Fatalf("a repository without the file: found %v, error %v", found, err)
	}

	path := filepath.Join(root, repository.File)
	if err := xos.WriteFile(path, []byte(whole), 0o600); err != nil {
		t.Fatal(err)
	}

	declaration, found, err := repository.Load(root)
	if !found || err != nil {
		t.Fatalf("a repository with the file: found %v, error %v", found, err)
	}

	if declaration.Homepage != "https://example.org/blake3" {
		t.Errorf("read %+v", declaration)
	}

	if err := xos.WriteFile(path, []byte("description: A thing\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, found, err := repository.Load(root); !found || !errors.Is(err, repository.ErrSyntax) {
		t.Errorf("a file that is not the shape: found %v, error %v", found, err)
	}

	// A file that is there and cannot be read is not a repository without one.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}

	if _, found, err := repository.Load(root); found || err == nil {
		t.Errorf("a directory at the file's name: found %v, error %v", found, err)
	}
}
