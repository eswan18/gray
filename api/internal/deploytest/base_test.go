package deploytest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// baseImage is the base's image: the fleet's gray image with a tag that does
// not exist, so that a missing override stalls a rollout instead of running
// something unintended.
const baseImage = fleetImage + ":override-required"

// baseObjs renders k8s/base in a copy that holds nothing else, as bifrost's
// preview renderer does.
func baseObjs(t *testing.T) []obj {
	t.Helper()
	return buildCopy(t, []string{"base"}, nil, "k8s/base")
}

// grayDeployment is the Deployment gray in objs.
func grayDeployment(t *testing.T, objs []obj) obj {
	t.Helper()
	return one(t, objs, "Deployment", "gray")
}

// podSpec is a Deployment's, a Job's or a CronJob's pod spec.
func podSpec(t *testing.T, o obj) map[string]any {
	t.Helper()
	path := []any{"spec", "template", "spec"}
	if o["kind"] == "CronJob" {
		path = []any{"spec", "jobTemplate", "spec", "template", "spec"}
	}
	spec, ok := get(o, path...).(map[string]any)
	require.True(t, ok, "%v %v has no pod spec", o["kind"], get(o, "metadata", "name"))
	return spec
}

// onlyContainer is the one container of o's pod spec, which must be named
// name.
func onlyContainer(t *testing.T, o obj, name string) map[string]any {
	t.Helper()
	containers, _ := podSpec(t, o)["containers"].([]any)
	require.Len(t, containers, 1, "%v %v must have exactly one container", o["kind"], get(o, "metadata", "name"))
	c, ok := containers[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, name, c["name"])
	return c
}

// kindsAndNames lists objs as "Kind/name", sorted.
func kindsAndNames(objs []obj) []string {
	var out []string
	for _, o := range objs {
		out = append(out, o["kind"].(string)+"/"+get(o, "metadata", "name").(string))
	}
	slices.Sort(out)
	return out
}

// rendered is objs as YAML, for searching.
func rendered(t *testing.T, objs []obj) string {
	t.Helper()
	var b strings.Builder
	for _, o := range objs {
		out, err := yaml.Marshal(o)
		require.NoError(t, err)
		b.Write(out)
		b.WriteString("---\n")
	}
	return b.String()
}

// serverDuration reads the time.Duration constant name from the server's
// command, api/cmd/gray-server, where it must be written as <n> * time.Second
// or <n> * time.Minute, so that the manifests' timings are checked against
// the server's own rather than against a copy of them.
func serverDuration(t *testing.T, name string) time.Duration {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(repoRoot(t), "api", "cmd", "gray-server", "*.go"))
	require.NoError(t, err)
	var found []time.Duration
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		require.NoError(t, err)
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for i, id := range spec.Names {
				if id.Name != name || i >= len(spec.Values) {
					continue
				}
				mul, ok := spec.Values[i].(*ast.BinaryExpr)
				require.True(t, ok && mul.Op == token.MUL, "%s is not <n> * time.<unit>", name)
				lit, ok := mul.X.(*ast.BasicLit)
				require.True(t, ok && lit.Kind == token.INT, "%s is not <n> * time.<unit>", name)
				sel, ok := mul.Y.(*ast.SelectorExpr)
				require.True(t, ok, "%s is not <n> * time.<unit>", name)
				n, err := strconv.Atoi(lit.Value)
				require.NoError(t, err)
				unit := map[string]time.Duration{"Second": time.Second, "Minute": time.Minute}[sel.Sel.Name]
				require.NotZero(t, unit, "%s has the unit %s", name, sel.Sel.Name)
				found = append(found, time.Duration(n)*unit)
			}
			return true
		})
	}
	require.Len(t, found, 1, "want exactly one constant %s in api/cmd/gray-server", name)
	return found[0]
}

// unsafeKustomizeRef mirrors bifrost's guard of the same name
// (internal/preview/render.go): a reference other than a plain relative
// path that stays inside its directory. bifrost refuses to render a base
// with one.
func unsafeKustomizeRef(ref string) bool {
	if ref == "" {
		return false
	}
	lower := strings.ToLower(ref)
	if strings.Contains(ref, "://") || strings.HasPrefix(ref, "//") ||
		strings.HasPrefix(lower, "github.com/") || strings.HasPrefix(lower, "github.com:") {
		return true
	}
	if path.IsAbs(ref) {
		return true
	}
	cleaned := path.Clean(ref)
	return cleaned == ".." || strings.HasPrefix(cleaned, "../")
}

