package deploytest

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seeded says whether the Applications carry their seed image: false until
// the second merge (docs/deploy-runbook.md, step 8), which adds the seed to
// both Applications and sets this to true in the same commit. While it is
// false, neither Application may name an image; once it is true, both must
// name the same real build, and a seed left out, half done or not a commit's
// tag fails TestApplicationsSeedImage.
const seeded = false

// bareSHA is the form of the tags the mainline build pushes and the staging
// Image Updater takes.
var bareSHA = regexp.MustCompile(`^[a-f0-9]{7,}$`)

// applications are the two Applications, by name.
func applications(t *testing.T) map[string]obj {
	t.Helper()
	out := map[string]obj{}
	for _, o := range readYAML(t, "k8s/argocd/applications.yaml") {
		require.Equal(t, "Application", o["kind"])
		name, _ := get(o, "metadata", "name").(string)
		require.NotContains(t, out, name, "two Applications named %s", name)
		out[name] = o
	}
	return out
}

// imageUpdaters are the ImageUpdaters in k8s/argocd/image-updater.yaml.
func imageUpdaters(t *testing.T) []obj {
	t.Helper()
	return readYAML(t, "k8s/argocd/image-updater.yaml")
}

// Two Applications, gray-staging and gray-prod, each following main's
// k8s/<env> into gray-<env> in this cluster, syncing automatically, pruning
// and healing, and retrying a failed sync with backoff: ArgoCD does not
// otherwise retry a failed automated sync of the same commit, so one
// transient migration failure would leave the environment stuck.
func TestApplications(t *testing.T) {
	apps := applications(t)
	require.Len(t, apps, 2)
	for _, env := range envs {
		name := "gray-" + env
		app, ok := apps[name]
		require.True(t, ok, "no Application %s", name)
		assert.Equal(t, "argoproj.io/v1alpha1", app["apiVersion"], name)
		assert.Equal(t, "argocd", get(app, "metadata", "namespace"), name)
		assert.Nil(t, get(app, "metadata", "finalizers"), "%s: deleting it must not delete its workloads", name)
		assert.Equal(t, "default", get(app, "spec", "project"), name)
		assert.Equal(t, "https://github.com/eswan18/gray", get(app, "spec", "source", "repoURL"), name)
		assert.Equal(t, "main", get(app, "spec", "source", "targetRevision"), name)
		assert.Equal(t, "k8s/"+env, get(app, "spec", "source", "path"), name)
		assert.Equal(t, map[string]any{"server": "https://kubernetes.default.svc", "namespace": name},
			get(app, "spec", "destination"), name)
		assert.Equal(t, map[string]any{
			"automated": map[string]any{"prune": true, "selfHeal": true},
			"retry": map[string]any{"limit": 5, "backoff": map[string]any{
				"duration": "30s", "factor": 2, "maxDuration": "10m"}},
		}, get(app, "spec", "syncPolicy"), name)
	}
}

// Before the second merge neither Application names an image, so applying
// them early would run nothing (the base's tag cannot be pulled); after it,
// both name the same real build, the field bif promote and the Image Updater
// write afterwards.
func TestApplicationsSeedImage(t *testing.T) {
	apps := applications(t)
	tags := map[string]string{}
	for _, env := range envs {
		name := "gray-" + env
		images, hasImages := get(apps[name], "spec", "source", "kustomize", "images").([]any)
		if !seeded {
			assert.Nil(t, get(apps[name], "spec", "source", "kustomize"),
				"%s carries a seed, but seeded is false: the second merge sets both seeds and seeded together", name)
			continue
		}
		require.True(t, hasImages && len(images) == 1, "%s: want exactly one seed image, got %v", name, images)
		entry, _ := images[0].(string)
		imageName, ref, ok := strings.Cut(entry, "=")
		require.True(t, ok, "%s: the seed %q is not <image>=<image>:<tag>", name, entry)
		assert.Equal(t, fleetImage, imageName, name)
		repo, tag, ok := strings.Cut(ref, ":")
		require.True(t, ok, "%s: the seed %q has no tag", name, entry)
		assert.Equal(t, fleetImage, repo, name)
		assert.Regexp(t, bareSHA, tag, "%s: the seed must be a mainline build's tag, a bare short SHA", name)
		tags[env] = tag
	}
	if seeded {
		assert.Equal(t, tags["staging"], tags["prod"], "both Applications start from the same first build")
	}
}

