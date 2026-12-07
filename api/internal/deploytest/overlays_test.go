package deploytest

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// envs are the two environments, each an overlay k8s/<env> and a namespace
// gray-<env>.
var envs = []string{"staging", "prod"}

// otherEnv is the environment that is not env.
func otherEnv(env string) string {
	if env == "staging" {
		return "prod"
	}
	return "staging"
}

// overlay renders k8s/<env>.
func overlay(t *testing.T, env string) []obj {
	t.Helper()
	return build(t, "k8s/"+env)
}

// forEachEnv runs f as a subtest for each environment, with its rendered
// overlay.
func forEachEnv(t *testing.T, f func(t *testing.T, env string, objs []obj)) {
	t.Helper()
	for _, env := range envs {
		t.Run(env, func(t *testing.T) { f(t, env, overlay(t, env)) })
	}
}

// deepCopy copies a decoded document.
func deepCopy(t *testing.T, o obj) obj {
	t.Helper()
	out, err := yaml.Marshal(o)
	require.NoError(t, err)
	var c obj
	require.NoError(t, yaml.Unmarshal(out, &c))
	return c
}

// providerSecret is one entry of a SecretProviderClass's parameters.secrets.
type providerSecret struct {
	ResourceName string `yaml:"resourceName"`
	Path         string `yaml:"path"`
}

// providerSecrets decodes a SecretProviderClass's parameters.secrets, which
// is YAML inside a string, as the GCP provider reads it.
func providerSecrets(t *testing.T, spc obj) []providerSecret {
	t.Helper()
	raw, ok := get(spc, "spec", "parameters", "secrets").(string)
	require.True(t, ok, "%v has no parameters.secrets string", get(spc, "metadata", "name"))
	var out []providerSecret
	require.NoError(t, yaml.Unmarshal([]byte(raw), &out))
	return out
}

// argoAnnotations is o's argocd.argoproj.io/ annotations.
func argoAnnotations(o obj) map[string]any {
	out := map[string]any{}
	annotations, _ := get(o, "metadata", "annotations").(map[string]any)
	for k, v := range annotations {
		if strings.HasPrefix(k, "argocd.argoproj.io/") {
			out[k] = v
		}
	}
	return out
}

// Each overlay is exactly the base, its namespace, two service accounts, its
// ConfigMap, two SecretProviderClasses and the migrate Job; staging adds its
// Ingress, and production its nightly backup, a CronJob no other environment
// has.
func TestOverlayObjects(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		want := []string{
			"ConfigMap/gray-config", "ConfigMap/gray-" + env + "-env-config", "Deployment/gray",
			"Job/gray-migrate", "Namespace/gray-" + env,
			"SecretProviderClass/gray-" + env + "-migrate", "SecretProviderClass/gray-" + env + "-secrets",
			"Service/gray", "ServiceAccount/gray-" + env + "-ksa", "ServiceAccount/gray-" + env + "-migrate-ksa",
		}
		if env == "staging" {
			want = append(want, "Ingress/gray-staging-ingress")
		}
		if env == "prod" {
			want = append(want, "CronJob/gray-backup")
		}
		assert.ElementsMatch(t, want, kindsAndNames(objs))
	})
}

// Every namespaced object is in gray-<env>, the Namespace the overlay
// creates.
func TestEverythingIsInItsNamespace(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		ns := "gray-" + env
		for _, o := range objs {
			if o["kind"] == "Namespace" {
				assert.Equal(t, ns, get(o, "metadata", "name"))
				continue
			}
			assert.Equal(t, ns, get(o, "metadata", "namespace"), "%v %v", o["kind"], get(o, "metadata", "name"))
		}
	})
}

// Each Kubernetes service account is bound to its own Google account, the
// pairs infra's Workload Identity bindings name.
func TestServiceAccountsBindTheirGoogleAccounts(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		for ksa, gsa := range map[string]string{
			"gray-" + env + "-ksa":         "gray-" + env + "-sa@ethans-services.iam.gserviceaccount.com",
			"gray-" + env + "-migrate-ksa": "gray-" + env + "-migrate-sa@ethans-services.iam.gserviceaccount.com",
		} {
			sa := one(t, objs, "ServiceAccount", ksa)
			assert.Equal(t, gsa, get(sa, "metadata", "annotations", "iam.gke.io/gcp-service-account"), ksa)
		}
	})
}

