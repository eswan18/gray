package deploytest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"go.yaml.in/yaml/v3"
)

// requireKustomizeEnv, set to 1, makes a test that needs kustomize fail
// instead of skip when kustomize is not on PATH. CI sets it, so no manifest
// test can skip there unnoticed.
const requireKustomizeEnv = "GRAY_REQUIRE_KUSTOMIZE"

// obj is one decoded YAML document.
type obj = map[string]any

// repoRoot is the repository's root, three directories above this package.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("deploytest: the repository's root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "api", "go.mod")); err != nil {
		t.Fatalf("deploytest: %s is not the repository's root: %v", root, err)
	}
	return root
}

// requireKustomize returns the kustomize binary's path. It skips the test when
// kustomize is not on PATH, and fails it instead when GRAY_REQUIRE_KUSTOMIZE=1.
func requireKustomize(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("kustomize")
	if err == nil {
		return path
	}
	if os.Getenv(requireKustomizeEnv) == "1" {
		t.Fatalf("deploytest: this test needs kustomize, and %s=1 forbids skipping it: %v", requireKustomizeEnv, err)
	}
	t.Skipf("deploytest: skipping, this test needs kustomize on PATH: %v", err)
	return ""
}

// build runs `kustomize build dir` and decodes every document it prints. A
// relative dir is relative to the repository's root.
func build(t *testing.T, dir string) []obj {
	t.Helper()
	kustomize := requireKustomize(t)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(repoRoot(t), dir)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(kustomize, "build", dir)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("deploytest: kustomize build %s: %v\n%s", dir, err, stderr.String())
	}
	return decodeAll(t, "kustomize build "+dir, stdout.Bytes())
}

// buildCopy copies the named directories under k8s/ into a temporary k8s/
// tree, lets edit change it, and builds dir there. Nothing outside the copy
// can be reached, as in bifrost's in-memory renderer: a reference to anything
// else in the repository finds nothing. edit, which may be nil, gets the
// temporary root, the directory holding k8s/; dir is relative to it, as
// "k8s/overlay".
func buildCopy(t *testing.T, dirs []string, edit func(root string), dir string) []obj {
	t.Helper()
	requireKustomize(t)
	src, root := filepath.Join(repoRoot(t), "k8s"), t.TempDir()
	for _, d := range dirs {
		if !filepath.IsLocal(d) {
			t.Fatalf("deploytest: buildCopy: %q is not a directory inside k8s/", d)
		}
		copyDir(t, filepath.Join(src, d), filepath.Join(root, "k8s", d))
	}
	if edit != nil {
		edit(root)
	}
	if !filepath.IsLocal(dir) {
		t.Fatalf("deploytest: buildCopy: %q is not inside the copy", dir)
	}
	return build(t, filepath.Join(root, dir))
}

// copyDir copies the directory from, which must exist, to to: directories and
// regular files only, so that no link can reach outside the copy.
func copyDir(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(to, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(dest, 0o755)
		case d.Type().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(dest, data, 0o644)
		default:
			return fmt.Errorf("%s is neither a directory nor a regular file", path)
		}
	})
	if err != nil {
		t.Fatalf("deploytest: copy %s: %v", from, err)
	}
}

// readYAML decodes every document in a file. A relative path is relative to
// the repository's root.
func readYAML(t *testing.T, path string) []obj {
	t.Helper()
	if !filepath.IsAbs(path) {
		path = filepath.Join(repoRoot(t), path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("deploytest: %v", err)
	}
	return decodeAll(t, path, data)
}

// decodeAll decodes every non-empty YAML document in data, each of which
// must be a mapping. source names data in a failure.
func decodeAll(t *testing.T, source string, data []byte) []obj {
	t.Helper()
	var objs []obj
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for i := 0; ; i++ {
		var doc any
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return objs
		}
		if err != nil {
			t.Fatalf("deploytest: %s: document %d: %v", source, i, err)
		}
		if doc == nil {
			continue // an empty document, such as one after a trailing ---
		}
		o, ok := doc.(map[string]any)
		if !ok {
			t.Fatalf("deploytest: %s: document %d is a %T, not a mapping", source, i, doc)
		}
		objs = append(objs, o)
	}
}

