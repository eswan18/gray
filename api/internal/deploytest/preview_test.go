package deploytest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// A preview of gray as bifrost renders one. renderPreview mirrors bifrost's
// internal/preview/render.go at bifrost commit 267f5f3, unchanged there since
// 2e86cf2: Render's guards on the base (detectBase), the overlay it writes
// (writeOverlay), its deployment patch (deploymentPatch), its JSON 6902 patch
// (volumesDeletePatch), its ConfigMap (previewConfigMap) and its Ingress
// (previewIngress), for gray's registry entry: a Neon database, so a preview
// Secret, and a migrate command with migrateRole, so MIGRATE_DATABASE_URL.
// When bifrost's renderer changes, this must follow it.
const (
	previewTag       = "smoke"
	previewSHA       = "abc1234"
	previewNamespace = "preview-" + previewTag
	previewHost      = "gray-" + previewTag + ".preview.footstrike.run"
	previewImage     = fleetImage + ":preview-" + previewSHA
	previewEnvName   = "gray-preview-env"
	previewSecret    = "gray-preview-secrets"
	migrateSecretKey = "MIGRATE_DATABASE_URL"
)

// previewMigrate is the registry entry's migrate command: an absolute path,
// since the image has no shell and no PATH entry for /app.
var previewMigrate = []any{"/app/gray-server", "migrate"}

// renderPreview renders k8s/base as bifrost renders a preview of gray whose
// generated ConfigMap holds envConfig.
func renderPreview(t *testing.T, envConfig map[string]string) []obj {
	t.Helper()

	// detectBase: the first ConfigMap goes first in envFrom; the container
	// must be named after the service and run its image, or bifrost refuses.
	base := baseObjs(t)
	cms := all(base, "ConfigMap")
	require.NotEmpty(t, cms, "bifrost's envFrom starts with the base's ConfigMap")
	baseConfigMap := get(cms[0], "metadata", "name").(string)
	d := grayDeployment(t, base)
	appImage, _ := onlyContainer(t, d, "gray")["image"].(string)
	require.True(t, strings.HasPrefix(appImage, fleetImage+":"), "bifrost refuses a base whose image is %q", appImage)
	volumes, _ := podSpec(t, d)["volumes"].([]any)
	hasVolumes := len(volumes) > 0

	envFrom := []any{
		map[string]any{"configMapRef": map[string]any{"name": baseConfigMap}},
		map[string]any{"configMapRef": map[string]any{"name": previewEnvName}},
		map[string]any{"secretRef": map[string]any{"name": previewSecret}},
	}
	patches := []any{map[string]any{"path": "deployment-patch.yaml"}}
	if hasVolumes {
		patches = append(patches, map[string]any{"path": "volumes-patch.yaml",
			"target": map[string]any{"kind": "Deployment", "name": "gray"}})
	}
	files := map[string]any{
		"kustomization.yaml": map[string]any{
			"apiVersion": "kustomize.config.k8s.io/v1beta1",
			"kind":       "Kustomization",
			"namespace":  previewNamespace,
			"resources":  []any{"../base", "configmap.yaml", "ingress.yaml"},
			"images":     []any{map[string]any{"name": fleetImage, "newTag": "preview-" + previewSHA}},
			"patches":    patches,
		},
		"deployment-patch.yaml": map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata":   map[string]any{"name": "gray"},
			"spec": map[string]any{
				"replicas": 1,
				"template": map[string]any{"spec": map[string]any{
					"containers": []any{map[string]any{"name": "gray", "envFrom": envFrom}},
					"initContainers": []any{map[string]any{
						"name":    "migrate",
						"image":   appImage,
						"command": previewMigrate,
						"envFrom": envFrom,
						"env": []any{map[string]any{"name": "DATABASE_URL", "valueFrom": map[string]any{
							"secretKeyRef": map[string]any{"name": previewSecret, "key": migrateSecretKey}}}},
					}},
				}},
			},
		},
		"configmap.yaml": map[string]any{
			"apiVersion": "v1",
			"kind":       "ConfigMap",
			"metadata":   map[string]any{"name": previewEnvName},
			"data":       envConfig,
		},
		"ingress.yaml": map[string]any{
			"apiVersion": "networking.k8s.io/v1",
			"kind":       "Ingress",
			"metadata":   map[string]any{"name": "gray-preview"},
			"spec": map[string]any{
				"ingressClassName": "nginx",
				"tls":              []any{map[string]any{"hosts": []any{previewHost}, "secretName": "preview-footstrike-run-tls"}},
				"rules": []any{map[string]any{"host": previewHost, "http": map[string]any{"paths": []any{map[string]any{
					"path": "/", "pathType": "Prefix",
					"backend": map[string]any{"service": map[string]any{"name": "gray", "port": map[string]any{"number": 80}}},
				}}}}},
			},
		},
	}
	if hasVolumes {
		files["volumes-patch.yaml"] = []any{
			map[string]any{"op": "remove", "path": "/spec/template/spec/volumes"},
			map[string]any{"op": "remove", "path": "/spec/template/spec/containers/0/volumeMounts"},
		}
	}

	return buildCopy(t, []string{"base"}, func(root string) {
		dir := filepath.Join(root, "k8s", "overlay")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		for name, content := range files {
			out, err := yaml.Marshal(content)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(dir, name), out, 0o644))
		}
	}, "k8s/overlay")
}