// Every reference in every kustomization file under k8s/base is a plain
// relative path that stays inside it, so bifrost, which fetches k8s/base
// alone and refuses anything else, can render it. The base is also built
// from a copy holding nothing else, in every test here.
func TestBaseKustomizationIsSelfContained(t *testing.T) {
	for ref, unsafe := range map[string]bool{"deployment.yaml": false, "sub/x.yaml": false,
		"../staging": true, "a/../../b": true, "/etc/x": true, "https://example.com/x": true,
		"//example.com/x": true, "github.com/a/b": true, "GitHub.com:a/b": true} {
		require.Equal(t, unsafe, unsafeKustomizeRef(ref), "the guard's own check of %q", ref)
	}

	base := filepath.Join(repoRoot(t), "k8s", "base")
	var files []string
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && slices.Contains([]string{"kustomization.yaml", "kustomization.yml", "Kustomization"}, d.Name()) {
			files = append(files, p)
		}
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, files, "k8s/base has no kustomization file")
	for _, file := range files {
		for _, k := range readYAML(t, file) {
			var refs []string
			for _, key := range []string{"resources", "bases", "components", "patchesStrategicMerge"} {
				list, _ := k[key].([]any)
				for _, r := range list {
					refs = append(refs, r.(string))
				}
			}
			for _, key := range []string{"patches", "patchesJson6902"} {
				list, _ := k[key].([]any)
				for _, p := range list {
					if s, ok := get(p, "path").(string); ok {
						refs = append(refs, s)
					}
				}
			}
			for _, ref := range refs {
				assert.False(t, unsafeKustomizeRef(ref), "%s: bifrost refuses the reference %q", file, ref)
			}
		}
	}
}

// The base is exactly the Deployment, its Service and gray-config.
func TestBaseObjects(t *testing.T) {
	assert.Equal(t, []string{"ConfigMap/gray-config", "Deployment/gray", "Service/gray"}, kindsAndNames(baseObjs(t)))
}

// One container, gray, from the fleet's gray image at the tag that does not
// exist, listening on 3000. bifrost's renderer requires the container's name
// and the image's name.
func TestBaseDeploymentShape(t *testing.T) {
	d := grayDeployment(t, baseObjs(t))
	c := onlyContainer(t, d, "gray")
	assert.Equal(t, baseImage, c["image"])
	assert.Equal(t, []any{map[string]any{"containerPort": 3000}}, c["ports"])
	assert.Equal(t, map[string]any{"app": "gray"}, get(d, "spec", "selector", "matchLabels"))
	assert.Equal(t, map[string]any{"app": "gray"}, get(d, "spec", "template", "metadata", "labels"))
}

// Every probe asks /api/live, an HTTP GET on 3000 that never touches the
// database: a probe that did, every few seconds, would keep Neon's compute
// from ever suspending, in staging, production and every preview. The
// server has no other probe, and no route that touches the database
// without a caller. Readiness on /api/live loses
// nothing: with one replica there is no other pod to send requests to; the
// server listens only once its start-up checks of the database have
// passed; and a terminating pod leaves the Service's endpoints whatever its
// probe says. The start-up probe gives the server at least 10 s more than
// its own start-up timeout to begin listening, so that a server still
// reaching the database is never restarted by the probe: it refuses by
// itself first.
func TestBaseProbes(t *testing.T) {
	c := onlyContainer(t, grayDeployment(t, baseObjs(t)), "gray")
	for _, probe := range []string{"startupProbe", "livenessProbe", "readinessProbe"} {
		p, ok := c[probe].(map[string]any)
		require.True(t, ok, "no %s", probe)
		assert.Equal(t, map[string]any{"path": "/api/live", "port": 3000}, p["httpGet"],
			"%s: only /api/live, which never touches the database", probe)
		for _, other := range []string{"exec", "tcpSocket", "grpc"} {
			assert.NotContains(t, p, other, probe)
		}
	}
	startup := c["startupProbe"].(map[string]any)
	period, _ := startup["periodSeconds"].(int)
	failures, _ := startup["failureThreshold"].(int)
	budget := time.Duration(period*failures) * time.Second
	assert.GreaterOrEqual(t, budget, serverDuration(t, "startupTimeout")+10*time.Second,
		"the start-up probe gives up before, or too soon after, the server's own start-up checks can")
}

