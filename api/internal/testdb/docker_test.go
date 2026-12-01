package testdb

import (
	"errors"
	"fmt"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
)

// endingTB stands in for the testing.TB of a test that needs Docker. Its
// skip and fail methods record how the test ended and stop the goroutine, as
// the real ones do. Any other method it does not override panics.
type endingTB struct {
	testing.TB
	skipped, failed bool
	message         string
}

func (e *endingTB) Helper() {}

func (e *endingTB) Skip(args ...any)                 { e.end(&e.skipped, fmt.Sprint(args...)) }
func (e *endingTB) Skipf(format string, args ...any) { e.end(&e.skipped, fmt.Sprintf(format, args...)) }
func (e *endingTB) SkipNow()                         { e.end(&e.skipped, "") }
func (e *endingTB) Fatal(args ...any)                { e.end(&e.failed, fmt.Sprint(args...)) }
func (e *endingTB) Fatalf(format string, args ...any) {
	e.end(&e.failed, fmt.Sprintf(format, args...))
}
func (e *endingTB) FailNow() { e.end(&e.failed, "") }

func (e *endingTB) end(how *bool, message string) {
	*how = true
	e.message = message
	runtime.Goexit()
}

// runDockerMissing calls dockerMissing on its own goroutine, as the testing
// package runs a test, so that ending the test ends only that goroutine.
func runDockerMissing(require bool, cause error) *endingTB {
	tb := &endingTB{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		dockerMissing(tb, require, cause)
	}()
	<-done
	return tb
}

var errNoDaemon = errors.New("cannot connect to the Docker daemon")

func TestDockerMissingSkipsByDefault(t *testing.T) {
	tb := runDockerMissing(false, errNoDaemon)
	assert.True(t, tb.skipped, "the test was not skipped")
	assert.False(t, tb.failed, "the test failed")
	assert.Contains(t, tb.message, errNoDaemon.Error())
}

func TestDockerMissingFailsWhenRequired(t *testing.T) {
	tb := runDockerMissing(true, errNoDaemon)
	assert.True(t, tb.failed, "the test did not fail")
	assert.False(t, tb.skipped, "the test was skipped")
	assert.Contains(t, tb.message, "GRAY_REQUIRE_DOCKER")
	assert.Contains(t, tb.message, errNoDaemon.Error())
}

// CI sets GRAY_REQUIRE_DOCKER=1 by this name and value.
func TestDockerRequired(t *testing.T) {
	for _, c := range []struct {
		value string
		want  bool
	}{
		{"", false},
		{"0", false},
		{"1", true},
	} {
		t.Run(fmt.Sprintf("%q", c.value), func(t *testing.T) {
			t.Setenv("GRAY_REQUIRE_DOCKER", c.value)
			assert.Equal(t, c.want, dockerRequired())
		})
	}
}