// One ImageUpdater, for staging alone: production moves only by bif promote.
// It takes the newest build whose tag is a bare short SHA.
func TestImageUpdaterIsStagingOnly(t *testing.T) {
	updaters := imageUpdaters(t)
	require.Len(t, updaters, 1)
	u := updaters[0]
	assert.Equal(t, "ImageUpdater", u["kind"])
	assert.Equal(t, "argocd-image-updater.argoproj.io/v1alpha1", u["apiVersion"])
	assert.Equal(t, "gray-staging", get(u, "metadata", "name"))
	assert.Equal(t, "argocd", get(u, "metadata", "namespace"))
	assert.Equal(t, map[string]any{
		"writeBackConfig": map[string]any{"method": "argocd"},
		"applicationRefs": []any{map[string]any{
			"namePattern": "gray-staging",
			"images": []any{map[string]any{
				"alias":     "gray",
				"imageName": fleetImage,
				"commonUpdateSettings": map[string]any{
					"updateStrategy": "newest-build",
					"allowTags":      "regexp:^[a-f0-9]{7,}$",
				},
			}},
		}},
	}, u["spec"])
}

// The Image Updater's pattern takes the tag the mainline build pushes and
// none that a preview build, the layer cache or the base's tripwire uses, so
// a preview image can never reach staging.
func TestPreviewTagsNeverMatchTheUpdater(t *testing.T) {
	allow, _ := get(imageUpdaters(t)[0], "spec", "applicationRefs", 0, "images", 0, "commonUpdateSettings", "allowTags").(string)
	pattern, ok := strings.CutPrefix(allow, "regexp:")
	require.True(t, ok, "allowTags %q is not a regexp: pattern", allow)
	re := regexp.MustCompile(pattern)

	tagOf := func(file string) string {
		b := readCloudBuild(t, file).runBuild(t)
		require.Len(t, b.tags, 1)
		_, tag, _ := strings.Cut(strings.TrimPrefix(b.tags[0], fleetImage), ":")
		return tag
	}
	for _, tag := range []string{"abc1234", "0123456789abcdef0123456789abcdef01234567", tagOf("cloudbuild.yaml")} {
		assert.True(t, re.MatchString(tag), "the updater refuses the mainline tag %q", tag)
	}
	for _, tag := range []string{"preview-abc1234", tagOf("cloudbuild-preview.yaml"), "buildcache", "override-required",
		"latest", "abc123", "ABC1234"} {
		assert.False(t, re.MatchString(tag), "the updater would take %q", tag)
	}
}

// Every place that names the server's image names the same one: the base,
// each overlay's Deployment and Job, both Cloud Build files, the Image
// Updater and any seed. ArgoCD's override and bifrost's match it by name.
func TestImageNameAgreesEverywhere(t *testing.T) {
	name := func(ref string) string {
		repo, _, _ := strings.Cut(ref, ":")
		return repo
	}
	assert.Equal(t, fleetImage, name(onlyContainer(t, grayDeployment(t, baseObjs(t)), "gray")["image"].(string)), "base")
	forEachEnv(t, func(t *testing.T, env string, objs []obj) {
		assert.Equal(t, fleetImage, name(onlyContainer(t, grayDeployment(t, objs), "gray")["image"].(string)))
		assert.Equal(t, fleetImage, name(onlyContainer(t, migrateJob(t, objs), "migrate")["image"].(string)))
	})
	for _, file := range []string{"cloudbuild.yaml", "cloudbuild-preview.yaml"} {
		assert.Equal(t, fleetImage, get(readCloudBuild(t, file).doc, "substitutions", "_IMAGE"), file)
	}
	assert.Equal(t, fleetImage, get(imageUpdaters(t)[0], "spec", "applicationRefs", 0, "images", 0, "imageName"))
	for name, app := range applications(t) {
		images, _ := get(app, "spec", "source", "kustomize", "images").([]any)
		for _, entry := range images {
			before, _, _ := strings.Cut(entry.(string), "=")
			assert.Equal(t, fleetImage, before, "%s's seed", name)
		}
	}
}

// ArgoCD's image override, `kustomize edit set image` in the overlay before
// it builds, as the Application's kustomize.images makes it run, retags both
// the Deployment and the migrate Job, so a build always migrates with its
// own binary.
func TestImageOverrideReachesJobAndDeployment(t *testing.T) {
	for _, env := range envs {
		t.Run(env, func(t *testing.T) {
			kustomize := requireKustomize(t)
			objs := buildCopy(t, []string{"base", env}, func(root string) {
				cmd := exec.Command(kustomize, "edit", "set", "image", fleetImage+"="+fleetImage+":abc1234")
				cmd.Dir = filepath.Join(root, "k8s", env)
				out, err := cmd.CombinedOutput()
				require.NoError(t, err, "%s", out)
			}, "k8s/"+env)
			assert.Equal(t, fleetImage+":abc1234", onlyContainer(t, grayDeployment(t, objs), "gray")["image"])
			assert.Equal(t, fleetImage+":abc1234", onlyContainer(t, migrateJob(t, objs), "migrate")["image"])
		})
	}
}