// appEnvFrom is the server's envFrom in env: the shared ConfigMap, the
// environment's, then the Secret its class syncs.
func appEnvFrom(env string) []any {
	return []any{
		map[string]any{"configMapRef": map[string]any{"name": "gray-config"}},
		map[string]any{"configMapRef": map[string]any{"name": "gray-" + env + "-env-config"}},
		map[string]any{"secretRef": map[string]any{"name": "gray-" + env + "-secrets"}},
	}
}

// The overlay's patch changes exactly the Deployment's wiring: its sync
// wave, its service account, its envFrom (still no env) and the class its
// secrets-store volume names. Everything else (probes, resources, security
// context, replicas, strategy, grace period, image, mounts) is the base's.
func TestDeploymentWiring(t *testing.T) {
	base := grayDeployment(t, baseObjs(t))
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		d := grayDeployment(t, objs)
		spec := podSpec(t, d)
		assert.Equal(t, "gray-"+env+"-ksa", spec["serviceAccountName"])
		c := onlyContainer(t, d, "gray")
		assert.NotContains(t, c, "env")
		assert.Equal(t, appEnvFrom(env), c["envFrom"])

		want := deepCopy(t, base)
		want["metadata"].(map[string]any)["namespace"] = "gray-" + env
		want["metadata"].(map[string]any)["annotations"] = map[string]any{"argocd.argoproj.io/sync-wave": "1"}
		wantSpec := podSpec(t, want)
		wantSpec["serviceAccountName"] = "gray-" + env + "-ksa"
		get(wantSpec, "containers", 0).(map[string]any)["envFrom"] = appEnvFrom(env)
		get(wantSpec, "volumes", 0, "csi").(map[string]any)["volumeAttributes"] =
			map[string]any{"secretProviderClass": "gray-" + env + "-secrets"}
		assert.Equal(t, want, d, "the patch changed more than the Deployment's wiring")
	})
}

// The application's class maps exactly its three secrets to the three files,
// and syncs exactly those three keys to the Secret gray-<env>-secrets, which
// the container reads through envFrom, as a preview's copy of it is read.
// It may also map a fourth, the environment's Sentry DSN, to the file
// SENTRY_DSN, never synced: the owner adds it once the secret exists
// (runbook, "Feedback and error tracking: turning it on"), since a class
// that names a secret Secret Manager lacks fails the pod's mount.
func TestAppSecretKeys(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		spc := one(t, objs, "SecretProviderClass", "gray-"+env+"-secrets")
		assert.Equal(t, "gcp", get(spc, "spec", "provider"))
		secret := func(name string) string {
			return "projects/ethans-services/secrets/gray_" + env + "_" + name + "/versions/latest"
		}
		want := []providerSecret{
			{secret("database_url"), "DATABASE_URL"},
			{secret("idp_client_id"), "IDP_CLIENT_ID"},
			{secret("idp_client_secret"), "IDP_CLIENT_SECRET"},
		}
		got := providerSecrets(t, spc)
		if len(got) == len(want)+1 {
			want = append(want, providerSecret{secret("sentry_dsn"), "SENTRY_DSN"})
		}
		assert.Equal(t, want, got)
		mount := get(onlyContainer(t, grayDeployment(t, objs), "gray"), "volumeMounts", 0, "mountPath")
		assert.Equal(t, mount.(string)+"/SENTRY_DSN", sentryDSNFile, "the file the ConfigMap names is the class's")
		assert.Equal(t, []any{map[string]any{
			"secretName": "gray-" + env + "-secrets",
			"type":       "Opaque",
			"data": []any{
				map[string]any{"objectName": "DATABASE_URL", "key": "DATABASE_URL"},
				map[string]any{"objectName": "IDP_CLIENT_ID", "key": "IDP_CLIENT_ID"},
				map[string]any{"objectName": "IDP_CLIENT_SECRET", "key": "IDP_CLIENT_SECRET"},
			},
		}}, get(spc, "spec", "secretObjects"))
	})
}

