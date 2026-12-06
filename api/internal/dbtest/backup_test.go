package dbtest

import (
	"bufio"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/schemacheck"
	"github.com/eswan18/gray/api/internal/testdb"
)

// The nightly backup's two scripts, read from production's CronJob
// (k8s/prod/backup-cronjob.yaml) exactly as Kubernetes runs them
// (internal/deploytest's TestBackupScriptsSurviveKubernetesExpansion), run
// in the test container, postgres:18-alpine: the image the dump container
// runs, and the busybox sh of Alpine the upload container's image runs.
// They run as user 1001, as in the cluster. The restore follows the
// runbook (docs/deploy-runbook.md, "Proving a dump restores"), with its own
// after-restore.sql and check.sql.

// restoreFlags are pg_restore's flags in the runbook's restore, which
// TestBackupRestoresFaithfully holds the runbook to.
const restoreFlags = "--no-owner --exit-on-error --single-transaction"

// repoFile is the contents of path, relative to the repository's root.
func repoFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", path))
	require.NoError(t, err)
	return data
}

// backupStep is one of the backup's containers, as the manifest gives it.
type backupStep struct {
	shell, script string
	env           map[string]string
}

// backupSteps reads the CronJob's two containers: the init container
// backup-dump and the container backup-upload.
func backupSteps(t *testing.T) (dump, upload backupStep) {
	t.Helper()
	var cj map[string]any
	require.NoError(t, yaml.Unmarshal(repoFile(t, "k8s/prod/backup-cronjob.yaml"), &cj))
	at := func(o any, path ...string) any {
		for _, k := range path {
			m, ok := o.(map[string]any)
			require.True(t, ok, "the CronJob has no %s", k)
			o = m[k]
		}
		return o
	}
	spec := at(cj, "spec", "jobTemplate", "spec", "template", "spec")
	step := func(key, name string) backupStep {
		list, _ := at(spec, key).([]any)
		require.Len(t, list, 1, key)
		c, _ := list[0].(map[string]any)
		require.Equal(t, name, c["name"])
		cmd, _ := c["command"].([]any)
		require.Len(t, cmd, 3, "%s's command is [shell, -c, script]", name)
		s := backupStep{shell: cmd[0].(string), script: cmd[2].(string), env: map[string]string{}}
		entries, _ := c["env"].([]any)
		for _, e := range entries {
			s.env[at(e, "name").(string)] = at(e, "value").(string)
		}
		return s
	}
	return step("initContainers", "backup-dump"), step("containers", "backup-upload")
}

// runbookSQL is the runbook's SQL block whose first line names file, as
// "-- <file>: ...".
func runbookSQL(t *testing.T, file string) string {
	t.Helper()
	var block []string
	in, found := false, false
	sc := bufio.NewScanner(strings.NewReader(string(repoFile(t, "docs/deploy-runbook.md"))))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case !in && strings.TrimSpace(line) == "```sql":
			in, block = true, nil
		case in && strings.TrimSpace(line) == "```":
			in = false
			if len(block) > 0 && strings.HasPrefix(block[0], "-- "+file+":") {
				require.False(t, found, "two blocks name %s", file)
				found = true
				return strings.Join(block, "\n") + "\n"
			}
		case in:
			block = append(block, strings.TrimLeft(line, " "))
		}
	}
	require.NoError(t, sc.Err())
	require.True(t, found, "docs/deploy-runbook.md has no SQL block naming %s", file)
	return ""
}

// sandbox is a directory of the test's own in the container, owned by user
// 1001, as the pod's volumes are writable by it: work/ the backup's volume,
// secret/ the connection string's, and stubs/ for stand-in programs.
type sandbox struct {
	db  *testdb.DB
	dir string
}

func newSandbox(t *testing.T, db *testdb.DB) sandbox {
	t.Helper()
	b := make([]byte, 8)
	_, err := rand.Read(b)
	require.NoError(t, err)
	s := sandbox{db: db, dir: "/tmp/backup-" + hex.EncodeToString(b)}
	s.root(t, "mkdir -p "+s.dir+"/work "+s.dir+"/secret "+s.dir+"/stubs && chown -R 1001 "+s.dir+" && chmod -R 700 "+s.dir)
	t.Cleanup(func() { s.root(t, "rm -rf "+s.dir) })
	return s
}

