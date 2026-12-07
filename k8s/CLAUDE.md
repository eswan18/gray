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
  on the container, only `envFrom`; exactly one ConfigMap; no Job or
  CronJob, no service account, nothing about migrations or backups; and
  every kustomize reference a plain relative path inside `k8s/base`.
- The owner's connection string reaches only the migrate Job and, in
  production alone, the backup CronJob `gray-backup`, and each only as a
  file: both run under the migrate account, `gray-<env>-migrate-ksa`, and
  mount its SecretProviderClass, `gray-<env>-migrate`, which has no
  `secretObjects`; the backup mounts it in its `backup-dump` container
  alone; and each names the file in `DATABASE_URL_FILE`. Nothing else
  mounts the class (`TestOwnerCredentialReachesOnlyTheJobAndTheBackup`).
  Never sync it to a Kubernetes Secret, put it in an environment variable,
  or mount it in the Deployment.
- The application's synced Secret, `gray-<env>-secrets`, has exactly the
  keys `DATABASE_URL`, `IDP_CLIENT_ID` and `IDP_CLIENT_SECRET`: bifrost
  copies it into every preview, which reads it through `envFrom`.
- The Sentry DSN reaches the server only as a file: the app's class
  `gray-<env>-secrets` maps `gray_<env>_sentry_dsn` to `SENTRY_DSN`,
  never in `secretObjects`, so that the synced Secret, and every
  preview's copy, keeps its three keys; each ConfigMap's
  `SENTRY_DSN_FILE` names `/mnt/secrets/SENTRY_DSN`. The class names the
  secret only once it exists in Secret Manager, a step of the runbook's
  "Feedback and error tracking: turning it on": a class naming a missing
  secret fails the pod's mount, and the rollout with it
  (`TestAppSecretKeys` takes the class with or without it).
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
  `GET /api/live`, which never touches the database (`TestBaseProbes`): a
  check that touched it every few seconds or every minute would keep
  Neon's compute from ever suspending, which on the free tier exhausts the
  month's compute and then suspends production. The server has no route
  that touches the database without a caller, and nothing it does on its
  own, on a timer or at idle, may touch the database either. One periodic job
  does, by the owner's decision, and no other may: production's backup
  CronJob, once a day, which wakes the compute for about 0.8 of the free
  plan's 100 CU-hours a month. `TestBackupRunsAtMostOnceADay` holds its
  schedule to one run a day, in UTC, ending before GKE's maintenance
  window (08:00 to 12:00 UTC) however late it starts. Never run it more
  often, and never add a second.
- The backup (`k8s/prod/backup-cronjob.yaml`, runbook "Backups") is two
  containers in one pod, each doing one thing: `backup-dump`, the smoke
  test's Postgres, runs `pg_dump` into an in-memory volume, and
  `backup-upload`, `curlimages/curl`, puts the dump in the bucket with a
  token from GKE's metadata server and one `PUT` of Cloud Storage's XML
  API, create-only (`x-goog-if-generation-match: 0`) and checked against
  the dump's MD5. The account holds `roles/storage.objectCreator` on the
  bucket and nothing else there, so it can add a dump and never read,
  list, replace or delete one; `gcloud storage cp` would need
  `storage.objects.get` and `.list` too, so it is not used. Keep these
  names: infra's log alert on `gray-prod` matches the containers by them.
  Each container ends by printing one line in `gray-server migrate`'s
  text form, `level=INFO` with the object and its size, or, from its exit
  trap, on any failure, exactly one `level=ERROR`, which the alert
  matches; never the connection string, the token or any data, and so no
  `set -x`. pg_dump's own output has the password struck from it, since
  libpq quotes a malformed connection string's parts. Kubernetes expands
  `$(NAME)` and `$$` in a command, so neither script may hold one
  (`TestBackupScriptsSurviveKubernetesExpansion`). The bucket is named
  once, in the upload's `BUCKET` (`TestBackupBucketIsNamedOnce`).
  `internal/dbtest` runs both scripts as the manifest has them, the dump
  against a real database and restored as the runbook restores it
  (`TestBackupRestoresFaithfully`, with the runbook's `after-restore.sql`
  and `check.sql`), and every failure path
  (`TestBackupDumpFailsLoudly`, `TestBackupUploadFailsLoudly`): change a
  script, pg_dump's flags or those two files together, and run them.
- `k8s/argocd/` is applied by hand, never synced.
