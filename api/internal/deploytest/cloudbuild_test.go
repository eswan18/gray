package deploytest

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// fleetImage is the server's image in the fleet's registry, without a tag.
const fleetImage = "us-central1-docker.pkg.dev/ethans-services/containers/gray"

// pinnedImage matches an image reference pinned by its SHA-256 digest.
var pinnedImage = regexp.MustCompile(`^[^\s@]+@sha256:[0-9a-f]{64}$`)

// cloudBuild is one of the Cloud Build configurations, which run one bash
// step.
type cloudBuild struct {
	file   string
	doc    obj
	step   obj
	script string // the step's script as written, before substitution
}

// readCloudBuild reads file and checks what both configurations share: Cloud
// Logging only; one substitution, _IMAGE, the fleet's gray image; no secret;
// one step, on a pinned builder image, running bash -c with a script that
// pins every image it names.
func readCloudBuild(t *testing.T, file string) cloudBuild {
	t.Helper()
	docs := readYAML(t, file)
	if len(docs) != 1 {
		t.Fatalf("%s: want one document, got %d", file, len(docs))
	}
	doc := docs[0]
	if got := get(doc, "options", "logging"); got != "CLOUD_LOGGING_ONLY" {
		t.Errorf("%s: options.logging is %v, want CLOUD_LOGGING_ONLY", file, got)
	}
	subs, _ := get(doc, "substitutions").(map[string]any)
	if len(subs) != 1 || subs["_IMAGE"] != fleetImage {
		t.Errorf("%s: substitutions are %v, want only _IMAGE: %s", file, subs, fleetImage)
	}
	if _, ok := doc["availableSecrets"]; ok {
		t.Errorf("%s: has availableSecrets; the image's build needs no secret", file)
	}
	steps, _ := doc["steps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("%s: want exactly one step, got %d", file, len(steps))
	}
	step, ok := steps[0].(map[string]any)
	if !ok {
		t.Fatalf("%s: the step is a %T", file, steps[0])
	}
	if _, ok := step["secretEnv"]; ok {
		t.Errorf("%s: the step has secretEnv", file)
	}
	if name, _ := step["name"].(string); !pinnedImage.MatchString(name) {
		t.Errorf("%s: the step's image %q is not pinned by digest", file, name)
	}
	if got := step["entrypoint"]; got != "bash" {
		t.Errorf("%s: the step's entrypoint is %v, want bash", file, got)
	}
	args, _ := step["args"].([]any)
	if len(args) != 2 || args[0] != "-c" {
		t.Fatalf("%s: the step's args are %v, want [-c, <script>]", file, args)
	}
	script, _ := args[1].(string)
	images := regexp.MustCompile(`image=(\S+)`).FindAllStringSubmatch(script, -1)
	if len(images) == 0 {
		t.Errorf("%s: the script names no BuildKit image, so buildx would pull an unpinned one", file)
	}
	for _, m := range images {
		if !pinnedImage.MatchString(m[1]) {
			t.Errorf("%s: the script's image %q is not pinned by digest", file, m[1])
		}
	}
	return cloudBuild{file: file, doc: doc, step: step, script: script}
}

// substitute does to the script what Cloud Build does before bash runs it:
// ${_IMAGE} and ${SHORT_SHA} become their values, and $$ becomes $. Any
// other $ fails the test: it would be a substitution this test does not
// simulate, or a shell variable Cloud Build would try to substitute.
func (cb cloudBuild) substitute(t *testing.T, shortSHA string) string {
	t.Helper()
	values := map[string]string{"${_IMAGE}": fleetImage, "${SHORT_SHA}": shortSHA}
	var out strings.Builder
	for s := cb.script; s != ""; {
		i := strings.IndexByte(s, '$')
		if i < 0 {
			out.WriteString(s)
			break
		}
		out.WriteString(s[:i])
		s = s[i:]
		if strings.HasPrefix(s, "$$") {
			out.WriteByte('$')
			s = s[2:]
			continue
		}
		matched := false
		for name, value := range values {
			if strings.HasPrefix(s, name) {
				out.WriteString(value)
				s, matched = s[len(name):], true
				break
			}
		}
		if !matched {
			t.Fatalf("%s: the script has a $ that is neither $$ nor ${_IMAGE} or ${SHORT_SHA}: %.30q", cb.file, s)
		}
	}
	return out.String()
}

