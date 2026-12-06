package mcp

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// designPath is the MCP design, whose section 7.4 gives each tool's
// description word for word.
var designPath = filepath.Join("..", "..", "..", "docs", "superpowers", "specs", "2026-12-05-mcp-server-design.md")

// Every tool's description is the design's, word for word, and every tool
// the design describes is a tool here with that description. A change to
// what a model reads is a change to the design first.
func TestDescriptionsAreTheDesigns(t *testing.T) {
	raw, err := os.ReadFile(designPath)
	require.NoError(t, err)
	design := string(raw)
	start, end := strings.Index(design, "### 7.4"), strings.Index(design, "## 8. Deleting")
	require.True(t, start >= 0 && end > start, "section 7.4 not found")
	heading := regexp.MustCompile("(?m)^#### `([a-z_]+)` — \"([^\"]+)\"$")
	section := design[start:end]
	matches := heading.FindAllStringSubmatchIndex(section, -1)
	require.Len(t, matches, len(descriptions))
	described := map[string]bool{}
	for i, m := range matches {
		name, title := section[m[2]:m[3]], section[m[4]:m[5]]
		bodyEnd := len(section)
		if i+1 < len(matches) {
			bodyEnd = matches[i+1][0]
		}
		var paragraphs, current []string
		for _, line := range strings.Split(section[m[1]:bodyEnd], "\n") {
			text, quoted := strings.CutPrefix(line, ">")
			if !quoted {
				continue
			}
			if text = strings.TrimSpace(text); text == "" {
				paragraphs, current = append(paragraphs, strings.Join(current, " ")), nil
				continue
			}
			current = append(current, text)
		}
		paragraphs = append(paragraphs, strings.Join(current, " "))
		want := strings.Join(paragraphs, "\n\n")
		assert.Equal(t, want, descriptions[name], name)
		described[name] = true
		if d := toolNamed(name); d != nil {
			assert.Equal(t, want, d.description, name)
			assert.Equal(t, title, d.title, name)
		}
	}
	for _, d := range tools {
		assert.True(t, described[d.name], "%s is a tool the design does not describe", d.name)
	}
	assert.Len(t, tools, len(descriptions), "every tool the design describes, and no other")
}
