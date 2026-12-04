package typed

import (
	"testing"
)

// FuzzTyped holds the parser to design 10's properties on any text: it
// never panics, it is deterministic, every span lies within the text, in
// order and without overlap, a text with no marker gives itself, trimmed,
// a quoted word is never read and is kept as typed, the title is the text
// less its parts, and keeping every part reads nothing.
//
//	go test -count=1 -run '^$' -fuzz '^FuzzTyped$' -fuzztime 30s ./internal/cli/typed/
func FuzzTyped(f *testing.F) {
	for _, row := range caseRows {
		f.Add(row.text)
	}
	for _, text := range randomTexts(1, 200) {
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		checkProperties(t, text)
	})
}
