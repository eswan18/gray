# Working on the deployment

`README.md`'s "Deploying" says how it works; `docs/deploy-runbook.md` is
what the owner does by hand. Treat every change to `k8s/` as a change to
who can reach what.

The image's rules (the `Dockerfile`, `.dockerignore` and the Cloud Build
files, at the root) are in the root `CLAUDE.md`, "The image", and the
commands that check these manifests in its "Commands";
`internal/deploytest`'s own rule is in `api/CLAUDE.md`, "Tests".

## Standing rules

- The base, `k8s/base`, is all a bifrost preview renders, and must keep to
  what bifrost's renderer requires: a Deployment named `gray` whose one
  container is named `gray`, with an image starting
  `us-central1-docker.pkg.dev/ethans-services/containers/gray:`; exactly
  one volume, `secrets-store`, mounted once on that container; no `env:`
  on the container, only `envFrom`; exactly one ConfigMap; no Job, no
  service account, nothing about migrations; and every kustomize
  reference a plain relative path inside `k8s/base`.
- The owner's connection string reaches only the migrate Job, and only as
  a file: its SecretProviderClass, `gray-<env>-migrate`, has no
  `secretObjects`, only the Job mounts it, and the Job names the file in
  `DATABASE_URL_FILE`. Never sync it to a Kubernetes Secret or mount it in
  the Deployment.
- The application's synced Secret, `gray-<env>-secrets`, has exactly the
  keys `DATABASE_URL`, `IDP_CLIENT_ID` and `IDP_CLIENT_SECRET`: bifrost
  copies it into every preview, which reads it through `envFrom`.
- No ConfigMap sets a secret, `DATABASE_URL_FILE` (a preview's migrate
  initContainer would then have both variables, which `migrate` refuses)
  or `SHUTDOWN_DELAY` (the 40-second grace period is sized for its
  default).
- A new environment variable the server must receive goes in each
  environment's `k8s/<env>/configmap-env.yaml` (the deploy design's
  section 8, and the `section8` table in
  `internal/deploytest/config_test.go`). If a preview needs a value other
  than staging's, it also goes in bifrost's registry entry for `gray`,
  under `env`. Every key a manifest sets must be one
  `config.Load` reads; `TestEnvironmentVariablesAreOnesTheServerReads`
  fails otherwise.
- `MCP_RESOURCE_URL` is the environment's `APP_BASE_URL` followed by
  `/mcp`, and its resource is registered in both identity databases
  (`docs/deploy-runbook.md`, "MCP: register, connect, check");
  `TestEnvironmentConfig` holds the first. The server serves MCP only
  when it is so, so a preview, which inherits staging's value beside its
  own `APP_BASE_URL`, serves none by construction
  (`TestPreviewConfigLoads`): never set it in bifrost's registry entry.
- Every probe, and every uptime or other periodic check, asks
  `GET /api/live`, never `GET /api/health`: `/api/health` pings the
  database, and a call every few seconds or every minute keeps Neon's
  compute from ever suspending, which on the free tier exhausts the month's
  compute and then suspends production. `TestBaseProbes` refuses
  `/api/health` anywhere under `k8s/`. Nothing the server does on its own,
  on a timer or at idle, may touch the database either.
- `k8s/argocd/` is applied by hand, never synced. Until the second merge of
  the first deploy, neither Application names an image and `seeded` in
  `internal/deploytest/argocd_test.go` is false; that merge adds the seed
  to both and sets `seeded` to true in the same commit.
