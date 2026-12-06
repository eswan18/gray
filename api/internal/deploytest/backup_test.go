package deploytest

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The nightly backup (k8s/prod/backup-cronjob.yaml): a CronJob in
// production alone whose init container, backup-dump, runs pg_dump as the
// owner and whose container, backup-upload, puts the dump in a Cloud
// Storage bucket. internal/dbtest runs its scripts: against a real
// database, and the runbook's restore after them
// (TestBackupRestoresFaithfully), and down every way they fail
// (TestBackupDumpFailsLoudly, TestBackupUploadFailsLoudly).

// backupDumpName and backupUploadName are the backup's two containers. infra's
// log alert on gray-prod matches them by these names.
const (
	backupDumpName   = "backup-dump"
	backupUploadName = "backup-upload"
)

// GKE's maintenance window, in minutes after midnight UTC: 08:00 to 12:00
// (infra's maintenance_policy), when the cluster's one node may be
// upgraded.
const (
	maintenanceStart = 8 * 60
	maintenanceEnd   = 12 * 60
)

// backupCronJob is production's CronJob gray-backup.
func backupCronJob(t *testing.T) obj {
	t.Helper()
	return one(t, overlay(t, "prod"), "CronJob", "gray-backup")
}

// containerNamed is the one entry named name in o's pod spec list key
// ("containers" or "initContainers"), which must hold exactly one.
func containerNamed(t *testing.T, o obj, key, name string) map[string]any {
	t.Helper()
	list, _ := podSpec(t, o)[key].([]any)
	require.Len(t, list, 1, "%v %v must have exactly one of %s", o["kind"], get(o, "metadata", "name"), key)
	c, ok := list[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, name, c["name"])
	return c
}

// backupScript is a backup container's script: its command must be exactly
// [shell, -c, script], with no option that would trace it.
func backupScript(t *testing.T, c map[string]any, shell string) string {
	t.Helper()
	cmd, _ := c["command"].([]any)
	require.Len(t, cmd, 3, "%v: the command is [%s, -c, <script>]", c["name"], shell)
	require.Equal(t, shell, cmd[0], c["name"])
	require.Equal(t, "-c", cmd[1], "%v: no other shell option, -x above all", c["name"])
	assert.NotContains(t, c, "args", c["name"])
	script, ok := cmd[2].(string)
	require.True(t, ok)
	return script
}

// envOf is a container's env entries with a plain value, by name. It fails
// on an entry that reads a value from anywhere else.
func envOf(t *testing.T, c map[string]any) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, _ := c["env"].([]any)
	for _, e := range entries {
		name, _ := get(e, "name").(string)
		v, ok := get(e, "value").(string)
		require.True(t, ok, "%v: env %s has no plain value; nothing in the backup reads a Secret", c["name"], name)
		out[name] = v
	}
	return out
}

// Only production backs up. Staging's data is a copy, previews render the
// base alone, and the base holds no Job (bifrost's permissions allow none):
// so no CronJob, and no Job but the migrate hook, anywhere else.
func TestBackupIsProductionsAlone(t *testing.T) {
	prod := overlay(t, "prod")
	require.Len(t, all(prod, "CronJob"), 1)
	one(t, prod, "CronJob", "gray-backup")

	sets := map[string][]obj{"base": baseObjs(t), "staging": overlay(t, "staging"), "prod": prod,
		"preview": renderPreview(t, map[string]string{"APP_BASE_URL": "https://" + previewHost})}
	for name, objs := range sets {
		if name != "prod" {
			assert.Empty(t, all(objs, "CronJob"), name)
		}
		var jobs []string
		for _, j := range all(objs, "Job") {
			jobs = append(jobs, get(j, "metadata", "name").(string))
		}
		if name == "base" || name == "preview" {
			assert.Empty(t, jobs, name)
		} else {
			assert.Equal(t, []string{"gray-migrate"}, jobs, name)
		}
	}
}

