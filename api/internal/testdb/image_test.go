package testdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// fakeDaemon is a Docker daemon on a loopback port that answers with
// handler, and Docker's own client talking to it, so that the client's
// errors are typed as they are against a real daemon.
func fakeDaemon(t *testing.T, handler http.HandlerFunc) *client.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	docker, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.54"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = docker.Close() })
	return docker
}

// createError is the error a container's create gets from a daemon that
// answers it with status and message, wrapped as postgres.Run wraps it.
func createError(t *testing.T, status int, message string) error {
	t.Helper()
	docker := fakeDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		assert.True(t, strings.HasSuffix(r.URL.Path, "/containers/create"), "the client asked for %s", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
	})
	_, err := docker.ContainerCreate(context.Background(), client.ContainerCreateOptions{Image: image})
	require.Error(t, err)
	return fmt.Errorf("run postgres: generic container: create container: container create: %w", err)
}

// The start pulls the image and runs once more when, and only when, Docker
// answers that the image does not exist; never a third time.
func TestStartPostgresPullsAndRunsOnceMoreOnlyWhenTheImageIsMissing(t *testing.T) {
	missing := createError(t, http.StatusNotFound, "No such image: "+image)
	assert.Equal(t, "run postgres: generic container: create container: container create: "+
		"Error response from daemon: No such image: postgres:18-alpine", missing.Error(),
		"the error CI's Go job reported")
	missingAgain := createError(t, http.StatusNotFound, "No such image: "+image)
	errPull := errors.New("toomanyrequests")

	for _, c := range []struct {
		name string
		// runs is what each run returns, in turn: nil for a start.
		runs      []error
		pull      error
		wantPulls int
		// wantErr is every error the start's must be (errors.Is), none for
		// a start; notErr one it must not be.
		wantErr []error
		notErr  error
	}{
		{name: "a start that works", runs: []error{nil}},
		{name: "a missing image, then a start that works", runs: []error{missing, nil}, wantPulls: 1},
		{name: "a missing image twice", runs: []error{missing, missingAgain}, wantPulls: 1,
			wantErr: []error{missingAgain}, notErr: missing},
		{name: "a missing image, then a pull that fails", runs: []error{missing}, pull: errPull, wantPulls: 1,
			wantErr: []error{missing, errPull}},
	} {
		t.Run(c.name, func(t *testing.T) {
			runs, pulls := 0, 0
			ctr, err := startPostgres(context.Background(),
				func(context.Context) (string, error) {
					runs++
					require.LessOrEqual(t, runs, len(c.runs), "a run more than the case has")
					if err := c.runs[runs-1]; err != nil {
						return "", err
					}
					return "started", nil
				},
				func(context.Context) error {
					pulls++
					return c.pull
				})
			assert.Equal(t, len(c.runs), runs, "runs")
			assert.Equal(t, c.wantPulls, pulls, "pulls")
			if c.wantErr == nil {
				require.NoError(t, err)
				assert.Equal(t, "started", ctr)
				return
			}
			for _, want := range c.wantErr {
				assert.ErrorIs(t, err, want)
			}
			if c.notErr != nil {
				assert.NotErrorIs(t, err, c.notErr)
			}
		})
	}

	// Anything else is returned as it is, with no pull and no second run.
	for name, runErr := range map[string]error{
		"another thing not found":           createError(t, http.StatusNotFound, "No such container: 0123abcd"),
		"another image missing":             createError(t, http.StatusNotFound, "No such image: testcontainers/ryuk:0.14.0"),
		"the words, in a server error":      createError(t, http.StatusInternalServerError, "No such image: "+image),
		"the words, in an error of no kind": errors.New(missing.Error()),
		"a start that times out":            fmt.Errorf("run postgres: wait until ready: %w", context.DeadlineExceeded),
	} {
		t.Run(name, func(t *testing.T) {
			runs, pulls := 0, 0
			_, err := startPostgres(context.Background(),
				func(context.Context) (string, error) { runs++; return "", runErr },
				func(context.Context) error { pulls++; return nil })
			assert.Equal(t, 1, runs, "runs")
			assert.Zero(t, pulls, "pulls")
			assert.Same(t, runErr, err)
		})
	}
}

// The pull asks for the image by its tag and fails on an error the daemon
// reports in the pull's progress, after answering 200, as well as on one
// it answers with. Testcontainers' own pull reads that progress to its end
// and ignores what it says.
func TestPullImageFailsOnAnyErrorTheDaemonReports(t *testing.T) {
	const started = `{"status":"Pulling from library/postgres","id":"18-alpine"}` + "\n"
	for _, c := range []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{name: "a pull that works", status: http.StatusOK,
			body: started + `{"status":"Status: Downloaded newer image for postgres:18-alpine"}` + "\n"},
		{name: "a pull that fails once it has begun", status: http.StatusOK,
			body:    started + `{"errorDetail":{"message":"toomanyrequests: rate limit"},"error":"toomanyrequests: rate limit"}` + "\n",
			wantErr: "pull postgres:18-alpine: toomanyrequests: rate limit"},
		{name: "a pull refused", status: http.StatusNotFound,
			body:    `{"message":"pull access denied for postgres"}`,
			wantErr: "pull postgres:18-alpine: Error response from daemon: pull access denied for postgres"},
	} {
		t.Run(c.name, func(t *testing.T) {
			asked := make(chan url.Values, 1)
			docker := fakeDaemon(t, func(w http.ResponseWriter, r *http.Request) {
				if assert.True(t, r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/images/create"),
					"the client asked for %s %s", r.Method, r.URL.Path) {
					asked <- r.URL.Query()
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			})
			err := pullImage(context.Background(), docker)
			query := <-asked
			assert.Equal(t, "docker.io/library/postgres", query.Get("fromImage"))
			assert.Equal(t, "18-alpine", query.Get("tag"))
			if c.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, c.wantErr)
			}
		})
	}
}

