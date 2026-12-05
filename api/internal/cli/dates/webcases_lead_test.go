package dates_test

import (
	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/internal/cli/render"
)

// The web app's repeat cases (TestWebRepeatCases, in package dates) hold
// render.LeadText's words for a lead, which gray edit's notes use when it
// carries a ready date over into a lead. render imports dates, so package
// dates' own tests cannot import render; this file, in the external test
// package, which may, hands it over before any test runs.
func init() { dates.LeadTextForWeb = render.LeadText }