// cronField is the values one field of a cron schedule matches, from lo to
// hi: a comma-separated list of *, a number or a range a-b, each with an
// optional step /n.
func cronField(field string, lo, hi int) ([]int, error) {
	matched := map[int]bool{}
	for _, item := range strings.Split(field, ",") {
		rng, step := item, 1
		if r, s, ok := strings.Cut(item, "/"); ok {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 {
				return nil, fmt.Errorf("step %q", s)
			}
			rng, step = r, n
		}
		from, to := lo, hi
		switch {
		case rng == "*":
		case strings.Contains(rng, "-"):
			a, b, _ := strings.Cut(rng, "-")
			var errA, errB error
			from, errA = strconv.Atoi(a)
			to, errB = strconv.Atoi(b)
			if errA != nil || errB != nil {
				return nil, fmt.Errorf("range %q", rng)
			}
		default:
			n, err := strconv.Atoi(rng)
			if err != nil {
				return nil, fmt.Errorf("value %q", rng)
			}
			from, to = n, n
			if step > 1 {
				to = hi // a/n is a-hi/n, as robfig/cron reads it
			}
		}
		if from < lo || to > hi || from > to {
			return nil, fmt.Errorf("%q is outside %d-%d", item, lo, hi)
		}
		for v := from; v <= to; v += step {
			matched[v] = true
		}
	}
	var out []int
	for v := range matched {
		out = append(out, v)
	}
	slices.Sort(out)
	return out, nil
}

// cronDailyRuns is the times of day, in minutes after midnight, at which a
// five-field schedule may run. The day fields can only make it run on fewer
// days, never more often in one. A macro such as @hourly or @every is
// refused, so that a schedule is always read field by field.
func cronDailyRuns(schedule string) ([]int, error) {
	fields := strings.Fields(schedule)
	if len(fields) != 5 {
		return nil, fmt.Errorf("%q has %d fields, not 5", schedule, len(fields))
	}
	minutes, err := cronField(fields[0], 0, 59)
	if err != nil {
		return nil, fmt.Errorf("minute: %w", err)
	}
	hours, err := cronField(fields[1], 0, 23)
	if err != nil {
		return nil, fmt.Errorf("hour: %w", err)
	}
	var runs []int
	for _, h := range hours {
		for _, m := range minutes {
			runs = append(runs, h*60+m)
		}
	}
	return runs, nil
}

// The backup runs at most once a day: it is the one periodic job that may
// touch the database, and anything more often keeps Neon's compute from
// suspending (k8s/CLAUDE.md). One run, at a fixed time in UTC, that ends,
// however late it starts and however long it runs, before GKE's maintenance
// window begins.
func TestBackupRunsAtMostOnceADay(t *testing.T) {
	for schedule, want := range map[string]int{
		"0 6 * * *": 1, "30 6 * * 1": 1, "0 6 1 * *": 1, "*/5 * * * *": 288, "0 6,18 * * *": 2,
		"0 */12 * * *": 2, "0 6-7 * * *": 2, "* 6 * * *": 60, "0 * * * *": 24, "5/30 6 * * *": 2,
	} {
		runs, err := cronDailyRuns(schedule)
		require.NoError(t, err, "the guard's own check of %q", schedule)
		require.Len(t, runs, want, "the guard's own check of %q", schedule)
	}
	for _, schedule := range []string{"@hourly", "@daily", "@every 24h", "0 6 * *", "60 6 * * *", "0 24 * * *",
		"0 6/0 * * *", "x 6 * * *"} {
		_, err := cronDailyRuns(schedule)
		require.Error(t, err, "the guard must refuse %q", schedule)
	}

	cj := backupCronJob(t)
	schedule, _ := get(cj, "spec", "schedule").(string)
	runs, err := cronDailyRuns(schedule)
	require.NoError(t, err, "schedule %q", schedule)
	require.Len(t, runs, 1, "schedule %q runs %d times a day; the backup may touch the database once", schedule, len(runs))
	assert.Equal(t, "Etc/UTC", get(cj, "spec", "timeZone"), "the schedule is read in UTC, whatever the controller's zone")

	late, _ := get(cj, "spec", "startingDeadlineSeconds").(int)
	deadline, _ := get(cj, "spec", "jobTemplate", "spec", "activeDeadlineSeconds").(int)
	require.Positive(t, late, "startingDeadlineSeconds")
	require.Positive(t, deadline, "activeDeadlineSeconds")
	start, end := runs[0], runs[0]+(late+deadline+59)/60
	for _, day := range []int{0, 24 * 60} { // the window of this day and of the next
		assert.False(t, start < maintenanceEnd+day && end > maintenanceStart+day,
			"a run from %02d:%02d to as late as %02d:%02d UTC overlaps the maintenance window",
			start/60, start%60, end/60%24, end%60)
	}
}

