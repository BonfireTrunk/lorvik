package cmdutil

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
	"github.com/BonfireTrunk/lorvik/internal/client"
)

func TestCleanRemovesWhatDrivesATerminal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, in, want string
	}{
		{"plain text", "Fix login", "Fix login"},
		{"newline and tab stay", "a\n\tb", "a\n\tb"},
		{"unicode text stays", "Ünïcode 日本語 🚀", "Ünïcode 日本語 🚀"},
		{"colour sequence loses its escape", "a\x1b[8mhidden\x1b[0mb", "a[8mhidden\x1b[0mb"},
		{"title sequence loses its escape and bell", "a\x1b]0;owned\x07b", "a]0;ownedb"},
		{"cursor and erase", "x\x1b[2K\x1b[1Ay", "x[2K[1Ay"},
		{"carriage return would overwrite", "safe\rEVIL", "safeEVIL"},
		{"backspace, bell, null, delete", "a\bb\x07c\x00d\x7fe", "abcde"},
		{"C1 control", "a\u009b31mb\u0085c", "a31mbc"},
		{"bidirectional override and isolate", "pay\u202eevil\u202c \u2066x\u2069", "payevil x"},
		{"invalid bytes", "a\x9bb\xffc", "abc"},
		{"the CLI's own colours stay", "\x1b[33mworking\x1b[0m", "\x1b[33mworking\x1b[0m"},
	} {
		if got := Clean(tc.in); got != tc.want {
			t.Errorf("%s: Clean(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestThePrinterCleansEveryLineItWrites(t *testing.T) {
	t.Parallel()
	s, out, _ := Test(nil)
	p := NewPrinter(s, func() time.Time { return time.Unix(0, 0) }, nil)
	evil := "Fix\x1b]0;pwned\x07 login\u202e"
	p.Line("%s", evil)
	p.Card(apitypes.CardBrief{Number: 1, Status: "ready", Priority: "normal", Title: evil})
	p.Note(apitypes.NoteBrief{Slug: "n", Title: evil, UpdatedBy: apitypes.Actor{ID: "1"}})
	got := out.String()
	if strings.ContainsAny(got, "\x1b\x07\u202e") {
		t.Errorf("output %q still carries terminal codes", got)
	}
	if n := strings.Count(got, "Fix]0;pwned login"); n != 3 {
		t.Errorf("output %q: the cleaned title appears %d times, want 3", got, n)
	}
}

func TestErrorsAreCleaned(t *testing.T) {
	t.Parallel()
	got := FormatError(stringError("bad \x1b[2Jname\u202e"), nil)
	if strings.ContainsAny(got, "\x1b\u202e") {
		t.Errorf("error text %q carries terminal codes", got)
	}
}

type stringError string

func (e stringError) Error() string { return string(e) }

// JSON escapes control characters itself, so --json output needs no cleaning
// and is written as it always was.
func TestJSONEscapesControlCharacters(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	if err := WriteJSON(&b, map[string]string{"title": "a\x1b]0;x\x07\rb"}); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(b.String(), "\x1b\x07\r") || !strings.Contains(b.String(), `\u001b`) {
		t.Errorf("json = %q, want control characters escaped", b.String())
	}
}

func TestAFieldlessRefusalReadsWithoutAColon(t *testing.T) {
	t.Parallel()
	err := &client.APIError{Status: 422, Title: "the request has invalid fields", Errors: []apitypes.ProblemField{{Message: "already exists"}, {Field: "name", Message: "already exists"}}}
	got := FormatError(err, nil)
	if !strings.Contains(got, "\n  already exists\n") || !strings.Contains(got, "\n  name: already exists") {
		t.Errorf("FormatError = %q, want one line without a field and one with", got)
	}
}