// root runs command as root.
func (s sandbox) root(t *testing.T, command string) {
	t.Helper()
	code, out := s.db.InContainer(t, "0", nil, "sh", "-c", command)
	require.Zero(t, code, "%s: %s", command, out)
}

// path is name inside the sandbox.
func (s sandbox) path(name string) string { return s.dir + "/" + name }

// put writes content to name in the sandbox, owned by 1001, with mode.
func (s sandbox) put(t *testing.T, name, content string, mode int64) {
	t.Helper()
	s.db.CopyIn(t, s.path(name), []byte(content), mode)
	s.root(t, "chown 1001 "+s.path(name))
}

// exists reports whether name exists in the sandbox.
func (s sandbox) exists(t *testing.T, name string) bool {
	t.Helper()
	code, _ := s.db.InContainer(t, "1001", nil, "test", "-e", s.path(name))
	return code == 0
}

// run runs step's script as 1001, with the manifest's environment, the
// paths of the pod's volumes moved into the sandbox, and extra over it; when
// stubs is set, the sandbox's stubs/ comes first on PATH.
func (s sandbox) run(t *testing.T, step backupStep, stubs bool, extra map[string]string) (int, string) {
	t.Helper()
	env := map[string]string{}
	for k, v := range step.env {
		env[k] = v
	}
	require.Contains(t, env, "BACKUP_DIR")
	env["BACKUP_DIR"] = s.path("work")
	if _, ok := env["DATABASE_URL_FILE"]; ok {
		env["DATABASE_URL_FILE"] = s.path("secret/DATABASE_URL")
	}
	if stubs {
		env["PATH"] = s.path("stubs") + ":/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	for k, v := range extra {
		env[k] = v
	}
	var list []string
	for k, v := range env {
		list = append(list, k+"="+v)
	}
	return s.db.InContainer(t, "1001", list, step.shell, "-c", step.script)
}

// sh runs a command as 1001 with sh -c, and requires it to succeed.
func (s sandbox) sh(t *testing.T, command string) string {
	t.Helper()
	code, out := s.db.InContainer(t, "1001", nil, "sh", "-c", command)
	require.Zero(t, code, "%s\n%s", command, out)
	return out
}

// shellQuote is s quoted for sh.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// The line each step ends with: one level=INFO line on success; one
// level=ERROR line, from its exit trap, on any failure.
var (
	dumpedLine   = regexp.MustCompile(`^time=\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ level=INFO msg="backup: dumped" object=(\S+) bytes=(\d+)$`)
	uploadedLine = regexp.MustCompile(`^time=\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ level=INFO msg="backup: uploaded" object=(\S+) bytes=(\d+)$`)
	failedLine   = regexp.MustCompile(`^time=\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ level=ERROR msg="backup: (dump|upload) failed" exit_status=(\d+)$`)
)

// levelLines are the lines of out that say level=.
func levelLines(out string) []string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "level=") {
			lines = append(lines, line)
		}
	}
	return lines
}

// requireSucceeded requires code 0 and exactly one level line, matching
// want, and returns its submatches.
func requireSucceeded(t *testing.T, code int, out string, want *regexp.Regexp) []string {
	t.Helper()
	require.Zero(t, code, out)
	lines := levelLines(out)
	require.Len(t, lines, 1, out)
	m := want.FindStringSubmatch(lines[0])
	require.NotNil(t, m, "the success line: %q", lines[0])
	return m
}

// requireFailedOnce requires a non-zero code and exactly one level line:
// step's failure, giving that code.
func requireFailedOnce(t *testing.T, code int, out, step string) {
	t.Helper()
	require.NotZero(t, code, out)
	lines := levelLines(out)
	require.Len(t, lines, 1, "one level= line, from the exit trap:\n%s", out)
	m := failedLine.FindStringSubmatch(lines[0])
	require.NotNil(t, m, "the failure line: %q", lines[0])
	assert.Equal(t, step, m[1])
	assert.Equal(t, strconv.Itoa(code), m[2])
}