// CI pulls the image once, before any test binary starts a container from
// it: in every job, each go test step that needs Docker (it sets
// GRAY_REQUIRE_DOCKER to 1) comes after a step that pulls this very image.
func TestCIPullsTheImageFirst(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "pr-checks.yml"))
	require.NoError(t, err)
	var wf struct {
		Jobs map[string]struct {
			Name  string            `yaml:"name"`
			Env   map[string]string `yaml:"env"`
			Steps []struct {
				Name string            `yaml:"name"`
				Run  string            `yaml:"run"`
				Env  map[string]string `yaml:"env"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &wf))

	pull := regexp.MustCompile(`(?m)^\s*docker pull (--quiet )?` + regexp.QuoteMeta(image) + `( |$)`)
	var withDB []string
	for _, job := range wf.Jobs {
		pulled := false
		for _, s := range job.Steps {
			if pull.MatchString(s.Run) {
				pulled = true
			}
			needsDocker := s.Env[requireDockerEnv] == "1" || job.Env[requireDockerEnv] == "1"
			if !strings.Contains(s.Run, "go test") || !needsDocker {
				continue
			}
			if !slices.Contains(withDB, job.Name) {
				withDB = append(withDB, job.Name)
			}
			assert.True(t, pulled, "the %s job's step %q runs the database tests before any step pulls %s",
				job.Name, s.Name, image)
		}
	}
	// The jobs that run them: the Go tests and the web app's end-to-end
	// suite, every shard of each. CLI's are the command-line client's alone.
	assert.ElementsMatch(t, []string{"Go tests (${{ matrix.name }})", "Web end to end (${{ matrix.name }})"}, withDB)
}

// The container's start is tried twice at most: once more when the first
// try fails, whatever it failed with (a timeout under load, most often),
// each try under a context of its own, ended when the try ends, and what
// a failed try left is removed. Each failure is said, with how long the
// try took.
func TestStartIsTriedOnceMoreWhenItFails(t *testing.T) {
	errSlow := fmt.Errorf("run postgres: wait until ready: %w", context.DeadlineExceeded)
	errReaper := errors.New("reaper: context deadline exceeded")
	for _, c := range []struct {
		name        string
		tries       []error // what each try returns, in turn: nil for a start
		wantRemoved []string
		wantErr     []error
		wantLog     []string
	}{
		{name: "a start that works", tries: []error{nil}},
		{name: "a failure, then a start that works", tries: []error{errSlow, nil}, wantRemoved: []string{"try 1"},
			wantLog: []string{"try 1 of 2 at starting " + image + " failed after", errSlow.Error(), "started on the second try"}},
		{name: "two failures", tries: []error{errReaper, errSlow}, wantRemoved: []string{"try 1", "try 2"},
			wantErr: []error{errReaper, errSlow},
			wantLog: []string{"try 1 of 2", errReaper.Error(), "try 2 of 2", errSlow.Error()}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var ctxs []context.Context
			var removed []string
			var log strings.Builder
			parent, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctr, err := startTwice(parent, &log, time.Hour,
				func(ctx context.Context) (string, error) {
					for i, earlier := range ctxs {
						assert.Error(t, earlier.Err(), "try %d's context did not end with it", i+1)
					}
					require.NoError(t, ctx.Err(), "a try began with its context ended")
					deadline, ok := ctx.Deadline()
					assert.True(t, ok && time.Until(deadline) > 59*time.Minute, "a try has the whole of its time")
					ctxs = append(ctxs, ctx)
					require.LessOrEqual(t, len(ctxs), len(c.tries), "a try more than the case has")
					return fmt.Sprintf("try %d", len(ctxs)), c.tries[len(ctxs)-1]
				},
				func(ctr string) { removed = append(removed, ctr) })
			assert.Len(t, ctxs, len(c.tries), "tries")
			assert.Equal(t, c.wantRemoved, removed, "removed")
			for _, want := range c.wantLog {
				assert.Contains(t, log.String(), want)
			}
			if c.wantErr == nil {
				require.NoError(t, err)
				assert.Equal(t, fmt.Sprintf("try %d", len(c.tries)), ctr)
				if len(c.tries) == 1 {
					assert.Empty(t, log.String(), "a start that works says nothing")
				}
				return
			}
			for _, want := range c.wantErr {
				assert.ErrorIs(t, err, want)
			}
			assert.Empty(t, ctr, "no container is returned for two failures")
		})
	}
	removeContainer(nil) // a try that created no container leaves nothing to remove
}