// one returns the object of kind named name; it fails the test unless
// exactly one matches.
func one(t *testing.T, objs []obj, kind, name string) obj {
	t.Helper()
	var found []obj
	for _, o := range all(objs, kind) {
		if get(o, "metadata", "name") == name {
			found = append(found, o)
		}
	}
	if len(found) != 1 {
		t.Fatalf("deploytest: want exactly one %s %q, found %d", kind, name, len(found))
	}
	return found[0]
}

// all returns every object of kind, in order.
func all(objs []obj, kind string) []obj {
	var out []obj
	for _, o := range objs {
		if o["kind"] == kind {
			out = append(out, o)
		}
	}
	return out
}

// get follows path from o: a string key indexes a mapping, an int a
// sequence. It returns nil when a step is absent or o has another shape
// there.
func get(o any, path ...any) any {
	cur := o
	for _, step := range path {
		switch k := step.(type) {
		case string:
			m, ok := cur.(map[string]any)
			if !ok {
				return nil
			}
			cur = m[k]
		case int:
			s, ok := cur.([]any)
			if !ok || k < 0 || k >= len(s) {
				return nil
			}
			cur = s[k]
		default:
			panic(fmt.Sprintf("deploytest: get: path step %v is a %T, not a string or an int", step, step))
		}
	}
	return cur
}

// The helpers themselves, on a kustomization written into an empty copy:
// buildCopy builds what edit wrote, kustomize's output decodes, and one,
// all and get find what is in it. This is the only test that renders
// anything until the repository has manifests under k8s/.
func TestHarnessBuildsACopy(t *testing.T) {
	objs := buildCopy(t, nil, func(root string) {
		dir := filepath.Join(root, "k8s", "probe")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"kustomization.yaml": "resources: [configmap.yaml]\nnamespace: probe\n",
			"configmap.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: probe\n" +
				"data:\n  PORT: \"3000\"\n  LIST: on\n---\n",
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}, "k8s/probe")

	if len(objs) != 1 || len(all(objs, "ConfigMap")) != 1 || len(all(objs, "Secret")) != 0 {
		t.Fatalf("want one ConfigMap, got %v", objs)
	}
	cm := one(t, objs, "ConfigMap", "probe")
	if got := get(cm, "metadata", "namespace"); got != "probe" {
		t.Errorf("namespace %v, want probe: kustomize's transformer did not run", got)
	}
	if got := get(cm, "data", "PORT"); got != "3000" {
		t.Errorf("data.PORT %#v, want the string 3000", got)
	}
	if got := get(cm, "data", "LIST"); got != "on" {
		t.Errorf(`data.LIST %#v, want the string "on": YAML 1.1 booleans must not appear`, got)
	}
	if get(cm, "data", "MISSING") != nil || get(cm, "data", 0) != nil || get(cm, "metadata", "name", "x") != nil {
		t.Error("get found something that is not there")
	}
}

// get's path steps, on a decoded document.
func TestGet(t *testing.T) {
	doc := decodeAll(t, "literal", []byte("a:\n  b: [x, {c: y}]\n"))[0]
	for _, c := range []struct {
		path []any
		want any
	}{
		{[]any{"a", "b", 0}, "x"},
		{[]any{"a", "b", 1, "c"}, "y"},
		{[]any{"a", "b", 2}, nil},
		{[]any{"a", "b", -1}, nil},
		{[]any{"a", "z"}, nil},
		{[]any{"a", 0}, nil},
	} {
		if got := get(doc, c.path...); got != c.want {
			t.Errorf("get(%v) = %#v, want %#v", c.path, got, c.want)
		}
	}
	if _, ok := get(doc, "a").(map[string]any); !ok {
		t.Errorf("get(a) = %#v, want the mapping", get(doc, "a"))
	}
}