// Requests 128 Mi and 5 m of CPU; a memory limit of 512 Mi and no CPU limit.
func TestBaseResources(t *testing.T) {
	c := onlyContainer(t, grayDeployment(t, baseObjs(t)), "gray")
	assert.Equal(t, map[string]any{
		"requests": map[string]any{"memory": "128Mi", "cpu": "5m"},
		"limits":   map[string]any{"memory": "512Mi"},
	}, c["resources"])
}

// appSecurityContext is the server's container's security context, in every
// environment; the migrate Job's is the same.
var appSecurityContext = map[string]any{
	"runAsNonRoot":             true,
	"runAsUser":                1001,
	"allowPrivilegeEscalation": false,
	"readOnlyRootFilesystem":   true,
	"capabilities":             map[string]any{"drop": []any{"ALL"}},
}

// Non-root as user 1001 (the image's USER), no privilege escalation, a
// read-only root file system, every capability dropped.
func TestBaseSecurityContext(t *testing.T) {
	c := onlyContainer(t, grayDeployment(t, baseObjs(t)), "gray")
	assert.Equal(t, appSecurityContext, c["securityContext"])
}

// assertPodHardened checks the pod-level settings every pod of Gray's has:
// no service account token mounted, since neither the server nor migrate
// calls the Kubernetes API (the CSI driver's GCP provider mints its own
// token for the pod's account, and GKE's metadata server needs none), and
// the container runtime's default seccomp profile.
func assertPodHardened(t *testing.T, o obj) {
	t.Helper()
	spec := podSpec(t, o)
	id := fmt.Sprintf("%v %v", o["kind"], get(o, "metadata", "name"))
	assert.Equal(t, false, spec["automountServiceAccountToken"], "%s mounts a service account token", id)
	assert.Equal(t, map[string]any{"seccompProfile": map[string]any{"type": "RuntimeDefault"}},
		spec["securityContext"], "%s: the pod's security context", id)
}

// The server's pod mounts no service account token and runs under the
// runtime's default seccomp profile.
func TestBasePodHardening(t *testing.T) {
	assertPodHardened(t, grayDeployment(t, baseObjs(t)))
}

// The pod may run on spot nodes, as the fleet's do.
func TestBaseToleratesSpot(t *testing.T) {
	spec := podSpec(t, grayDeployment(t, baseObjs(t)))
	assert.Equal(t, []any{map[string]any{"key": "cloud.google.com/gke-spot", "operator": "Equal",
		"value": "true", "effect": "NoSchedule"}}, spec["tolerations"])
}

// The grace period, 40 s, outlasts the server's shutdown: SHUTDOWN_DELAY,
// which no manifest sets, so its default, then the drain. There is no
// preStop hook: the server covers the moment after SIGTERM itself, and the
// image has no shell.
func TestShutdownGracePeriod(t *testing.T) {
	d := grayDeployment(t, baseObjs(t))
	spec := podSpec(t, d)
	assert.Equal(t, 40, spec["terminationGracePeriodSeconds"])
	assert.NotContains(t, onlyContainer(t, d, "gray"), "lifecycle")

	grace := time.Duration(spec["terminationGracePeriodSeconds"].(int)) * time.Second
	shutdown := serverDuration(t, "defaultShutdownDelay") + serverDuration(t, "drainTimeout")
	assert.Greater(t, grace, shutdown, "the pod would be killed before the server has drained")

	// Every manifest, decoded, so that a comment may name it.
	for _, file := range manifestFiles(t) {
		assert.NotContains(t, rendered(t, readYAML(t, file)), "SHUTDOWN_DELAY",
			"%s sets it: the grace period is sized for its default", file)
	}
}

// manifestFiles lists every YAML file under k8s/.
func manifestFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(filepath.Join(repoRoot(t), "k8s"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (strings.HasSuffix(p, ".yaml") || strings.HasSuffix(p, ".yml")) {
			files = append(files, p)
		}
		return err
	})
	require.NoError(t, err)
	require.NotEmpty(t, files, "no manifests under k8s/")
	return files
}

