// Package deploytest tests the deployment's files: the Cloud Build
// configurations (cloudbuild.yaml and cloudbuild-preview.yaml) and the
// Kubernetes manifests under k8s/, rendered by the kustomize binary as ArgoCD
// and bifrost's preview renderer render them; CI's workflow
// (.github/workflows/pr-checks.yml): its web jobs, its Go jobs' shards, and
// the gates that stand for each; and Dependabot's configuration
// (.github/dependabot.yml). Every other file in it is a test, so it adds
// nothing to any build.
//
// A test that renders manifests needs kustomize on PATH. Without it the test
// is skipped, unless GRAY_REQUIRE_KUSTOMIZE is 1, as it is in CI; then it
// fails. Run them with
//
//	cd api && GRAY_REQUIRE_KUSTOMIZE=1 go test -count=1 ./internal/deploytest/
//
// The package may import internal/config, to prove that each environment's
// configuration loads, and nothing else from this module.
package deploytest
