package deploytest

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// migrateJob is the overlay's Job gray-migrate.
func migrateJob(t *testing.T, objs []obj) obj {
	t.Helper()
	return one(t, objs, "Job", "gray-migrate")
}

// The Job is an ArgoCD Sync hook, deleted before the next sync creates it
// again (a Job's template cannot change in place), in wave 0: after the
// classes, accounts and ConfigMaps, before the Deployment.
func TestMigrateJobIsASyncHook(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		annotations := get(migrateJob(t, objs), "metadata", "annotations")
		assert.Equal(t, "Sync", get(annotations, "argocd.argoproj.io/hook"))
		assert.Equal(t, "BeforeHookCreation", get(annotations, "argocd.argoproj.io/hook-delete-policy"))
		assert.Equal(t, "0", get(annotations, "argocd.argoproj.io/sync-wave"))
	})
}

// The Job runs the Deployment's image name, so ArgoCD's one image override
// sets both and a build applies only its own migrations.
func TestMigrateJobUsesTheAppImage(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		job := onlyContainer(t, migrateJob(t, objs), "migrate")
		app := onlyContainer(t, grayDeployment(t, objs), "gray")
		assert.Equal(t, app["image"], job["image"])
		assert.Equal(t, baseImage, job["image"])
	})
}

// The Job runs `gray-server migrate` once more at most, under the migrate
// account, as the application's user with its security context, never on a
// spot node, and its pods are never the Service's. Its deadline lets both
// attempts reach the command's own time limit, so the deadline never stops
// a migration partway; it still ends a pod stuck waiting for its secret.
func TestMigrateJobSpec(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		job := migrateJob(t, objs)
		spec := podSpec(t, job)
		c := onlyContainer(t, job, "migrate")
		assert.Equal(t, []any{"/app/gray-server", "migrate"}, c["command"])
		assert.NotContains(t, c, "args")
		assert.Equal(t, "gray-"+env+"-migrate-ksa", spec["serviceAccountName"])
		assert.Equal(t, "Never", spec["restartPolicy"])
		assert.Equal(t, 1, get(job, "spec", "backoffLimit"))
		assert.Equal(t, 1500, get(job, "spec", "activeDeadlineSeconds"))
		assert.NotContains(t, job["spec"], "ttlSecondsAfterFinished", "the finished Job stays, with its log, until the next sync")
		assert.Equal(t, onlyContainer(t, grayDeployment(t, objs), "gray")["securityContext"], c["securityContext"])
		assert.Equal(t, appSecurityContext, c["securityContext"])
		assert.NotContains(t, spec, "tolerations", "a spot preemption could cut a migration off")
		assertPodHardened(t, job)
		assert.Equal(t, map[string]any{"requests": map[string]any{"memory": "64Mi", "cpu": "5m"},
			"limits": map[string]any{"memory": "256Mi"}}, c["resources"])

		attempts := time.Duration(get(job, "spec", "backoffLimit").(int) + 1)
		deadline := time.Duration(get(job, "spec", "activeDeadlineSeconds").(int)) * time.Second
		assert.Greater(t, deadline, attempts*serverDuration(t, "migrateTimeout"),
			"the deadline could stop a migration partway, leaving the database dirty")

		labels, _ := get(job, "spec", "template", "metadata", "labels").(map[string]any)
		selector, _ := get(one(t, objs, "Service", "gray"), "spec", "selector").(map[string]any)
		require.NotEmpty(t, selector)
		matches := true
		for k, v := range selector {
			if labels[k] != v {
				matches = false
			}
		}
		assert.False(t, matches, "the Service would send requests to the migrate Job's pod")
	})
}

// The owner's connection string reaches the Job as a file and never as a
// Kubernetes Secret: its class maps the one secret to one file and syncs
// nothing; the Job mounts the class read-only and names the file in
// DATABASE_URL_FILE, with no DATABASE_URL and no envFrom beside it.
func TestMigrateSecretIsAFileNotASecret(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		spc := one(t, objs, "SecretProviderClass", "gray-"+env+"-migrate")
		assert.Equal(t, "gcp", get(spc, "spec", "provider"))
		files := providerSecrets(t, spc)
		require.Equal(t, []providerSecret{{
			"projects/ethans-services/secrets/gray_" + env + "_migrate_database_url/versions/latest", "DATABASE_URL",
		}}, files)
		assert.NotContains(t, spc["spec"], "secretObjects", "the owner's address would become a Kubernetes Secret")

		job := migrateJob(t, objs)
		assert.Equal(t, []any{map[string]any{"name": "migrate-secrets", "csi": map[string]any{
			"driver": "secrets-store.csi.k8s.io", "readOnly": true,
			"volumeAttributes": map[string]any{"secretProviderClass": "gray-" + env + "-migrate"},
		}}}, podSpec(t, job)["volumes"])
		c := onlyContainer(t, job, "migrate")
		assert.Equal(t, []any{map[string]any{"name": "migrate-secrets", "mountPath": "/mnt/migrate", "readOnly": true}},
			c["volumeMounts"])
		assert.Equal(t, []any{map[string]any{"name": "DATABASE_URL_FILE", "value": "/mnt/migrate/" + files[0].Path}}, c["env"])
		assert.NotContains(t, c, "envFrom")
	})
}

// Nothing the application runs with names the owner's secret or its class,
// and no Kubernetes Secret is rendered at all: the only one is the one the
// application's class syncs.
func TestAppNeverSeesTheOwnerCredential(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		app := []obj{grayDeployment(t, objs), one(t, objs, "SecretProviderClass", "gray-"+env+"-secrets"),
			one(t, objs, "Service", "gray")}
		app = append(app, all(objs, "ConfigMap")...)
		text := rendered(t, app)
		for _, s := range []string{"migrate_database_url", "gray-" + env + "-migrate"} {
			assert.NotContains(t, text, s)
		}
		assert.Empty(t, all(objs, "Secret"))
		assert.False(t, strings.Contains(rendered(t, []obj{grayDeployment(t, objs)}), "/mnt/migrate"))
	})
}