// run runs the script as Cloud Build would with SHORT_SHA set to shortSHA,
// with a docker that only records its arguments, and nothing else on PATH.
// It returns each docker call's arguments, the script's output and its
// error.
func (cb cloudBuild) run(t *testing.T, shortSHA string) (calls [][]string, output string, err error) {
	t.Helper()
	bash, lookErr := exec.LookPath("bash")
	if lookErr != nil {
		t.Fatalf("deploytest: the Cloud Build tests run the build's script with bash: %v", lookErr)
	}
	dir := t.TempDir()
	bin, record := filepath.Join(dir, "bin"), filepath.Join(dir, "docker-calls")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// One line per call, its arguments separated by the unit separator.
	fake := "#!/bin/sh\nprintf '%s\\037' \"$@\" >>\"$DOCKER_CALLS\"\nprintf '\\n' >>\"$DOCKER_CALLS\"\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bash, "-c", cb.substitute(t, shortSHA))
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + bin, "DOCKER_CALLS=" + record}
	out, err := cmd.CombinedOutput()
	data, readErr := os.ReadFile(record)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		t.Fatal(readErr)
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if line != "" {
			calls = append(calls, strings.Split(strings.TrimSuffix(line, "\x1f"), "\x1f"))
		}
	}
	return calls, string(out), err
}

// buildxBuild is a `docker buildx build` call's options.
type buildxBuild struct {
	tags, cacheFrom, cacheTo, buildArgs []string
	push                                bool
	context                             string
}

// runBuild runs the script with SHORT_SHA abc1234, which must succeed by
// calling docker exactly twice: buildx create, with the docker-container
// driver and a pinned BuildKit image, then buildx build, whose options it
// returns.
func (cb cloudBuild) runBuild(t *testing.T) buildxBuild {
	t.Helper()
	calls, output, err := cb.run(t, "abc1234")
	if err != nil {
		t.Fatalf("%s: the script failed with SHORT_SHA abc1234: %v\n%s", cb.file, err, output)
	}
	if len(calls) != 2 {
		t.Fatalf("%s: want docker called twice (buildx create, buildx build), got %q", cb.file, calls)
	}
	create := calls[0]
	if len(create) < 2 || create[0] != "buildx" || create[1] != "create" {
		t.Fatalf("%s: the first docker call is %q, not buildx create", cb.file, create)
	}
	driver, opts, use := "", []string(nil), false
	for i := 2; i < len(create); i++ {
		flag, value, hasValue := strings.Cut(create[i], "=")
		if !strings.HasPrefix(flag, "--") {
			t.Fatalf("%s: buildx create has an argument the test does not know: %q", cb.file, create[i])
		}
		switch flag {
		case "--use":
			use = true
			continue
		case "--driver", "--driver-opt":
		default:
			t.Fatalf("%s: buildx create has an option the test does not know: %q", cb.file, create[i])
		}
		if !hasValue {
			if i+1 >= len(create) {
				t.Fatalf("%s: buildx create's %s has no value", cb.file, flag)
			}
			i++
			value = create[i]
		}
		if flag == "--driver" {
			driver = value
		} else {
			opts = append(opts, value)
		}
	}
	if !use || driver != "docker-container" {
		t.Errorf("%s: buildx create %q: want --use and --driver docker-container, whose BuildKit can export a registry cache", cb.file, create)
	}
	if len(opts) != 1 || !strings.HasPrefix(opts[0], "image=") || !pinnedImage.MatchString(strings.TrimPrefix(opts[0], "image=")) {
		t.Errorf("%s: buildx create's driver options are %q, want one: image=<BuildKit pinned by digest>", cb.file, opts)
	}

	args := calls[1]
	if len(args) < 2 || args[0] != "buildx" || args[1] != "build" {
		t.Fatalf("%s: the second docker call is %q, not buildx build", cb.file, args)
	}
	var b buildxBuild
	lists := map[string]*[]string{"-t": &b.tags, "--tag": &b.tags, "--cache-from": &b.cacheFrom,
		"--cache-to": &b.cacheTo, "--build-arg": &b.buildArgs}
	for i := 2; i < len(args); i++ {
		arg := args[i]
		if arg == "--push" {
			b.push = true
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			if b.context != "" {
				t.Fatalf("%s: buildx build has two contexts: %q", cb.file, args)
			}
			b.context = arg
			continue
		}
		flag, value, hasValue := strings.Cut(arg, "=")
		list, ok := lists[flag]
		if !ok {
			t.Fatalf("%s: buildx build has an option the test does not know: %q", cb.file, arg)
		}
		if !hasValue {
			if i+1 >= len(args) {
				t.Fatalf("%s: buildx build's %s has no value", cb.file, flag)
			}
			i++
			value = args[i]
		}
		*list = append(*list, value)
	}
	if b.context != "." {
		t.Errorf("%s: buildx build's context is %q, want . (the repository, filtered by .dockerignore)", cb.file, b.context)
	}
	if !b.push {
		t.Errorf("%s: buildx build does not --push", cb.file)
	}
	if !slices.Equal(b.buildArgs, []string{"GIT_SHA=abc1234"}) {
		t.Errorf("%s: build arguments %q, want only GIT_SHA=${SHORT_SHA}, which the binary logs as its build", cb.file, b.buildArgs)
	}
	if want := []string{"type=registry,ref=" + fleetImage + ":buildcache"}; !slices.Equal(b.cacheFrom, want) {
		t.Errorf("%s: --cache-from %q, want %q", cb.file, b.cacheFrom, want)
	}
	return b
}