// Every Secret Manager secret an overlay names is its own environment's, and
// nothing in it names the other environment's secrets, classes, accounts or
// namespace.
func TestEachEnvironmentUsesOnlyItsOwnSecrets(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		own := regexp.MustCompile(`^projects/ethans-services/secrets/gray_` + env + `_[a-z_]+/versions/latest$`)
		classes := all(objs, "SecretProviderClass")
		require.Len(t, classes, 2)
		for _, spc := range classes {
			for _, s := range providerSecrets(t, spc) {
				assert.Regexp(t, own, s.ResourceName, "class %v", get(spc, "metadata", "name"))
			}
		}
		text := rendered(t, objs)
		other := otherEnv(env)
		for _, name := range []string{"gray_" + other, "gray-" + other} {
			assert.NotContains(t, text, name)
		}
	})
}

// The sync waves order a sync: the namespace, service accounts, classes and
// ConfigMaps (-1); then the migrate Job, a Sync hook, beside the Service
// (0); then the Deployment, staging's Ingress and production's backup
// CronJob (1). ArgoCD starts a wave only when the one before is healthy, so
// the Deployment and the CronJob change only after the Job has succeeded.
func TestSyncWaves(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		early := map[string]any{"argocd.argoproj.io/sync-wave": "-1"}
		late := map[string]any{"argocd.argoproj.io/sync-wave": "1"}
		want := map[string]map[string]any{
			"Namespace/gray-" + env:                        early,
			"ServiceAccount/gray-" + env + "-ksa":          early,
			"ServiceAccount/gray-" + env + "-migrate-ksa":  early,
			"SecretProviderClass/gray-" + env + "-secrets": early,
			"SecretProviderClass/gray-" + env + "-migrate": early,
			"ConfigMap/gray-config":                        early,
			"ConfigMap/gray-" + env + "-env-config":        early,
			"Service/gray":                                 {},
			"Deployment/gray":                              late,
			"Job/gray-migrate": {
				"argocd.argoproj.io/hook":               "Sync",
				"argocd.argoproj.io/hook-delete-policy": "BeforeHookCreation",
				"argocd.argoproj.io/sync-wave":          "0",
			},
		}
		if env == "staging" {
			want["Ingress/gray-staging-ingress"] = late
		}
		if env == "prod" {
			want["CronJob/gray-backup"] = late
		}
		for _, o := range objs {
			id := fmt.Sprintf("%v/%v", o["kind"], get(o, "metadata", "name"))
			w, ok := want[id]
			if assert.True(t, ok, "%s has no sync wave in this test", id) {
				assert.Equal(t, w, argoAnnotations(o), id)
			}
		}
	})
}

// Staging is served by the shared ingress-nginx controller with a
// certificate issued by DNS-01; production has no Ingress (it is reached
// through the Cloudflare tunnel).
func TestStagingIngress(t *testing.T) {
	assert.Empty(t, all(overlay(t, "prod"), "Ingress"))
	ing := one(t, overlay(t, "staging"), "Ingress", "gray-staging-ingress")
	assert.Equal(t, "letsencrypt-dns01", get(ing, "metadata", "annotations", "cert-manager.io/cluster-issuer"))
	assert.Equal(t, "nginx", get(ing, "spec", "ingressClassName"))
	assert.Equal(t, []any{map[string]any{"host": "staging.graytasks.com", "http": map[string]any{"paths": []any{
		map[string]any{"path": "/", "pathType": "Prefix", "backend": map[string]any{
			"service": map[string]any{"name": "gray", "port": map[string]any{"number": 80}}}},
	}}}}, get(ing, "spec", "rules"))
	assert.Equal(t, []any{map[string]any{"hosts": []any{"staging.graytasks.com"},
		"secretName": "staging-graytasks-com-tls"}}, get(ing, "spec", "tls"))
}

// Nothing is exposed outside the cluster but through the tunnel and the
// ingress: no Service is a LoadBalancer or a NodePort, and no pod uses the
// node's network or ports.
func TestNoServiceIsExposed(t *testing.T) {
	sets := map[string][]obj{"base": baseObjs(t), "staging": overlay(t, "staging"), "prod": overlay(t, "prod")}
	for name, objs := range sets {
		for _, svc := range all(objs, "Service") {
			assert.Equal(t, "ClusterIP", get(svc, "spec", "type"), "%s: Service %v", name, get(svc, "metadata", "name"))
		}
		text := rendered(t, objs)
		for _, field := range []string{"hostNetwork", "hostPort", "nodePort", "LoadBalancer"} {
			assert.NotContains(t, text, field, name)
		}
	}
}
