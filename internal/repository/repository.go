// Package repository reads what a repository says it is: the description,
// the homepage and the topics GitHub shows for it, declared in a committed
// file so that the pull request that makes one of them false changes it in
// the same diff. GitHub holds a copy; the file is the truth.
//
// The file is YAML, and held to one shape, parsed by hand so limen keeps zero
// external dependencies:
//
//	description: "What it is, in one line: any character but a control one"
//	homepage: "https://example.org/"
//	topics:
//	  - first
//	  - second
//
// The three keys once each and in that order, `homepage` only when there is
// one. A value is always a double-quoted scalar on one line, in which `\"`
// and `\\` are the only escapes: a plain scalar ends at the first `: ` or
// ` #`, which a description is free to contain. Topics are a block list, two
// spaces, sorted, or `topics: []` when there is none. A line that starts
// with `#` is a comment, anywhere but among the topics, where the yaml lane
// would indent it; blank lines are allowed.
//
// Only this parser reads the file as written. A YAML library reads the same
// description and homepage, and a topic it has a type for (`123`, `true`,
// `null`, `2024-01-01`) as that type, not as text: the topics are read here,
// by hand, and stay so.
package repository

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.farcloser.world/xos"
)

// File is the declaration's path, at the repository root.
const File = ".repository.yaml"

// GitHub's limits on what the file declares: a description's length as its
// API refuses a longer one (422, "description cannot be more than 350
// characters"), and the topics as its documentation states them (lowercase
// letters, digits and hyphens, fifty characters, twenty topics).
const (
	maxDescription = 350
	maxTopics      = 20
)

// The keys, in the order the file carries them.
const (
	keyDescription = "description"
	keyHomepage    = "homepage"
	keyTopics      = "topics"
)

// joiners are the two format characters a description may hold, the
// zero-width non-joiner and the zero-width joiner.
const joiners = "\u200c\u200d"

// noTopics is how the file says there is no topic: the key is never left out.
const noTopics = "[]"

// topicItem opens a line of the topics list.
const topicItem = "  - "

var topicRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,49}$`)

// ErrSyntax is a file that is not the shape; ErrValue one whose shape holds a
// value GitHub would refuse, or one limen does.
var (
	ErrSyntax = errors.New(File + ": not the declaration's shape")
	ErrValue  = errors.New(File + ": invalid value")
)

// errAt prefixes an error with its sentinel and the line it is about.
const errAt = "%w: line %d: %s"

// Declaration is what a repository declares itself to be.
type Declaration struct {
	// Description is the one line GitHub shows under the repository's name.
	Description string
	// Homepage is the URL GitHub shows beside it, "" when none is declared.
	Homepage string
	// Topics are the repository's topics, sorted; none is an empty list.
	Topics []string
}

// Load reads the repository's declaration. A missing file is
// (Declaration{}, false, nil).
func Load(root string) (Declaration, bool, error) {
	// #nosec G304 -- caller-designated repository, the tool's contract.
	data, err := xos.ReadFile(filepath.Join(root, File))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Declaration{}, false, nil
		}

		return Declaration{}, false, fmt.Errorf("reading %s: %w", File, err)
	}

	declaration, err := Parse(data)
	if err != nil {
		return Declaration{}, true, err
	}

	return declaration, true, nil
}

// Format writes a declaration as the file, in its one shape. It refuses what
// Parse refuses, and a value holding a line break, which would write a file
// that says something else: what it returns always reads back as the
// declaration it was given.
func Format(declaration Declaration) ([]byte, error) {
	values := append([]string{declaration.Description, declaration.Homepage}, declaration.Topics...)
	if slices.ContainsFunc(values, func(value string) bool { return strings.Contains(value, "\n") }) {
		return nil, fmt.Errorf("%w: a value holds a line break", ErrValue)
	}

	var out strings.Builder

	out.WriteString(keyDescription + ": " + quote(declaration.Description) + "\n")

	if declaration.Homepage != "" {
		out.WriteString(keyHomepage + ": " + quote(declaration.Homepage) + "\n")
	}

	if len(declaration.Topics) == 0 {
		out.WriteString(keyTopics + ": " + noTopics + "\n")
	} else {
		out.WriteString(keyTopics + ":\n")

		for _, topic := range declaration.Topics {
			out.WriteString(topicItem + topic + "\n")
		}
	}

	data := []byte(out.String())
	if _, err := Parse(data); err != nil {
		return nil, err
	}

	return data, nil
}

// quote writes text as the double-quoted scalar unquote reads.
func quote(text string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

// parser walks the file's lines, one key after the other.
type parser struct {
	lines []string
	// next is the index of the line not read yet.
	next int
}

// Parse reads a declaration from the file's content.
func Parse(data []byte) (Declaration, error) {
	if !utf8.Valid(data) {
		return Declaration{}, fmt.Errorf("%w: not UTF-8", ErrSyntax)
	}

	content := string(data)
	if content == "" || !strings.HasSuffix(content, "\n") {
		return Declaration{}, fmt.Errorf("%w: the last line does not end with a newline", ErrSyntax)
	}

	if strings.Contains(content, "\r") {
		return Declaration{}, fmt.Errorf("%w: a carriage return (lines end with a line feed alone)", ErrSyntax)
	}

	// The newline that ends the file ends its last line: no line follows it.
	lines := &parser{lines: strings.Split(strings.TrimSuffix(content, "\n"), "\n")}

	var (
		declaration Declaration
		err         error
	)

	if declaration.Description, err = lines.description(); err != nil {
		return Declaration{}, err
	}

	if lines.at(keyHomepage) {
		if declaration.Homepage, err = lines.homepage(); err != nil {
			return Declaration{}, err
		}
	}

	if declaration.Topics, err = lines.topics(); err != nil {
		return Declaration{}, err
	}

	if line, more := lines.peek(); more {
		return Declaration{}, fmt.Errorf(errAt, ErrSyntax, lines.next+1,
			fmt.Sprintf("%q after the topics: %#q, %#q and %#q are the keys, once each and in that order",
				line, keyDescription, keyHomepage, keyTopics))
	}

	return declaration, nil
}

// peek returns the next line that is neither blank nor a comment, without
// reading it, and whether there is one.
func (p *parser) peek() (string, bool) {
	for p.next < len(p.lines) {
		line := p.lines[p.next]
		if line != "" && !strings.HasPrefix(line, "#") {
			return line, true
		}

		p.next++
	}

	return "", false
}

// at reports whether the next line opens the key.
func (p *parser) at(key string) bool {
	line, more := p.peek()

	return more && (line == key+":" || strings.HasPrefix(line, key+": "))
}

// value reads the key's line and returns what follows `key:`, the space
// after the colon included, with the line's number.
func (p *parser) value(key string) (string, int, error) {
	line, more := p.peek()
	number := p.next + 1

	if !more {
		return "", number, fmt.Errorf(errAt, ErrSyntax, number, "no `"+key+":`")
	}

	if !p.at(key) {
		return "", number, fmt.Errorf(errAt, ErrSyntax, number,
			fmt.Sprintf("expected `%s:`, got %q", key, line))
	}

	p.next++

	return strings.TrimPrefix(line, key+":"), number, nil
}

// scalar reads a key whose value is one double-quoted line of text.
func (p *parser) scalar(key string) (string, error) {
	rest, number, err := p.value(key)
	if err != nil {
		return "", err
	}

	text, err := unquote(strings.TrimPrefix(rest, " "))
	if err != nil {
		return "", fmt.Errorf(errAt, ErrSyntax, number, "`"+key+"`: "+err.Error())
	}

	if err := printable(text); err != nil {
		return "", fmt.Errorf(errAt, ErrValue, number, "`"+key+"`: "+err.Error())
	}

	return text, nil
}

// description reads the description: text like any other, of a length GitHub
// takes.
func (p *parser) description() (string, error) {
	text, err := p.scalar(keyDescription)
	if err != nil {
		return "", err
	}

	if length := utf8.RuneCountInString(text); length > maxDescription {
		// p.next is the number of the line just read.
		return "", fmt.Errorf(errAt, ErrValue, p.next,
			fmt.Sprintf("%#q is %d characters, and GitHub takes %d", keyDescription, length, maxDescription))
	}

	return text, nil
}

// homepage reads the homepage: text like any other, and an https URL. No
// joiner in one: a URL has no use for it, and there it is an address that
// reads as another.
func (p *parser) homepage() (string, error) {
	text, err := p.scalar(keyHomepage)
	if err != nil {
		return "", err
	}

	// The line just read.
	number := p.next

	parsed, err := url.Parse(text)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || strings.ContainsAny(text, " "+joiners) {
		return "", fmt.Errorf(errAt, ErrValue, number,
			fmt.Sprintf("%#q %q is not an https URL (leave the key out when there is none)", keyHomepage, text))
	}

	return text, nil
}

// topics reads the topics: `[]`, or a sorted block list.
func (p *parser) topics() ([]string, error) {
	rest, number, err := p.value(keyTopics)
	if err != nil {
		return nil, err
	}

	if rest == " "+noTopics {
		return []string{}, nil
	}

	if rest != "" {
		return nil, fmt.Errorf(
			errAt,
			ErrSyntax,
			number,
			fmt.Sprintf(
				"`%s:` is followed by %q: the topics go one a line below it, as `%sname`, or the line is `%s: %s`",
				keyTopics,
				rest,
				topicItem,
				keyTopics,
				noTopics,
			),
		)
	}

	topics := []string{}

	for {
		topic, more, err := p.topic()
		if err != nil {
			return nil, err
		}

		if !more {
			break
		}

		// The line just read.
		number = p.next

		if len(topics) > 0 && topic <= topics[len(topics)-1] {
			return nil, fmt.Errorf(errAt, ErrValue, number,
				fmt.Sprintf("topic %q after %q: the topics are sorted, each once", topic, topics[len(topics)-1]))
		}

		topics = append(topics, topic)
	}

	if len(topics) == 0 {
		return nil, fmt.Errorf(errAt, ErrSyntax, number,
			fmt.Sprintf("`%s:` lists nothing: a topic is `%sname`, and none at all is `%s: %s`",
				keyTopics, topicItem, keyTopics, noTopics))
	}

	if len(topics) > maxTopics {
		return nil, fmt.Errorf(errAt, ErrValue, number,
			fmt.Sprintf("%d topics, and GitHub takes %d", len(topics), maxTopics))
	}

	return topics, nil
}

// topic reads the next line when it is a topic of the list; false when the
// list is over.
func (p *parser) topic() (string, bool, error) {
	skipped := p.next

	line, more := p.peek()
	if !more || !strings.HasPrefix(line, topicItem) {
		return "", false, nil
	}

	if comment := p.commentSince(skipped); comment > 0 {
		return "", false, fmt.Errorf(errAt, ErrSyntax, comment,
			fmt.Sprintf("a comment among the topics: it goes above `%s:`, or after the last one", keyTopics))
	}

	p.next++

	topic := strings.TrimPrefix(line, topicItem)
	if !topicRE.MatchString(topic) {
		return "", false, fmt.Errorf(errAt, ErrValue, p.next,
			fmt.Sprintf("topic %q: lowercase letters, digits and hyphens, a letter or a digit first, fifty at most",
				topic))
	}

	return topic, true, nil
}

// commentSince returns the number of the first comment among the lines peek
// skipped from index first on, or 0. Asked before a topic: the yaml lane
// indents a comment that stands in a list, and an indented one is not a
// comment here, so it would format a file the rule passes into one it
// refuses.
func (p *parser) commentSince(first int) int {
	for index := first; index < p.next; index++ {
		if strings.HasPrefix(p.lines[index], "#") {
			return index + 1
		}
	}

	return 0
}

// Errors of a quoted scalar, each said after the key it was read for.
var (
	errNotQuoted = errors.New("the value is a double-quoted scalar, \"like this\"")
	errUnclosed  = errors.New("the closing quote is missing")
	errTrailing  = errors.New("something follows the closing quote")
	errEscape    = errors.New("a backslash escapes a quote or a backslash, and nothing else")
	errEmpty     = errors.New("the value is empty")
	errSpaces    = errors.New("the value starts or ends with a space")
	errJoiner    = errors.New("the value starts or ends with a zero-width joiner, which goes between two characters")
	errUnprinted = errors.New("the value holds a character that does not print")
)

// unquote reads a double-quoted scalar that fills what is left of a line.
func unquote(quoted string) (string, error) {
	body, opened := strings.CutPrefix(quoted, `"`)
	if !opened {
		return "", errNotQuoted
	}

	var text strings.Builder

	for index := 0; index < len(body); index++ {
		switch body[index] {
		case '"':
			if index != len(body)-1 {
				return "", errTrailing
			}

			return text.String(), nil
		case '\\':
			index++
			if index == len(body) || (body[index] != '"' && body[index] != '\\') {
				return "", errEscape
			}
		}

		text.WriteByte(body[index])
	}

	return "", errUnclosed
}

// printable holds a value to text GitHub shows as written and YAML reads as
// one line: no control character, no space but the plain one (a line or
// paragraph separator is a line break to a YAML reader), none at either end.
// A format character is refused with the controls: the class holds the
// direction overrides, which make reviewed text read as something else than
// what is committed. The two joiners are the exception, which an emoji
// sequence and Persian spelling are written with, between two characters.
func printable(text string) error {
	if text == "" {
		return errEmpty
	}

	if strings.HasPrefix(text, " ") || strings.HasSuffix(text, " ") {
		return errSpaces
	}

	if strings.Trim(text, joiners) != text {
		return errJoiner
	}

	for _, char := range text {
		if !unicode.IsPrint(char) && !strings.ContainsRune(joiners, char) {
			return fmt.Errorf("%w (U+%04X)", errUnprinted, char)
		}
	}

	return nil
}