// randomPassword is a password made now: none may be written in a test.
func randomPassword(t *testing.T) string {
	t.Helper()
	b := make([]byte, 12)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return "Pw" + hex.EncodeToString(b)
}

// dumpInto runs the dump step against db's owner address, in a new
// sandbox, and returns the sandbox and the dump's object name.
func dumpInto(t *testing.T, db *testdb.DB, dump backupStep) (sandbox, string) {
	t.Helper()
	s := newSandbox(t, db)
	// A trailing newline, as a file a person wrote would have.
	s.put(t, "secret/DATABASE_URL", db.OwnerURLInContainer(t)+"\n", 0o400)
	code, out := s.run(t, dump, false, nil)
	m := requireSucceeded(t, code, out, dumpedLine)
	return s, m[1]
}

// restore runs pg_restore with flags into target, as the owner, and returns
// its exit status and output.
func (s sandbox) restore(t *testing.T, target *testdb.DB, flags string) (int, string) {
	t.Helper()
	return s.db.InContainer(t, "1001", nil, "sh", "-c",
		"pg_restore "+flags+" --dbname="+shellQuote(target.OwnerURLInContainer(t))+" "+s.path("work/gray.dump"))
}

// psqlFile runs file from the sandbox on db, as the owner, with psql's
// flags, and returns what it printed.
func (s sandbox) psqlFile(t *testing.T, db *testdb.DB, flags, file string) string {
	t.Helper()
	return s.sh(t, "psql -X "+flags+" -v ON_ERROR_STOP=1 --dbname="+shellQuote(db.OwnerURLInContainer(t))+" -f "+s.path(file))
}

// schemaOnly is pg_dump's schema of db, without the \restrict lines, whose
// key is new every run.
func (s sandbox) schemaOnly(t *testing.T, db *testdb.DB) string {
	t.Helper()
	out := s.sh(t, "pg_dump --schema-only --dbname="+shellQuote(db.OwnerURLInContainer(t)))
	var keep []string
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, `\restrict `) && !strings.HasPrefix(line, `\unrestrict `) {
			keep = append(keep, line)
		}
	}
	return strings.Join(keep, "\n")
}

// datacl is db's own privileges, which a dump of its contents does not
// carry and after-restore.sql restores.
func datacl(t *testing.T, db *testdb.DB) string {
	t.Helper()
	var acl string
	require.NoError(t, db.Owner.QueryRow(context.Background(),
		`SELECT coalesce(datacl::text, 'default') FROM pg_database WHERE datname = current_database()`).Scan(&acl))
	return acl
}

