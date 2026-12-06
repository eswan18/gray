package testdb

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/url"
	"testing"
	"time"

	tcexec "github.com/testcontainers/testcontainers-go/exec"
)

// Postgres's own client programs (pg_dump, pg_restore, psql) and the shells
// that run them are in the container every database of the binary lives
// in, postgres:18-alpine. These run them there, as the nightly backup's
// tests do (internal/dbtest's backup_test.go).

// containerTimeout bounds each command a test runs in the container.
const containerTimeout = 2 * time.Minute

// InContainer runs cmd in the container as user, a uid such as "1001" ("0"
// for root), with env (NAME=value entries) added to the container's own
// environment. It returns the command's exit status and everything it
// wrote, standard output and standard error together. Failing to run it at
// all fails the test.
func (db *DB) InContainer(t testing.TB, user string, env []string, cmd ...string) (int, string) {
	t.Helper()
	c := getCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), containerTimeout)
	defer cancel()
	code, out, err := c.ctr.Exec(ctx, cmd, tcexec.WithUser(user), tcexec.WithEnv(env), tcexec.Multiplexed())
	if err != nil {
		t.Fatalf("testdb: run %s in the container: %v", cmd[0], err)
	}
	var b bytes.Buffer
	if _, err := io.Copy(&b, out); err != nil {
		t.Fatalf("testdb: read the output of %s: %v", cmd[0], err)
	}
	return code, b.String()
}

// CopyIn writes content to path in the container, with mode, owned by
// root.
func (db *DB) CopyIn(t testing.TB, path string, content []byte, mode int64) {
	t.Helper()
	c := getCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), containerTimeout)
	defer cancel()
	if err := c.ctr.CopyToContainer(ctx, content, path, mode); err != nil {
		t.Fatalf("testdb: write %s in the container: %v", path, err)
	}
}

// ReadFile is the contents of path in the container.
func (db *DB) ReadFile(t testing.TB, path string) []byte {
	t.Helper()
	c := getCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), containerTimeout)
	defer cancel()
	r, err := c.ctr.CopyFileFromContainer(ctx, path)
	if err != nil {
		t.Fatalf("testdb: read %s in the container: %v", path, err)
	}
	defer func() { _ = r.Close() }()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("testdb: read %s in the container: %v", path, err)
	}
	return data
}

// OwnerURLInContainer is OwnerURL as a program in the container reaches the
// same database: at the container's own network address and Postgres's
// port, where the server asks for the password. (The image's pg_hba.conf
// trusts the loopback address, which would let a wrong password in.)
func (db *DB) OwnerURLInContainer(t testing.TB) string {
	t.Helper()
	c := getCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), containerTimeout)
	defer cancel()
	ip, err := c.ctr.ContainerIP(ctx)
	if err != nil || ip == "" {
		t.Fatalf("testdb: the container's address: %q, %v", ip, err)
	}
	u, err := url.Parse(db.OwnerURL)
	if err != nil {
		t.Fatalf("testdb: parse the owner's URL: %v", err)
	}
	u.Host = net.JoinHostPort(ip, "5432")
	return u.String()
}

// ConnectApp sets AppURL and App, connecting as gray_app, on a database
// whose schema came from elsewhere than the migrations, such as a restore
// of a dump into an Unmigrated database. Roles belong to the cluster, so
// gray_app is the one the migrations of an earlier database created, with
// the binary's password.
func (db *DB) ConnectApp(t testing.TB) {
	t.Helper()
	c := getCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), containerTimeout)
	defer cancel()
	if err := enableAppLogin(ctx, db.Owner, c.appPassword); err != nil {
		t.Fatalf("testdb: %v (gray_app exists once a database of this binary is migrated)", err)
	}
	db.AppURL = c.url(appRole, c.appPassword, db.name)
	db.App = connect(t, ctx, db.AppURL, appRole)
}