// One run at a time, never suspended, a bounded number of attempts each a
// fresh dump, a deadline over them all, a little history kept, under the
// migrate account, never the Service's, with every pod and container setting
// the migrate Job has.
func TestBackupJobSpec(t *testing.T) {
	cj := backupCronJob(t)
	assert.Equal(t, "Forbid", get(cj, "spec", "concurrencyPolicy"))
	assert.Equal(t, false, get(cj, "spec", "suspend"))
	assert.Equal(t, 3600, get(cj, "spec", "startingDeadlineSeconds"))
	assert.Equal(t, 3, get(cj, "spec", "successfulJobsHistoryLimit"))
	assert.Equal(t, 3, get(cj, "spec", "failedJobsHistoryLimit"))
	assert.Equal(t, 2, get(cj, "spec", "jobTemplate", "spec", "backoffLimit"))
	assert.Equal(t, 900, get(cj, "spec", "jobTemplate", "spec", "activeDeadlineSeconds"))

	spec := podSpec(t, cj)
	assert.Equal(t, "gray-prod-migrate-ksa", spec["serviceAccountName"])
	assert.Equal(t, "Never", spec["restartPolicy"])
	assertPodHardened(t, cj)

	labels, _ := get(cj, "spec", "jobTemplate", "spec", "template", "metadata", "labels").(map[string]any)
	assert.Equal(t, map[string]any{"app": "gray-backup"}, labels, "never app: gray, which the Service selects")

	for _, c := range []map[string]any{containerNamed(t, cj, "initContainers", backupDumpName),
		containerNamed(t, cj, "containers", backupUploadName)} {
		assert.Equal(t, appSecurityContext, c["securityContext"], c["name"])
		assert.Equal(t, map[string]any{"requests": map[string]any{"memory": "64Mi", "cpu": "5m"},
			"limits": map[string]any{"memory": "256Mi"}}, c["resources"], c["name"])
		assert.NotContains(t, c, "envFrom", c["name"])
	}
}

// The owner's connection string reaches the backup as the migrate Job gets
// it: a file from the class gray-prod-migrate, mounted read-only on the dump
// container alone and named in DATABASE_URL_FILE, never in the environment
// and never from a Kubernetes Secret. The dump sits in memory, in a volume
// of bounded size.
func TestBackupSecretIsAFileNotASecret(t *testing.T) {
	cj := backupCronJob(t)
	assert.Equal(t, []any{
		map[string]any{"name": "migrate-secrets", "csi": map[string]any{
			"driver": "secrets-store.csi.k8s.io", "readOnly": true,
			"volumeAttributes": map[string]any{"secretProviderClass": "gray-prod-migrate"},
		}},
		map[string]any{"name": "backup", "emptyDir": map[string]any{"medium": "Memory", "sizeLimit": "128Mi"}},
	}, podSpec(t, cj)["volumes"])

	dump := containerNamed(t, cj, "initContainers", backupDumpName)
	assert.Equal(t, []any{
		map[string]any{"name": "migrate-secrets", "mountPath": "/mnt/migrate", "readOnly": true},
		map[string]any{"name": "backup", "mountPath": "/backup"},
	}, dump["volumeMounts"])
	files := providerSecrets(t, one(t, overlay(t, "prod"), "SecretProviderClass", "gray-prod-migrate"))
	require.Len(t, files, 1)
	assert.Equal(t, "/mnt/migrate/"+files[0].Path, envOf(t, dump)["DATABASE_URL_FILE"])

	upload := containerNamed(t, cj, "containers", backupUploadName)
	assert.Equal(t, []any{map[string]any{"name": "backup", "mountPath": "/backup"}}, upload["volumeMounts"],
		"the upload never sees the owner's connection string")
	assert.NotContains(t, envOf(t, upload), "DATABASE_URL_FILE")

	for _, c := range []map[string]any{dump, upload} {
		for name, value := range envOf(t, c) {
			assert.NotEqual(t, "DATABASE_URL", name, "%v: the connection string in the environment", c["name"])
			assert.NotContains(t, value, "://", "%v: env %s looks like a connection string", c["name"], name)
		}
	}
	text := rendered(t, []obj{cj})
	for _, s := range []string{"secretKeyRef", "secretRef", "secretObjects"} {
		assert.NotContains(t, text, s)
	}
}

