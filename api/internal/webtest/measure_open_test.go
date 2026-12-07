//go:build measure

// TestMeasureOpening measures how soon the app opens, from the browser's
// own timings (instant-open design, 2.1 and 11.3): for a realistic
// account, a server warm, then cold (a new pool holding no connection and
// an empty user cache, through testdb.Proxy) with the database awake,
// waking in 1.5 s and in 3 s (SleepFor), each opened three times without
// the Overview's snapshot and three times with it, the browser's HTTP
// cache warm and 100 ms added to every request not served from it
// (Chrome's network emulation), as a warm connection to production takes.
// It prints the medians, in milliseconds from the navigation's start: the
// shell painted, /me answered, the first row without and with the
// snapshot, and the frame the skeleton became visible in, with how many of
// the three opens showed one at all (a skeleton is unseen for its first
// 150 ms, ui/skeleton.tsx's BLINK_MS, so an answer about that quick shows
// it in some opens and not others). The design's 11.3 records the results.
//
// It takes under a minute. From api/:
//
//	go test -tags measure -count=1 -run '^TestMeasureOpening$' -v ./internal/webtest/
package webtest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/storage"
	"github.com/chromedp/chromedp"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// openTimes is what openProbe saw of one open, in ms from the
// navigation's start; 0 for what never happened.
type openTimes struct {
	Shell    float64 `json:"shell"`
	Me       float64 `json:"me"`
	Row      float64 `json:"row"`
	Skeleton float64 `json:"skeleton"`
}

// openProbe marks, in every document, the frame in which the shell's
// header, the first task row, and a skeleton past its blink first showed:
// the animation frame after the mutation that added each. It measures, so
// it reads the page's own attributes (data-skeleton's data-shown), which a
// flow never does.
const openProbe = `(() => {
  const m = (window.__open = { shell: 0, row: 0, skeleton: 0 });
  const seen = {};
  const at = (name) => {
    if (seen[name]) return;
    seen[name] = true;
    requestAnimationFrame((t) => { m[name] = t; });
  };
  const look = () => {
    if (document.querySelector("header")) at("shell");
    if (document.querySelector("[data-skeleton][data-shown]")) at("skeleton");
    if (document.querySelector('li a[href^="/task/"]')) at("row");
  };
  new MutationObserver(look).observe(document, { subtree: true, childList: true, attributes: true });
})();`

// seedRealistic gives u the design's account (2.1): 300 open tasks in 8
// projects, 16 labels, 4 saved filters, a quarter with a 255-character
// description and a fifth of the dated ones repeating, so that the
// Overview shows 10 overdue, 8 today, 42 coming up and the first 50 of
// 240 in Beyond.
func seedRealistic(t *testing.T, h *Harness, u *User) {
	t.Helper()
	ctx := context.Background()
	me := h.Me(u)
	projects := []uuid.UUID{me.PersonalProjectID}
	for i := 1; i < 8; i++ {
		projects = append(projects, h.CreateProject(u, fmt.Sprintf("Project %d", i)).ID)
	}
	labels := map[uuid.UUID][]uuid.UUID{}
	for i, p := range projects {
		for j := 0; j < 2; j++ {
			labels[p] = append(labels[p], h.CreateLabel(u, p, fmt.Sprintf("label-%d-%d", i, j)).ID)
		}
	}
	for i := 0; i < 4; i++ {
		_, err := h.Ops.CreateFilter(ctx, u.ID, wire.FilterCreate{Name: fmt.Sprintf("Filter %d", i),
			Where: fmt.Sprintf("priority <= %d AND completed_at IS NULL", i+1)})
		require.NoError(t, err)
	}
	description := strings.Repeat("A line about the task. ", 12)[:255]
	for i := 0; i < 300; i++ {
		p := projects[i%len(projects)]
		in := wire.TaskCreate{Title: fmt.Sprintf("Task %03d of a realistic account", i), ProjectID: &p,
			LabelIDs: labels[p][:1+i%2]}
		var offset int
		switch {
		case i < 10:
			offset = -1 - i%5
		case i < 18:
			offset = 0
		case i < 60:
			offset = 1 + i%7
		default:
			offset = -1000
		}
		if offset != -1000 {
			d := addDays(t, me.Today, offset)
			in.DueDate = &d
			if i%5 == 0 && offset >= 0 {
				in.RRule, in.RepeatMode = ptr("FREQ=WEEKLY"), ptr("schedule")
			}
		}
		if i%4 == 0 {
			in.Description = &description
		}
		h.CreateTask(u, in)
	}
}