// The mainline build tags the image with the commit's short SHA, the tag the
// staging Image Updater takes, pushes it, and reads and writes the layer
// cache, every layer of every stage (mode=max).
func TestCloudBuildMainline(t *testing.T) {
	cb := readCloudBuild(t, "cloudbuild.yaml")
	b := cb.runBuild(t)
	if want := []string{fleetImage + ":abc1234"}; !slices.Equal(b.tags, want) {
		t.Errorf("tags %q, want %q", b.tags, want)
	}
	if want := []string{"type=registry,ref=" + fleetImage + ":buildcache,mode=max"}; !slices.Equal(b.cacheTo, want) {
		t.Errorf("--cache-to %q, want %q", b.cacheTo, want)
	}
}

// The preview build reads the mainline cache but never writes it, and tags
// the image only preview-<short SHA>, which the staging Image Updater's
// pattern refuses: never the bare short SHA.
func TestCloudBuildPreview(t *testing.T) {
	cb := readCloudBuild(t, "cloudbuild-preview.yaml")
	b := cb.runBuild(t)
	if want := []string{fleetImage + ":preview-abc1234"}; !slices.Equal(b.tags, want) {
		t.Errorf("tags %q, want only %q", b.tags, want)
	}
	if len(b.cacheTo) != 0 {
		t.Errorf("--cache-to %q: a preview must not write the mainline cache", b.cacheTo)
	}
	if strings.Contains(cb.script, "${_IMAGE}:${SHORT_SHA}") {
		t.Error("the preview script names the bare ${_IMAGE}:${SHORT_SHA}")
	}
}

// A build whose SHORT_SHA is empty, as Cloud Build leaves it for a build
// with no commit, or is not a short SHA fails before docker runs, saying
// why, rather than pushing gray: or gray:preview-.
func TestCloudBuildRefusesABuildWithoutItsCommit(t *testing.T) {
	for _, file := range []string{"cloudbuild.yaml", "cloudbuild-preview.yaml"} {
		cb := readCloudBuild(t, file)
		for _, sha := range []string{"", "abc123", "main", "abc1234 x"} {
			calls, output, err := cb.run(t, sha)
			if err == nil {
				t.Errorf("%s: SHORT_SHA %q: the script succeeded", file, sha)
			}
			if len(calls) != 0 {
				t.Errorf("%s: SHORT_SHA %q: docker ran: %q", file, sha, calls)
			}
			if !strings.Contains(output, "SHORT_SHA") {
				t.Errorf("%s: SHORT_SHA %q: the failure does not name SHORT_SHA: %s", file, sha, output)
			}
		}
	}
}