// workloads are the objects in objs that run pods.
func workloads(objs []obj) []obj {
	var out []obj
	for _, o := range objs {
		switch o["kind"] {
		case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob", "Pod":
			out = append(out, o)
		}
	}
	return out
}

// The owner's connection string reaches exactly two workloads, and only in
// production two: the migrate Job in each environment, and production's
// backup. Each mounts the class gray-<env>-migrate, which still syncs
// nothing to a Kubernetes Secret; the Deployment never mounts it, and no
// other workload exists to.
func TestOwnerCredentialReachesOnlyTheJobAndTheBackup(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		class := "gray-" + env + "-migrate"
		assert.NotContains(t, one(t, objs, "SecretProviderClass", class)["spec"], "secretObjects")
		var mounting []string
		for _, w := range workloads(objs) {
			if strings.Contains(rendered(t, []obj{w}), "secretProviderClass: "+class) {
				mounting = append(mounting, fmt.Sprintf("%v/%v", w["kind"], get(w, "metadata", "name")))
			}
		}
		want := []string{"Job/gray-migrate"}
		if env == "prod" {
			want = append(want, "CronJob/gray-backup")
		}
		assert.ElementsMatch(t, want, mounting)
	})
}

// imageLine is an image: line in a manifest that names a digest.
var imageLine = regexp.MustCompile(`^\s*(?:-\s+)?image:\s*(\S+@sha256:[0-9a-f]{64})\s*$`)

// Every container in every environment, init containers included, runs
// either the fleet's gray image, whose tag ArgoCD's override sets, or an
// image pinned by digest. In the manifests as written, every pinned image
// has a comment just above it naming its tag and the command that resolved
// the digest, as the root CLAUDE.md asks of every image the build pulls; the
// backup's Postgres is the one the image's smoke test pins.
func TestEveryImageIsPinned(t *testing.T) {
	sets := map[string][]obj{"base": baseObjs(t), "staging": overlay(t, "staging"), "prod": overlay(t, "prod")}
	for name, objs := range sets {
		for _, w := range workloads(objs) {
			spec := podSpec(t, w)
			for _, key := range []string{"initContainers", "containers"} {
				list, _ := spec[key].([]any)
				for _, c := range list {
					image, _ := get(c, "image").(string)
					assert.True(t, strings.HasPrefix(image, fleetImage+":") || pinnedImage.MatchString(image),
						"%s: %v %v runs %q, neither the fleet's image nor pinned by digest", name, w["kind"],
						get(w, "metadata", "name"), image)
				}
			}
		}
	}

	var pinned int
	for _, file := range manifestFiles(t) {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		var comment []string
		sc := bufio.NewScanner(bytes.NewReader(data))
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if c, ok := strings.CutPrefix(line, "#"); ok {
				comment = append(comment, strings.TrimSpace(c))
				continue
			}
			if m := imageLine.FindStringSubmatch(sc.Text()); m != nil {
				pinned++
				tag, _, _ := strings.Cut(m[1], "@")
				assert.Contains(t, strings.Join(comment, " "), "`docker buildx imagetools inspect "+tag+"`",
					"%s: the comment above %s must name its tag and the command that resolved it", file, m[1])
			}
			comment = nil
		}
		require.NoError(t, sc.Err())
	}
	assert.Positive(t, pinned, "no manifest names a pinned image")

	smoke, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", "smoke-image.sh"))
	require.NoError(t, err)
	m := regexp.MustCompile(`(?m)^postgres_image=(\S+)$`).FindSubmatch(smoke)
	require.NotNil(t, m, "scripts/smoke-image.sh names no postgres_image")
	assert.Equal(t, string(m[1]), containerNamed(t, backupCronJob(t), "initContainers", backupDumpName)["image"],
		"the backup dumps with the Postgres the smoke test pins")
}

// The bucket is named once, in the upload container's BUCKET, and nowhere
// else under k8s/, so that correcting it is one edit.
func TestBackupBucketIsNamedOnce(t *testing.T) {
	upload := containerNamed(t, backupCronJob(t), "containers", backupUploadName)
	bucket := envOf(t, upload)["BUCKET"]
	require.Regexp(t, `^[a-z0-9][a-z0-9_-]{1,61}[a-z0-9]$`, bucket, "BUCKET is not a bucket's name")
	assert.Contains(t, backupScript(t, upload, "sh"), `$BUCKET`)
	var count int
	for _, file := range manifestFiles(t) {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		count += strings.Count(string(data), bucket)
	}
	assert.Equal(t, 1, count, "the bucket's name %q must appear exactly once under k8s/", bucket)
}

