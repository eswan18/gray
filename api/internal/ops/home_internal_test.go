package ops

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The home takes no filter turn: with the caller's one turn held, Home
// still answers. Were it to wait for the turn it would be BUSY after the
// limiter's 2 seconds; the 30-second context only bounds a hang.
func TestHomeTakesNoFilterTurn(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	release, err := env.o.limiter().acquire(context.Background(), env.a)
	require.NoError(t, err)
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err = env.o.Home(ctx, env.a)
	require.NoError(t, err)
}
