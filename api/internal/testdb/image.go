package testdb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
	"github.com/testcontainers/testcontainers-go"
)

// startPostgres starts the cluster's container with run. When Docker
// answers that the image does not exist, it pulls the image with pull and
// runs once more. Any other error, and a second answer that the image does
// not exist, is returned as run gave it.
//
// The image can be missing at the create although Testcontainers found it
// a moment before, or has just pulled it. go test runs several test
// binaries at once, each starting its own container, so on a machine that
// has never pulled the image one binary's create can race another's pull:
// in CI, every test of internal/api once failed with "No such image" while
// the packages around it started theirs. Testcontainers pulls only when
// its inspect finds no image, and reads a pull's progress to its end
// without looking for the error a failed pull reports there, so it cannot
// tell either case from a pull that worked. CI pulls the image before the
// tests (TestCIPullsTheImageFirst); this covers everywhere else.
func startPostgres[C any](ctx context.Context, run func(context.Context) (C, error), pull func(context.Context) error) (C, error) {
	ctr, err := run(ctx)
	if err == nil || !imageMissing(err) {
		return ctr, err
	}
	fmt.Fprintf(os.Stderr, "testdb: %v; pulling %s and starting it once more\n", err, image)
	if pullErr := pull(ctx); pullErr != nil {
		return ctr, fmt.Errorf("%w; then %w", err, pullErr)
	}
	return run(ctx)
}

// imageMissing reports whether err is Docker's answer that the image does
// not exist: a not-found error that names it.
func imageMissing(err error) bool {
	return cerrdefs.IsNotFound(err) && strings.Contains(err.Error(), "No such image: "+image)
}

// imagePuller is the part of Docker's client that pullImage uses.
type imagePuller interface {
	ImagePull(ctx context.Context, ref string, options client.ImagePullOptions) (client.ImagePullResponse, error)
}

// pullImage pulls the image and waits for the pull to end. It fails on an
// error the daemon reports in the pull's progress, as well as on one it
// answers the request with.
func pullImage(ctx context.Context, docker imagePuller) error {
	pull, err := docker.ImagePull(ctx, image, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pull %s: %w", image, err)
	}
	if err := pull.Wait(ctx); err != nil {
		return fmt.Errorf("pull %s: %w", image, err)
	}
	return nil
}

// pullWithDocker is pullImage through the Docker host Testcontainers
// starts containers on.
func pullWithDocker(ctx context.Context) (err error) {
	docker, err := testcontainers.NewDockerClientWithOpts(ctx)
	if err != nil {
		return fmt.Errorf("connect to docker: %w", err)
	}
	defer func() { err = errors.Join(err, docker.Close()) }()
	return pullImage(ctx, docker)
}
