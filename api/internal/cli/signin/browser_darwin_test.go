package signin

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenIsTheSystemsOwn(t *testing.T) {
	assert.Equal(t, "/usr/bin/open", openProgram)
	info, err := os.Stat(openProgram)
	require.NoError(t, err)
	assert.True(t, info.Mode().IsRegular())
	assert.Error(t, OpenBrowser("-a Terminal"), "an option is refused before anything runs")
}