// The backup's dump step, run as production runs it against a migrated
// database with rows in every table, makes an archive that the runbook's
// procedure restores into an empty database of the same cluster, as a
// branch of production gives it, to a faithful copy: the same rows, the
// same schema, owners, grants, policies and row security (pg_dump's whole
// schema, compared as text, and the runbook's check.sql), the same
// privileges on the database, and a copy the server's schema safety check
// passes and whose policies hold. The controls show why the restore is
// done so: keeping owners fails for a role that is not a superuser, and
// without after-restore.sql the views keep the wrong owner, which the
// safety check refuses.
func TestBackupRestoresFaithfully(t *testing.T) {
	dump, _ := backupSteps(t)
	assert.Contains(t, string(repoFile(t, "docs/deploy-runbook.md")), "pg_restore "+restoreFlags+" --dbname=",
		"the runbook restores with the flags this test does")

	src := testdb.Fresh(t)
	a, b := newAccount(t, src), newAccount(t, src)
	_, err := execAs(t, src, a.user, `UPDATE gray.comments SET deleted_at = now() WHERE id = $1`, a.rows["comments"])
	require.NoError(t, err)
	_, err = execAs(t, src, b.user, `UPDATE gray.task_labels SET deleted_at = now() WHERE id = $1`, b.rows["task_labels"])
	require.NoError(t, err)

	s, object := dumpInto(t, src, dump)
	assert.Regexp(t, fmt.Sprintf(`^gray-prod-\d{8}T\d{6}Z-v%d\.dump$`, migrate.LatestVersion()), object)
	assert.Equal(t, object+"\n", string(src.ReadFile(t, s.path("work/object"))))
	archive := src.ReadFile(t, s.path("work/gray.dump"))
	sum := md5.Sum(archive)
	assert.Equal(t, base64.StdEncoding.EncodeToString(sum[:])+"\n", string(src.ReadFile(t, s.path("work/gray.dump.md5"))),
		"the MD5 the upload sends, which Cloud Storage checks the bytes against")
	assert.Equal(t, "-rw-------", strings.Fields(s.sh(t, "ls -l "+s.path("work/gray.dump")))[0], "only its owner reads the dump")

	s.put(t, "after-restore.sql", runbookSQL(t, "after-restore.sql"), 0o400)
	s.put(t, "check.sql", runbookSQL(t, "check.sql"), 0o400)
	want := s.psqlFile(t, src, "-At", "check.sql")
	for _, line := range []string{
		fmt.Sprintf("migration|%d dirty=false", migrate.LatestVersion()),
		"PUBLIC may create temporary objects|false",
		"rows gray.tasks|2 ", "rows gray.comments|2 ", "rows public.schema_migrations|1 ",
		"relation api.tasks v|gray_views ", "relation gray.tasks_computed v|gray_views ",
	} {
		assert.Contains(t, want, line, "check.sql prints what it is meant to")
	}
	for _, table := range grayTables {
		assert.Regexp(t, `(?m)^relation gray\.`+table+` r\|.* rls=true forced=true$`, want)
	}

	dst := testdb.Unmigrated(t)
	code, out := s.restore(t, dst, restoreFlags)
	require.Zero(t, code, out)
	assert.Empty(t, out)
	assert.Empty(t, s.psqlFile(t, dst, "-q", "after-restore.sql"))

	assert.Equal(t, want, s.psqlFile(t, dst, "-At", "check.sql"), "check.sql differs between the database and its copy")
	assert.Equal(t, s.schemaOnly(t, src), s.schemaOnly(t, dst), "pg_dump's schema differs between the database and its copy")
	assert.Equal(t, datacl(t, src), datacl(t, dst))
	dst.ConnectApp(t)
	require.NoError(t, schemacheck.Check(context.Background(), dst.App, migrate.LatestVersion()))
	var own, all int
	require.NoError(t, dst.AsUser(t, a.user, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT count(*) FROM gray.tasks`).Scan(&own)
	}))
	require.NoError(t, dst.Owner.QueryRow(context.Background(), `SELECT count(*) FROM gray.tasks`).Scan(&all))
	assert.Equal(t, []int{1, 2}, []int{own, all}, "in the copy, a user sees only their own task")

	t.Run("the control: a restore that keeps owners fails", func(t *testing.T) {
		code, out := s.restore(t, testdb.Unmigrated(t), "--exit-on-error --single-transaction")
		assert.NotZero(t, code)
		assert.Contains(t, out, "permission denied for schema")
	})
	t.Run("the control: without after-restore.sql the views are the owner's", func(t *testing.T) {
		bare := testdb.Unmigrated(t)
		code, out := s.restore(t, bare, restoreFlags)
		require.Zero(t, code, out)
		assert.NotEqual(t, want, s.psqlFile(t, bare, "-At", "check.sql"))
		bare.ConnectApp(t)
		err := schemacheck.Check(context.Background(), bare.App, migrate.LatestVersion())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "view: api.tasks is neither security_invoker nor owned by gray_views")
	})
}

// The dump step fails loudly and says nothing secret: every way it can
// fail ends with exactly one level=ERROR line, from its exit trap, giving
// its exit status, and never the password, even where libpq or a pg_dump
// that printed its whole connection string would.
func TestBackupDumpFailsLoudly(t *testing.T) {
	dump, _ := backupSteps(t)
	db := testdb.Fresh(t)
	url := db.OwnerURLInContainer(t)
	withPassword := func(password string) string {
		user, rest, _ := strings.Cut(strings.TrimPrefix(url, "postgres://"), ":")
		_, rest, _ = strings.Cut(rest, "@")
		return "postgres://" + user + ":" + password + "@" + rest
	}
	stub := "#!/bin/sh\n" +
		"case \"$STUB_PG_DUMP\" in\n" +
		"print) echo \"pg_dump: error: could not connect: $*\" >&2; exit 1 ;;\n" +
		"nothing) exit 0 ;;\n" +
		"garbage) for a; do case \"$a\" in --file=*) printf 'not an archive' >\"${a#--file=}\" ;; esac; done; exit 0 ;;\n" +
		"esac\n"
	secret := randomPassword(t)
	for _, c := range []struct {
		name, file, stub string
		say              string // what the output must say
	}{
		{name: "no connection string", say: "No such file"},
		{name: "not a URL", file: "host=db password=" + secret + " dbname=gray", say: "it is not printed"},
		{name: "a pg_dump that prints its connection string", file: withPassword(secret), stub: "print", say: "[redacted]"},
		{name: "a malformed password, which libpq quotes", file: withPassword(secret + "%zz"), say: "invalid percent-encoded token: \"[redacted]\""},
		{name: "a wrong password", file: withPassword(secret), say: "password authentication failed"},
		{name: "pg_dump writes nothing", file: url, stub: "nothing", say: "pg_dump wrote nothing"},
		{name: "not an archive", file: url, stub: "garbage", say: "pg_restore: error"},
		{name: "no migration version", say: "the dump holds no migration version"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newSandbox(t, db)
			switch {
			case c.name == "no migration version":
				s.put(t, "secret/DATABASE_URL", testdb.Unmigrated(t).OwnerURLInContainer(t), 0o400)
			case c.file != "":
				s.put(t, "secret/DATABASE_URL", c.file, 0o400)
			}
			if c.stub != "" {
				s.put(t, "stubs/pg_dump", stub, 0o500)
			}
			code, out := s.run(t, dump, c.stub != "", map[string]string{"STUB_PG_DUMP": c.stub, "PGCONNECT_TIMEOUT": "5"})
			requireFailedOnce(t, code, out, "dump")
			assert.Contains(t, out, c.say)
			assert.NotContains(t, out, secret, "the password reached the log")
		})
	}
}

// The upload step, with curl replaced by a stand-in that records how it was
// called: it asks the metadata server for a token, hands it to curl on
// standard input and never as an argument, and creates the object in the
// manifest's bucket with one PUT that only creates (generation 0) and
// carries the dump's MD5. It deletes the dump whatever happens, and every
// failure ends with exactly one level=ERROR line.
func TestBackupUploadFailsLoudly(t *testing.T) {
	_, upload := backupSteps(t)
	bucket := upload.env["BUCKET"]
	require.NotEmpty(t, bucket)
	db := testdb.Fresh(t)
	const object = "gray-prod-20261206T060000Z-v14.dump"
	// A token made now, as passwords are: none may be written in a test.
	token := "stub-" + randomPassword(t)
	stub := "#!/bin/sh\n" +
		"dir=$(dirname \"$0\")\n" +
		"case \"$*\" in\n" +
		"*169.254.169.254*)\n" +
		"  printf '%s\\n' \"$@\" >\"$dir/metadata.args\"\n" +
		"  case \"$STUB_METADATA\" in\n" +
		"  fail) echo 'curl: (22) The requested URL returned error: 404' >&2; exit 22 ;;\n" +
		"  empty) echo '{\"error\":\"no token here\"}' ;;\n" +
		"  *) echo '{\"access_token\":\"" + token + "\",\"expires_in\":3599,\"token_type\":\"Bearer\"}' ;;\n" +
		"  esac ;;\n" +
		"*storage.googleapis.com*)\n" +
		"  printf '%s\\n' \"$@\" >\"$dir/upload.args\"\n" +
		"  cat >\"$dir/upload.config\"\n" +
		"  out=; prev=\n" +
		"  for a; do if [ \"$prev\" = --output ]; then out=$a; fi; prev=$a; done\n" +
		"  if [ \"$STUB_UPLOAD\" = fail ]; then\n" +
		"    printf '<Error><Code>PreconditionFailed</Code></Error>' >\"$out\"\n" +
		"    echo 'curl: (22) The requested URL returned error: 412' >&2; exit 22\n" +
		"  fi ;;\n" +
		"*) echo \"curl stub: an unexpected call: $*\" >&2; exit 99 ;;\n" +
		"esac\n"
	content := make([]byte, 5000)
	_, err := rand.Read(content)
	require.NoError(t, err)
	sum := md5.Sum(content)
	md5b64 := base64.StdEncoding.EncodeToString(sum[:])

	setUp := func(t *testing.T, withObject bool) sandbox {
		s := newSandbox(t, db)
		s.put(t, "stubs/curl", stub, 0o500)
		s.put(t, "work/gray.dump", string(content), 0o600)
		s.put(t, "work/gray.dump.md5", md5b64+"\n", 0o600)
		if withObject {
			s.put(t, "work/object", object+"\n", 0o600)
		}
		return s
	}
	read := func(t *testing.T, s sandbox, name string) string {
		return string(db.ReadFile(t, s.path(name)))
	}

	t.Run("an upload", func(t *testing.T) {
		s := setUp(t, true)
		code, out := s.run(t, upload, true, nil)
		m := requireSucceeded(t, code, out, uploadedLine)
		assert.Equal(t, "gs://"+bucket+"/"+object, m[1])
		assert.Equal(t, strconv.Itoa(len(content)), m[2])
		assert.False(t, s.exists(t, "work/gray.dump"), "the dump outlived the upload")

		metadata := read(t, s, "stubs/metadata.args")
		assert.Contains(t, metadata, "\nMetadata-Flavor: Google\n")
		assert.Contains(t, metadata, "\nhttp://169.254.169.254/computeMetadata/v1/instance/service-accounts/default/token\n")
		args := read(t, s, "stubs/upload.args")
		for _, want := range []string{"--config\n-\n", "--upload-file\n" + s.path("work/gray.dump") + "\n",
			"--header\nContent-MD5: " + md5b64 + "\n", "--header\nx-goog-if-generation-match: 0\n",
			"\nhttps://storage.googleapis.com/" + bucket + "/" + object + "\n"} {
			assert.Contains(t, args, want)
		}
		assert.NotContains(t, args, token, "the token was an argument")
		assert.NotContains(t, out, token, "the token reached the log")
		assert.Equal(t, `header = "Authorization: Bearer `+token+`"`+"\n", read(t, s, "stubs/upload.config"))
	})
	for _, c := range []struct {
		name   string
		object bool
		env    map[string]string
		say    string
	}{
		{name: "no object name", say: "No such file"},
		{name: "the metadata server fails", object: true, env: map[string]string{"STUB_METADATA": "fail"}, say: "error: 404"},
		{name: "no token", object: true, env: map[string]string{"STUB_METADATA": "empty"}, say: "the metadata server gave no access token"},
		{name: "Cloud Storage refuses", object: true, env: map[string]string{"STUB_UPLOAD": "fail"}, say: "<Error><Code>PreconditionFailed</Code></Error>\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := setUp(t, c.object)
			code, out := s.run(t, upload, true, c.env)
			requireFailedOnce(t, code, out, "upload")
			assert.Contains(t, out, c.say)
			assert.NotContains(t, out, token)
			assert.False(t, s.exists(t, "work/gray.dump"), "the dump outlived the upload")
			if c.env["STUB_UPLOAD"] == "" {
				assert.False(t, s.exists(t, "stubs/upload.args"), "it uploaded without a token")
			}
		})
	}
}
