package clitest

import (
	"os"
	"os/exec"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
)

// probeParallel runs TestParallelProbe, in a child process of this test
// binary.
const probeParallel = "GRAY_CLITEST_PROBE_PARALLEL"

// TestParallelProbe is a test that calls t.Parallel and then New; it runs
// only as TestAParallelTestIsRefused's child.
func TestParallelProbe(t *testing.T) {
	if os.Getenv(probeParallel) != "1" {
		t.Skip("run by TestAParallelTestIsRefused")
	}
	t.Parallel()
	New(t)
	t.Error("New let a parallel test through")
}

// TestAParallelTestIsRefused: a test that uses the harness and runs in
// parallel fails at once, before any server or database is started.
func TestAParallelTestIsRefused(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestParallelProbe$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), probeParallel+"=1")
	out, err := cmd.CombinedOutput()
	require.Error(t, err, "%s", out)
	assert.Contains(t, string(out), errParallel)
	assert.NotContains(t, string(out), "New let a parallel test through")
	assert.NotContains(t, string(out), "the server is ready", "nothing was started")
}

// TestOwnRowsAreTheUsersOnly: OwnCount and OwnTaskTitles see one user's
// rows, whatever else the shared database holds.
func TestOwnRowsAreTheUsersOnly(t *testing.T) {
	alice := New(t)
	bob := alice.Machine(t)
	aliceSub, bobSub := idptest.NewSub(), idptest.NewSub()
	alice.Login(t, aliceSub, "alice")
	bob.Login(t, bobSub, "bob")
	alice.SeedTask(t, alice.UserID(t, aliceSub), uuid.New(), "alice 1")
	alice.SeedTask(t, alice.UserID(t, aliceSub), uuid.New(), "alice 2")
	bob.SeedTask(t, bob.UserID(t, bobSub), uuid.New(), "bob 1")

	assert.Equal(t, 2, alice.OwnCount(t, aliceSub, "gray.tasks"))
	assert.Equal(t, 1, bob.OwnCount(t, bobSub, "gray.tasks"))
	assert.Equal(t, []string{"alice 1", "alice 2"}, alice.OwnTaskTitles(t, aliceSub))
	assert.Equal(t, []string{"bob 1"}, bob.OwnTaskTitles(t, bobSub))
	assert.Equal(t, 1, alice.OwnCount(t, aliceSub, "gray.users"))
	assert.Equal(t, 1, alice.OwnCount(t, aliceSub, "gray.projects"), "the personal project")
	assert.Zero(t, alice.OwnCount(t, idptest.NewSub(), "gray.tasks"), "a user who never signed in has none")
}