// expandLikeKubernetes is a container's command as Kubernetes runs it:
// $(NAME) is replaced by the container's variable NAME when it has one, $$
// is an escaped $, and anything else is left as it is (Kubernetes'
// third_party/forked/golang/expansion).
func expandLikeKubernetes(input string, vars map[string]string) string {
	var b strings.Builder
	for i := 0; i < len(input); i++ {
		if input[i] != '$' || i+1 >= len(input) {
			b.WriteByte(input[i])
			continue
		}
		switch next := input[i+1:]; {
		case next[0] == '$':
			b.WriteByte('$')
			i++
		case next[0] == '(':
			end := strings.IndexByte(next, ')')
			if end < 0 {
				b.WriteString("$(")
				i++
				continue
			}
			name := next[1:end]
			if v, ok := vars[name]; ok {
				b.WriteString(v)
			} else {
				b.WriteString("$(" + name + ")")
			}
			i += end + 1
		default:
			b.WriteByte('$')
		}
	}
	return b.String()
}

// Kubernetes expands $(NAME) and $$ in a container's command before the
// shell sees it. Each backup script must come through unchanged, so that
// what internal/dbtest runs is what runs in the cluster.
func TestBackupScriptsSurviveKubernetesExpansion(t *testing.T) {
	vars := map[string]string{"A": "x"}
	for in, want := range map[string]string{"$(A)": "x", "$(B)": "$(B)", "a$$b": "a$b", "$x $": "$x $",
		"$(<\"$A\")": "$(<\"$A\")", "$(f (A))": "$(f (A))", "$(": "$(", "$(A": "$(A"} {
		require.Equal(t, want, expandLikeKubernetes(in, vars), "the guard's own check of %q", in)
	}

	cj := backupCronJob(t)
	for _, c := range []struct {
		key, name, shell string
	}{{"initContainers", backupDumpName, "bash"}, {"containers", backupUploadName, "sh"}} {
		container := containerNamed(t, cj, c.key, c.name)
		script := backupScript(t, container, c.shell)
		assert.Equal(t, script, expandLikeKubernetes(script, envOf(t, container)), "%s: Kubernetes would change the script", c.name)
	}
}

// What each script must and must not say, beyond what running them proves
// (internal/dbtest): no tracing, which would print the connection string or
// the token; every error stops it; one level=ERROR line from its exit trap,
// which infra's alert matches; the token handed to curl on its standard
// input; and an upload that can only create.
func TestBackupScriptsKeepTheirRules(t *testing.T) {
	cj := backupCronJob(t)
	dump := backupScript(t, containerNamed(t, cj, "initContainers", backupDumpName), "bash")
	upload := backupScript(t, containerNamed(t, cj, "containers", backupUploadName), "sh")
	for name, script := range map[string]string{backupDumpName: dump, backupUploadName: upload} {
		first, _, _ := strings.Cut(script, "\n")
		assert.Equal(t, "set -euo pipefail", first, name)
		for _, forbidden := range []string{"set -x", "set -v", "xtrace", "$$"} {
			assert.NotContains(t, script, forbidden, name)
		}
		assert.Contains(t, script, "trap on_exit EXIT", name)
		assert.Equal(t, 1, strings.Count(script, "level=ERROR"), "%s: one failure line, from the exit trap", name)
	}
	assert.Contains(t, dump, `url=$(<"$DATABASE_URL_FILE")`)
	assert.Contains(t, dump, "pg_dump --dbname=\"$url\" --format=custom")
	assert.Contains(t, upload, "curl --config -")
	assert.Contains(t, upload, "--header 'x-goog-if-generation-match: 0'")
	assert.Contains(t, upload, `"https://storage.googleapis.com/$BUCKET/$object"`)
	for _, forbidden := range []string{"--request", "-X ", "DELETE", "gcloud", "gsutil"} {
		assert.NotContains(t, upload, forbidden, "the upload only creates, with curl")
	}
}
