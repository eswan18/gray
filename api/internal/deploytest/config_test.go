package deploytest

import (
	"crypto/rand"
	"encoding/hex"
	"maps"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/config"
)

// ownerUserID is the owner's identity user id (sub): always let in, and
// the only one who decides others' access. It is not secret.
const ownerUserID = "558e03a7-de0c-4efc-a7ef-83ced7bd746a"

// section8 is each environment's ConfigMap, but for CLI_CLIENT_ID, which
// TestEnvironmentConfig checks by its form.
var section8 = map[string]map[string]string{
	"prod": {
		"ENV":                "prod",
		"IMAGE_BUCKET":       "ethans-services-gray-images-prod",
		"APP_BASE_URL":       "https://app.graytasks.com",
		"IDP_PUBLIC_URL":     "https://identity.ethanswan.com",
		"IDP_BASE_URL":       "http://identity.identity-prod.svc.cluster.local",
		"IDP_AUDIENCE":       "https://app.graytasks.com",
		"API_RESOURCE_URL":   "https://app.graytasks.com/api",
		"MCP_RESOURCE_URL":   "https://app.graytasks.com/mcp",
		"OWNER_USER_IDS":     ownerUserID,
		"DATABASE_MAX_CONNS": "12",
		"SENTRY_DSN_FILE":    sentryDSNFile,
	},
	"staging": {
		"ENV":                "staging",
		"IMAGE_BUCKET":       "ethans-services-gray-images-staging",
		"APP_BASE_URL":       "https://staging.graytasks.com",
		"IDP_PUBLIC_URL":     "https://identity-staging.tailc06f30.ts.net",
		"IDP_BASE_URL":       "http://identity.identity-staging.svc.cluster.local",
		"IDP_AUDIENCE":       "https://staging.graytasks.com",
		"API_RESOURCE_URL":   "https://staging.graytasks.com/api",
		"MCP_RESOURCE_URL":   "https://staging.graytasks.com/mcp",
		"OWNER_USER_IDS":     ownerUserID,
		"DATABASE_MAX_CONNS": "12",
		"SENTRY_DSN_FILE":    sentryDSNFile,
	},
}

// sentryDSNFile is where the server reads its Sentry DSN: SENTRY_DSN in the
// secrets volume, mounted at /mnt/secrets.
const sentryDSNFile = "/mnt/secrets/SENTRY_DSN"

// clientID is the form identity's client ids take: base64url, padded.
var clientID = regexp.MustCompile(`^[A-Za-z0-9_-]{20,}={0,2}$`)

// randomHex is n random bytes in hex, for a placeholder secret.
func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return hex.EncodeToString(b)
}

// stringData is a ConfigMap's data, every value of which must be a string.
func stringData(t *testing.T, cm obj) map[string]string {
	t.Helper()
	out := map[string]string{}
	data, _ := get(cm, "data").(map[string]any)
	for k, v := range data {
		s, ok := v.(string)
		require.True(t, ok, "ConfigMap %v: %s is a %T, not a string", get(cm, "metadata", "name"), k, v)
		out[k] = s
	}
	return out
}

// syncedSecret is the Secret name that a class in objs syncs, with a value
// generated now for each of its keys: a gray_app connection string for
// DATABASE_URL, random text for the rest.
func syncedSecret(t *testing.T, objs []obj, name string) map[string]string {
	t.Helper()
	var found map[string]string
	for _, spc := range all(objs, "SecretProviderClass") {
		syncs, _ := get(spc, "spec", "secretObjects").([]any)
		for _, s := range syncs {
			if get(s, "secretName") != name {
				continue
			}
			require.Nil(t, found, "two classes sync the Secret %s", name)
			found = map[string]string{}
			data, _ := get(s, "data").([]any)
			for _, d := range data {
				key := get(d, "key").(string)
				found[key] = randomHex(t, 16)
				if key == "DATABASE_URL" {
					found[key] = "postgres://gray_app:" + randomHex(t, 16) + "@ep-test.invalid/neondb?sslmode=require"
				}
			}
		}
	}
	require.NotNil(t, found, "no class syncs the Secret %s", name)
	return found
}