// One replica, because sign-in's state, its budget for calls to identity and
// the filter limiter are per process; a deploy adds one pod and never removes
// the old one first.
func TestOneReplicaOneSurge(t *testing.T) {
	d := grayDeployment(t, baseObjs(t))
	assert.Equal(t, 1, get(d, "spec", "replicas"))
	assert.Equal(t, map[string]any{"type": "RollingUpdate",
		"rollingUpdate": map[string]any{"maxSurge": 1, "maxUnavailable": 0}}, get(d, "spec", "strategy"))
}

// bifrost's preview patch removes the pod's volumes and the container's
// volumeMounts outright: the CSI volume secrets-store must be the only volume,
// mounted once, or a preview would lose whatever else was there.
func TestBaseSecretsStoreIsTheOnlyVolume(t *testing.T) {
	d := grayDeployment(t, baseObjs(t))
	assert.Equal(t, []any{map[string]any{"name": "secrets-store",
		"csi": map[string]any{"driver": "secrets-store.csi.k8s.io", "readOnly": true}}}, podSpec(t, d)["volumes"])
	assert.Equal(t, []any{map[string]any{"name": "secrets-store", "mountPath": "/mnt/secrets", "readOnly": true}},
		onlyContainer(t, d, "gray")["volumeMounts"])
}

// bifrost replaces the container's envFrom for a preview and leaves env
// alone, so the container takes its whole environment through envFrom.
func TestBaseContainerUsesOnlyEnvFrom(t *testing.T) {
	c := onlyContainer(t, grayDeployment(t, baseObjs(t)), "gray")
	assert.NotContains(t, c, "env")
	assert.Equal(t, []any{map[string]any{"configMapRef": map[string]any{"name": "gray-config"}}}, c["envFrom"])
}

// Migrations belong to the overlays' Job, and the backup to production's
// CronJob; previews, which render only the base, migrate in an initContainer
// bifrost adds, and bifrost's permissions allow no Job.
func TestBaseHasNothingAboutMigrations(t *testing.T) {
	objs := baseObjs(t)
	assert.Empty(t, all(objs, "Job"))
	assert.Empty(t, all(objs, "CronJob"))
	assert.Empty(t, all(objs, "ServiceAccount"))
	spec := podSpec(t, grayDeployment(t, objs))
	assert.NotContains(t, spec, "serviceAccountName")
	assert.NotContains(t, spec, "initContainers")
	assert.NotContains(t, strings.ToLower(rendered(t, objs)), "migrate")
}

// bifrost puts the first ConfigMap it finds first in a preview's envFrom.
func TestBaseHasOneConfigMap(t *testing.T) {
	cms := all(baseObjs(t), "ConfigMap")
	require.Len(t, cms, 1)
	assert.Equal(t, "gray-config", get(cms[0], "metadata", "name"))
}

// The Service is reachable only inside the cluster: port 80 to the
// container's 3000, selecting the Deployment's pods.
func TestServiceIsClusterIP(t *testing.T) {
	objs := baseObjs(t)
	svc := one(t, objs, "Service", "gray")
	assert.Equal(t, "ClusterIP", get(svc, "spec", "type"))
	assert.Equal(t, []any{map[string]any{"port": 80, "targetPort": 3000}}, get(svc, "spec", "ports"))
	assert.Equal(t, map[string]any{"app": "gray"}, get(svc, "spec", "selector"))
	assert.Equal(t, get(svc, "spec", "selector"), get(grayDeployment(t, objs), "spec", "template", "metadata", "labels"))
}

// gray-config's PORT, the port the server listens on, is the container's
// port, every probe's and the Service's target.
func TestPortAgreesEverywhere(t *testing.T) {
	objs := baseObjs(t)
	port := get(one(t, objs, "ConfigMap", "gray-config"), "data", "PORT")
	require.Equal(t, "3000", port)
	c := onlyContainer(t, grayDeployment(t, objs), "gray")
	assert.Equal(t, 3000, get(c, "ports", 0, "containerPort"))
	for _, probe := range []string{"startupProbe", "livenessProbe", "readinessProbe"} {
		assert.Equal(t, 3000, get(c, probe, "httpGet", "port"), probe)
	}
	assert.Equal(t, 3000, get(one(t, objs, "Service", "gray"), "spec", "ports", 0, "targetPort"))
}
