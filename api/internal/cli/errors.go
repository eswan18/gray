package cli

import "errors"

// gray's exit statuses (design 7). Interruption has none of its own: it
// exits ExitFailure after printing "interrupted".
const (
	ExitOK      = 0
	ExitFailure = 1
	ExitUsage   = 2
)

// A UsageError is a mistake in how gray was called: an unknown command or
// flag, a bad flag value or combination, the wrong number of arguments, a
// malformed task reference, or an answer gray would need from a person when
// there is no terminal to ask on. It exits ExitUsage.
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

// ExitStatus maps a command's error to gray's exit status: nil is ExitOK, a
// *UsageError anywhere in the chain is ExitUsage, and anything else is
// ExitFailure.
func ExitStatus(err error) int {
	if err == nil {
		return ExitOK
	}
	var u *UsageError
	if errors.As(err, &u) {
		return ExitUsage
	}
	return ExitFailure
}