func TestMeasureOpening(t *testing.T) {
	h := New(t)
	u := h.SignIn("measured")
	seedRealistic(t, h, u)
	h.do("add 100 ms to every request and watch the open",
		call(network.EmulateNetworkConditionsByRule, network.EmulateNetworkConditionsByRuleParams{
			MatchedNetworkConditions: []*network.Conditions{{Latency: 100, DownloadThroughput: -1, UploadThroughput: -1}}}),
		call(page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: openProbe}),
	)
	// The HTTP cache warm, and a snapshot kept.
	h.Go("/")
	h.WaitVisible(Row("Task 010 of a realistic account"))
	h.waitKept("Task 010 of a realistic account")

	type wake struct {
		name  string
		cold  bool
		after time.Duration
	}
	cases := []wake{
		{"Server warm", false, 0},
		{"Database awake, pool empty", true, 0},
		{"Database wakes in 1.5 s", true, 1500 * time.Millisecond},
		{"Database wakes in 3 s", true, 3 * time.Second},
	}
	open := func(c wake, snapshot bool) openTimes {
		t.Helper()
		h.do("leave the page", chromedp.Navigate("about:blank"))
		if !snapshot {
			h.do("forget the snapshot", call(storage.ClearDataForOrigin,
				storage.ClearDataForOriginParams{Origin: h.URL, StorageTypes: "local_storage"}))
		}
		if c.cold {
			proxy := h.Cold(time.Minute)
			if c.after > 0 {
				proxy.SleepFor(c.after)
			}
		}
		started := time.Now().UnixMilli()
		h.Go("/")
		var got openTimes
		h.waitUntil("the first row", func(ctx context.Context) (bool, error) {
			return chromedp.Run(ctx, chromedp.Evaluate[bool](`window.__open.row > 0`))
		})
		h.Eval(`({ ...window.__open, me: (performance.getEntriesByType("resource")
			.find((e) => e.name.endsWith("/api/v1/me")) || { responseEnd: 0 }).responseEnd })`, &got)
		// The fresh answers read and kept, so that nothing is left to write
		// as the page goes, and the next open with a snapshot has one.
		h.waitUntil("the snapshot to be written afresh", func(ctx context.Context) (bool, error) {
			return chromedp.Run(ctx, chromedp.Evaluate[bool](fmt.Sprintf(
				`(JSON.parse(localStorage.getItem("gray:snapshot") || "null") || { savedAt: 0 }).savedAt >= %d`, started)))
		})
		h.WaitAPIIdle()
		return got
	}

	median := func(xs []float64) string {
		var ok []float64
		for _, x := range xs {
			if x > 0 {
				ok = append(ok, x)
			}
		}
		if len(ok) == 0 {
			return "—"
		}
		slices.Sort(ok)
		return fmt.Sprintf("%.0f", ok[len(ok)/2])
	}
	// shown is the median of the opens in which the skeleton showed, and
	// how many did.
	shown := func(xs []float64) string {
		n := 0
		for _, x := range xs {
			if x > 0 {
				n++
			}
		}
		if n == 0 {
			return fmt.Sprintf("never (0 of %d)", len(xs))
		}
		return fmt.Sprintf("%s (%d of %d)", median(xs), n, len(xs))
	}
	rows := []string{"| Case | Shell painted | /me answered | First row, no snapshot | First row, snapshot | Skeleton shown |",
		"|---|---|---|---|---|---|"}
	for _, c := range cases {
		var shell, me, rowWithout, rowWith, skeleton []float64
		for range 3 {
			without := open(c, false)
			shell, me = append(shell, without.Shell), append(me, without.Me)
			rowWithout, skeleton = append(rowWithout, without.Row), append(skeleton, without.Skeleton)
			with := open(c, true)
			rowWith = append(rowWith, with.Row)
			t.Logf("%s: without %+v; with %+v", c.name, without, with)
		}
		rows = append(rows, fmt.Sprintf("| %s | %s | %s | %s | %s | %s |", c.name, median(shell), median(me),
			median(rowWithout), median(rowWith), shown(skeleton)))
	}
	t.Log("\n" + strings.Join(rows, "\n"))
}