// containerEnv is the environment Kubernetes gives the container c: its
// envFrom sources in order, a later source's key replacing an earlier one's,
// then its env entries, which replace both. ConfigMaps are found in objs;
// secrets gives each Secret's keys and values. A source that is missing
// fails the test, as it would keep the pod from starting.
func containerEnv(t *testing.T, objs []obj, c map[string]any, secrets map[string]map[string]string) map[string]string {
	t.Helper()
	env := map[string]string{}
	sources, _ := c["envFrom"].([]any)
	for _, s := range sources {
		if name, ok := get(s, "configMapRef", "name").(string); ok {
			maps.Copy(env, stringData(t, one(t, objs, "ConfigMap", name)))
			continue
		}
		if name, ok := get(s, "secretRef", "name").(string); ok {
			values, ok := secrets[name]
			require.True(t, ok, "envFrom names the Secret %s, which does not exist", name)
			maps.Copy(env, values)
			continue
		}
		t.Fatalf("an envFrom source this test does not know: %v", s)
	}
	entries, _ := c["env"].([]any)
	for _, e := range entries {
		name, _ := get(e, "name").(string)
		if v, ok := get(e, "value").(string); ok {
			env[name] = v
			continue
		}
		secret, _ := get(e, "valueFrom", "secretKeyRef", "name").(string)
		key, _ := get(e, "valueFrom", "secretKeyRef", "key").(string)
		v, ok := secrets[secret][key]
		require.True(t, ok, "env %s reads %s/%s, which does not exist", name, secret, key)
		env[name] = v
	}
	return env
}

// getenv is a getenv over vars.
func getenv(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

// Each environment's ConfigMap is its entry in section8, and each names
// its own CLI client: set, in identity's form, and not the other's.
func TestEnvironmentConfig(t *testing.T) {
	// Skip, or fail under GRAY_REQUIRE_KUSTOMIZE, here rather than only in
	// the subtests: when they skip, the comparison below would run on two
	// empty ids and fail.
	requireKustomize(t)
	ids := map[string]string{}
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		data := stringData(t, one(t, objs, "ConfigMap", "gray-"+env+"-env-config"))
		ids[env] = data["CLI_CLIENT_ID"]
		assert.Regexp(t, clientID, data["CLI_CLIENT_ID"], "CLI_CLIENT_ID must be the environment's CLI client id")
		delete(data, "CLI_CLIENT_ID")
		assert.Equal(t, section8[env], data)
		for _, k := range []string{"APP_BASE_URL", "IDP_PUBLIC_URL", "IDP_AUDIENCE", "API_RESOURCE_URL", "MCP_RESOURCE_URL"} {
			assert.True(t, strings.HasPrefix(data[k], "https://"), "%s %q is not an https URI", k, data[k])
		}
		assert.Equal(t, data["APP_BASE_URL"], data["IDP_AUDIENCE"], "the session audience is the app's own resource")
		assert.Equal(t, data["APP_BASE_URL"]+"/api", data["API_RESOURCE_URL"])
		assert.Equal(t, data["APP_BASE_URL"]+"/mcp", data["MCP_RESOURCE_URL"], "MCP is served on the app's own origin")
	})
	// Compared only when every environment rendered: without kustomize,
	// each subtest above skips (or, under GRAY_REQUIRE_KUSTOMIZE=1, fails,
	// which fails this test too), and there are no ids to compare.
	if len(ids) == len(envs) {
		assert.NotEqual(t, ids["staging"], ids["prod"], "each environment has its own CLI client")
	}
}

// The server's configuration loads from what each environment gives its
// container, ConfigMaps and synced Secret together, as Kubernetes assembles
// them, and is that environment's.
func TestEachEnvironmentConfigLoads(t *testing.T) {
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		secret := "gray-" + env + "-secrets"
		vars := containerEnv(t, objs, onlyContainer(t, grayDeployment(t, objs), "gray"),
			map[string]map[string]string{secret: syncedSecret(t, objs, secret)})
		cfg, err := config.Load(getenv(vars))
		require.NoError(t, err)

		want := section8[env]
		assert.Equal(t, env == "prod", cfg.Production)
		assert.Equal(t, want["ENV"], cfg.Env)
		assert.Equal(t, want["IMAGE_BUCKET"], cfg.ImageBucket)
		assert.Equal(t, want["APP_BASE_URL"], cfg.AppBaseURL)
		assert.Equal(t, want["IDP_AUDIENCE"], cfg.IDPAudience)
		assert.Equal(t, want["API_RESOURCE_URL"], cfg.APIResourceURL)
		resource, on := cfg.MCPResource()
		assert.True(t, on, "MCP is served")
		assert.Equal(t, want["MCP_RESOURCE_URL"], resource)
		assert.Equal(t, want["IDP_PUBLIC_URL"], cfg.IDPPublicURL)
		assert.Equal(t, want["IDP_BASE_URL"], cfg.IDPBaseURL)
		assert.Equal(t, vars["CLI_CLIENT_ID"], cfg.CLIClientID)
		assert.NotEmpty(t, cfg.IDPClientID)
		assert.NotEmpty(t, cfg.IDPClientSecret)
		require.Len(t, cfg.OwnerUserIDs, 1)
		assert.Equal(t, ownerUserID, cfg.OwnerUserIDs[0].String())
		assert.False(t, cfg.SignInOpen())
		assert.Equal(t, 12, cfg.DatabaseMaxConns)
		assert.Equal(t, 3000, cfg.Port)
		assert.Equal(t, sentryDSNFile, cfg.SentryDSNFile)
		assert.Empty(t, cfg.SentryDSN, "the DSN is a file, never a variable")
	})
}

