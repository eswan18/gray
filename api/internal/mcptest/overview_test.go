package mcptest

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// overviewOut is get_overview's result, as far as these tests read it.
type overviewOut struct {
	Today    string `json:"today"`
	Timezone string `json:"timezone"`
	Sections []struct {
		Key   string `json:"key"`
		SQL   string `json:"sql"`
		Count int    `json:"count"`
		Tasks []struct {
			Ref   string `json:"ref"`
			Title string `json:"title"`
		} `json:"tasks"`
	} `json:"sections"`
}

// The real server, sign-in and the SDK's client, in both revisions: an
// unauthenticated request meets the challenge that starts sign-in, and a
// signed-in person's get_overview is ops' home screen, section by section.
func TestOverviewEndToEnd(t *testing.T) {
	h := New(t)
	res, body := h.Post(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, "MCP-Protocol-Version", Legacy)
	assert.Equal(t, http.StatusUnauthorized, res.StatusCode, body)
	assert.Equal(t, `Bearer resource_metadata="`+h.URL+`/.well-known/oauth-protected-resource/mcp", `+
		`scope="gray:read gray:write"`, res.Header.Get("WWW-Authenticate"))

	for _, version := range []string{Modern, Legacy} {
		t.Run(version, func(t *testing.T) {
			p := h.NewPerson("gray:read gray:write")
			session := p.Connect(version)
			first := Out[overviewOut](t, Call(t, session, "get_overview", nil))
			user := p.MustUserID()
			assert.Equal(t, "UTC", first.Timezone, "an account first made through /mcp is in UTC")

			ctx := context.Background()
			me, err := h.Ops.Me(ctx, user)
			require.NoError(t, err)
			for _, title := range []string{"one", "two", "three"} {
				_, err := h.Ops.CreateTask(ctx, user, wire.TaskCreate{Title: title, DueDate: &me.Today})
				require.NoError(t, err)
			}
			got := Out[overviewOut](t, Call(t, session, "get_overview", map[string]any{"per_section": 2}))
			home, err := h.Ops.Home(ctx, user)
			require.NoError(t, err)
			assert.Equal(t, home.Today.String(), got.Today)
			require.Len(t, got.Sections, len(home.Sections))
			for i, s := range home.Sections {
				assert.Equal(t, s.Key, got.Sections[i].Key)
				assert.Equal(t, s.SQL, got.Sections[i].SQL)
				assert.Equal(t, s.Count, got.Sections[i].Count)
				require.Len(t, got.Sections[i].Tasks, min(2, len(s.Tasks)))
				for j := range got.Sections[i].Tasks {
					assert.Equal(t, s.Tasks[j].ShortID, got.Sections[i].Tasks[j].Ref)
					assert.Equal(t, s.Tasks[j].Title, got.Sections[i].Tasks[j].Title)
				}
			}
			assert.Equal(t, 3, got.Sections[1].Count, "today holds the three tasks due today")
		})
	}
}