// The base renders as a bifrost preview: the secrets-store volume and its
// mount are gone, envFrom is exactly the base's ConfigMap, the preview's own
// and the preview Secret, the migrate initContainer reads the owner's
// address from MIGRATE_DATABASE_URL, both containers run the preview's image,
// and the initContainer has no securityContext of its own, so it runs as the
// image's USER 1001.
func TestBaseRendersAsABifrostPreview(t *testing.T) {
	envConfig := map[string]string{"APP_BASE_URL": "https://" + previewHost}
	objs := renderPreview(t, envConfig)

	assert.Equal(t, []string{"ConfigMap/gray-config", "ConfigMap/" + previewEnvName, "Deployment/gray",
		"Ingress/gray-preview", "Service/gray"}, kindsAndNames(objs))
	for _, o := range objs {
		assert.Equal(t, previewNamespace, get(o, "metadata", "namespace"), "%v %v", o["kind"], get(o, "metadata", "name"))
	}

	d := grayDeployment(t, objs)
	assert.Equal(t, 1, get(d, "spec", "replicas"))
	spec := podSpec(t, d)
	assert.NotContains(t, spec, "volumes")

	wantEnvFrom := []any{
		map[string]any{"configMapRef": map[string]any{"name": "gray-config"}},
		map[string]any{"configMapRef": map[string]any{"name": previewEnvName}},
		map[string]any{"secretRef": map[string]any{"name": previewSecret}},
	}
	c := onlyContainer(t, d, "gray")
	assert.NotContains(t, c, "volumeMounts")
	assert.NotContains(t, c, "env")
	assert.Equal(t, previewImage, c["image"])
	assert.Equal(t, wantEnvFrom, c["envFrom"])
	assert.Equal(t, appSecurityContext, c["securityContext"], "the preview keeps the base's security context")
	assertPodHardened(t, d)

	inits, _ := spec["initContainers"].([]any)
	require.Len(t, inits, 1)
	m := inits[0].(map[string]any)
	assert.Equal(t, "migrate", m["name"])
	assert.Equal(t, previewImage, m["image"])
	assert.Equal(t, previewMigrate, m["command"])
	assert.NotContains(t, m, "args")
	assert.Equal(t, wantEnvFrom, m["envFrom"])
	assert.Equal(t, []any{map[string]any{"name": "DATABASE_URL", "valueFrom": map[string]any{
		"secretKeyRef": map[string]any{"name": previewSecret, "key": migrateSecretKey}}}}, m["env"])
	assert.NotContains(t, m, "securityContext", "bifrost gives the initContainer none; the image's USER applies")
	assert.NotContains(t, m, "volumeMounts")

	assert.Equal(t, map[string]any{"APP_BASE_URL": "https://" + previewHost},
		get(one(t, objs, "ConfigMap", previewEnvName), "data"))
	assert.Equal(t, previewHost, get(one(t, objs, "Ingress", "gray-preview"), "spec", "rules", 0, "host"))
}