// Every key a ConfigMap or a synced Secret gives the server is a variable
// the server reads, so none is a misspelling it would ignore.
func TestEnvironmentVariablesAreOnesTheServerReads(t *testing.T) {
	read := map[string]bool{}
	_, _ = config.Load(func(name string) string {
		read[name] = true
		return ""
	})
	require.Contains(t, read, "DATABASE_URL", "config.Load asks for every variable, set or not")
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		for _, cm := range all(objs, "ConfigMap") {
			for k := range stringData(t, cm) {
				assert.True(t, read[k], "ConfigMap %v sets %s, which the server never reads", get(cm, "metadata", "name"), k)
			}
		}
		for k := range syncedSecret(t, objs, "gray-"+env+"-secrets") {
			assert.True(t, read[k], "the synced Secret has %s, which the server never reads", k)
		}
	})
}

// No ConfigMap carries a secret, or DATABASE_URL_FILE, which a preview's
// migrate initContainer would then get beside DATABASE_URL and refuse, or
// SHUTDOWN_DELAY, for which the grace period is sized at its default.
func TestNoSecretOrMigrateVariableInAConfigMap(t *testing.T) {
	sets := map[string][]obj{"base": baseObjs(t), "staging": overlay(t, "staging"), "prod": overlay(t, "prod")}
	for name, objs := range sets {
		for _, cm := range all(objs, "ConfigMap") {
			data := stringData(t, cm)
			for _, k := range []string{"DATABASE_URL", "DATABASE_URL_FILE", "IDP_CLIENT_ID", "IDP_CLIENT_SECRET",
				"SENTRY_DSN", "SHUTDOWN_DELAY"} {
				assert.NotContains(t, data, k, "%s: ConfigMap %v", name, get(cm, "metadata", "name"))
			}
		}
	}
}

// A bifrost preview's configuration loads. bifrost starts from
// k8s/staging/configmap-env.yaml's data and renders gray's registry entry's
// env over it: APP_BASE_URL is "{{ url self }}", the preview's own address;
// IDP_BASE_URL ("{{ internalUrl identity }}") and IDP_PUBLIC_URL ("{{ url
// identity }}") resolve, when identity is not in the preview, to the values
// staging already has (cascade step 2 of bifrost's resolveURL). Its Secret
// is a copy of staging's synced Secret with DATABASE_URL replaced and
// MIGRATE_DATABASE_URL added. The migrate initContainer then gets the
// owner's address as DATABASE_URL and no DATABASE_URL_FILE.
func TestPreviewConfigLoads(t *testing.T) {
	staging := stringData(t, readYAML(t, "k8s/staging/configmap-env.yaml")[0])
	envConfig := maps.Clone(staging)
	envConfig["APP_BASE_URL"] = "https://" + previewHost
	envConfig["IDP_BASE_URL"] = staging["IDP_BASE_URL"]
	envConfig["IDP_PUBLIC_URL"] = staging["IDP_PUBLIC_URL"]

	secret := syncedSecret(t, overlay(t, "staging"), "gray-staging-secrets")
	secret[migrateSecretKey] = "postgres://neondb_owner:" + randomHex(t, 16) + "@ep-test.invalid/neondb?sslmode=require"
	secrets := map[string]map[string]string{previewSecret: secret}

	objs := renderPreview(t, envConfig)
	d := grayDeployment(t, objs)
	vars := containerEnv(t, objs, onlyContainer(t, d, "gray"), secrets)
	cfg, err := config.Load(getenv(vars))
	require.NoError(t, err)
	assert.Equal(t, "https://"+previewHost, cfg.AppBaseURL)
	assert.Equal(t, staging["IDP_AUDIENCE"], cfg.IDPAudience)
	assert.Equal(t, staging["IDP_BASE_URL"], cfg.IDPBaseURL)
	assert.Equal(t, secret["DATABASE_URL"], cfg.DatabaseURL)
	assert.False(t, cfg.Production)
	assert.Empty(t, cfg.ImageBucket, "previews must not use staging objects")
	// A preview inherits staging's MCP_RESOURCE_URL, which is not on its
	// own origin, so it serves no MCP: its /mcp answers 503.
	_, on := cfg.MCPResource()
	assert.False(t, on, "a preview serves no MCP")
	assert.Equal(t, "MCP_RESOURCE_URL is not on APP_BASE_URL's origin", cfg.MCPOffReason())

	inits, _ := podSpec(t, d)["initContainers"].([]any)
	require.Len(t, inits, 1)
	migrate := containerEnv(t, objs, inits[0].(map[string]any), secrets)
	assert.Equal(t, secret[migrateSecretKey], migrate["DATABASE_URL"])
	assert.NotContains(t, migrate, "DATABASE_URL_FILE")
}
