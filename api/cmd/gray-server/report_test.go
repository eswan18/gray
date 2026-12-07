package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/report/reporttest"
)

// The DSN comes from SENTRY_DSN or the file SENTRY_DSN_FILE names; with
// neither, an unreadable file or a DSN that does not parse, reporting is
// off and the server starts anyway. The reason never quotes the value.
func TestNewReporter(t *testing.T) {
	in := reporttest.New(t)
	on := func(cfg config.Config) {
		t.Helper()
		r, why := newReporter(cfg)
		require.True(t, r.On(), why)
		assert.Empty(t, why)
		r.Close(context.Background())
	}
	off := func(cfg config.Config, reason string) {
		t.Helper()
		r, why := newReporter(cfg)
		assert.False(t, r.On())
		assert.Equal(t, reason, why)
		assert.NotContains(t, why, in.Key())
	}

	off(config.Config{}, "neither SENTRY_DSN nor SENTRY_DSN_FILE is set")
	on(config.Config{SentryDSN: in.DSN()})

	dir := t.TempDir()
	file := filepath.Join(dir, "SENTRY_DSN")
	require.NoError(t, os.WriteFile(file, []byte(in.DSN()+"\n"), 0o600))
	on(config.Config{SentryDSNFile: file})

	off(config.Config{SentryDSNFile: filepath.Join(dir, "missing")}, "SENTRY_DSN_FILE names a file that cannot be read")
	off(config.Config{SentryDSNFile: dir}, "SENTRY_DSN_FILE names a file that cannot be read")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	off(config.Config{SentryDSNFile: file}, "SENTRY_DSN_FILE names an empty file")
	require.NoError(t, os.WriteFile(file, []byte("nonsense\n"), 0o600))
	off(config.Config{SentryDSNFile: file}, "SENTRY_DSN_FILE is not a Sentry DSN: not a Sentry DSN of the form https://KEY@HOST/PROJECT")
	off(config.Config{SentryDSN: "http://" + in.Key() + "@sentry.example.com/1"}, "SENTRY_DSN is not a Sentry DSN: a Sentry DSN must be https")
}
