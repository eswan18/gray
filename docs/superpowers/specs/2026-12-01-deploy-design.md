# Gray Tasks: Deployment — Design

**Date:** 2026-12-01
**Status:** approved by the owner on 2026-12-01, including forward-only
rollback past a migration and one replica per environment.

## 1. What and why

This is **project 5 of 5** for Gray Tasks: running the server in production
and staging on the owner's existing platform, with per-branch preview
environments. It is designed before the web app (project 4) so the server
and the command-line client can be used as soon as they are built.

Gray joins an existing fleet (Haruspex, identity, bifrost and others) on one
GKE cluster, deployed through ArgoCD and the owner's `bif` tool. The aim is
to follow that fleet's patterns exactly wherever Gray has no reason to
differ, and to say plainly where it does.

## 2. Goals, non-goals, anti-goals

**Goals**

- Production at `https://app.graytasks.com` and staging at
  `https://staging.graytasks.com` (the owner's choice of hostnames).
- A merge to `main` builds an image and rolls it to staging; production
  changes only when promoted with `bif promote`.
- Migrations applied automatically before each deploy, by something that is
  not the application.
- Preview environments through bifrost, like the rest of the fleet.
- A written runbook for every step that must be done by hand.

**Non-goals**

- The web app's build (added to the image when project 4 exists).
- Sentry, until the web app brings source maps *(my call)*.
- More than one replica, a shared session store, autoscaling.
- Changing bifrost. Gray fits what bifrost supports today.

**Anti-goals**

- The application being able to read the database owner's credential in
  staging or production.
- Any secret value, or anything that is not already public, committed to
  the repository.
- A deploy that starts serving against a database it has not migrated.

## 3. Constraints (facts about the platform, verified in its repositories)

- **Bifrost's conventions:** namespaces `gray-staging` and `gray-prod`;
  ArgoCD Applications with the same names; images tagged with the commit
  SHA and pinned through the Application's `kustomize.images`; a Cloud Build
  trigger named `gray-build`.
- **Bifrost previews** render only the repository's `k8s/base` plus the
  environment values in `k8s/staging/configmap-env.yaml`. They need a
  Deployment named `gray` whose container is named `gray` with an image
  starting `…/containers/gray:`. They copy the Kubernetes Secret
  `gray-staging-secrets` from `gray-staging`, replace its `DATABASE_URL`,
  and add `MIGRATE_DATABASE_URL`. They run migrations only as an
  initContainer in the application's pod, and bifrost's permissions do not
  allow it to create Jobs or service accounts. Preview pods have no
  Workload Identity.
- **Secrets** come from GCP Secret Manager through the Secrets Store CSI
  driver; values are added by hand. The service accounts, Workload Identity
  bindings and eight secret names for Gray are already applied: each
  environment has an application account that can read the app's three
  secrets and a separate migrate account that can read only the owner
  database URL.
- **Production traffic** arrives through a Cloudflare Tunnel whose routes
  are added by hand; **staging** is reachable only on the owner's tailnet,
  through an nginx ingress behind a Tailscale load balancer, with a
  certificate issued by DNS-01 using one Cloudflare token per DNS zone.
- **Identity** has one deployment per environment (production public,
  staging tailnet-only). A new API audience ("resource") must be an `https`
  URI. A client that requests no resource gets a token for its default
  resource. A client whose redirect URIs include a wildcard cannot skip the
  consent screen. Identity limits each caller to 300 requests a minute
  across its token and key endpoints.
- **The server** (see the server design) builds with cgo and needs a C
  thread stack of at least 8 MB, which it sets up itself and checks at
  start-up; keeps sign-in state per process; and refuses to start unless the
  database is at exactly its own migration version.

## 4. Approaches considered

**Migrations.** Chosen (the owner's decision): in staging and production, a
separate Job under the migrate identity, so the application can never read
the owner's credential; in previews, bifrost's built-in initContainer. The
cost is that a preview's application can read the owner credential for its
own throwaway database branch; previews are tailnet-only and hold a copy of
staging data. Rejected for now: teaching bifrost to run migration Jobs
(real work in another repository); going without previews.

**The Job's trigger.** Chosen *(my call)*: an ArgoCD `Sync` hook ordered by
sync waves, so the migration finishes before ArgoCD changes the Deployment.
Rejected: a `PreSync` hook (it runs before the namespace, service account
and secret class of the same sync exist, so the first sync, and any later
one that changes them, could never succeed); an initContainer (it would run
under the application's identity); a Cloud Build step (production is
promoted later than it is built).

**Base image.** Chosen *(my call)*: build on a Debian-based Go image and run
on a minimal Debian-based image. The rest of the fleet uses Alpine with cgo
off, which Gray cannot. glibc gives threads a 16 MB stack where musl caps
the server's setting at 8 MB, doubling the parser's safety margin. The
server's own start-up check guards either choice.

**Staging exposure.** Chosen: the Haruspex pattern (`staging.graytasks.com`,
tailnet-only). Rejected: a `*.ts.net` hostname, which would not match the
hostnames the owner chose.

## 5. The image

- One multi-stage `Dockerfile` at the repository root *(my call)*.
  - **Build stage:** a Debian-based Go image pinned by digest; `CGO_ENABLED=1`;
    `go build` of `api/cmd/gray-server` with `-trimpath` and the commit SHA
    stamped in. Before the source arrives, a layer of its own compiles
    every package outside the module the server links (the roots
    `api/cmd/gray-server/deps.txt` names, generated from `go list` and
    held to it by a test), so that the registry cache keeps the
    dependencies' compiled code, the parser's C above all, and a commit
    compiles only the module's packages. The server's build deletes the
    build cache once linked: Go touches the entries it uses, which copies
    them into that step's layer, and the registry cache would export them
    with the binary every build.
  - **Runtime stage:** a minimal Debian-based image with glibc and CA
    certificates and no shell or package manager, pinned by digest. User id
    1001, non-root, set with `USER 1001` in the image itself (bifrost's
    preview migrate container gets no security context of its own). It
    contains `/app/gray-server` only (and `/app/web` once the web app
    exists), each copied `--link`, so that the web app's layer is cached
    apart from the binary, which every commit changes.
- Whether the runtime image's C library honours the parser's stack setting
  is proven where it matters: the CI smoke test (section 13) starts the
  built image, whose start-up check fails if it does not.
- `CMD ["/app/gray-server", "serve"]`. The migrate Job overrides the
  command.
- `.dockerignore` is an allow-list.
- The CLI is not in the image.

## 6. Kubernetes manifests

Under `k8s/`, in the standard layout bifrost expects (`base`, `staging`,
`prod`, `argocd`).

### 6.1 Base

- **Deployment `gray`:** one container named `gray`, image
  `us-central1-docker.pkg.dev/ethans-services/containers/gray:override-required`
  (a tag that does not exist, so a missing override stalls the rollout
  instead of running something unintended). Port 3000. Start-up,
  liveness and readiness probes all on `GET /api/live`, which touches
  neither the database nor the pool, so that a database outage or a Neon
  wake-up never restarts the pod (a restarted server would refuse to start
  until the database answered), and no probe keeps the database awake: a
  probe that touched the database every few seconds would stop Neon's
  compute from ever suspending, in staging, production and every preview,
  which on the free tier would exhaust the month's compute allowance and
  then suspend production. The server has no route that touches the
  database without a caller. Readiness loses
  nothing by not asking the database: with one replica, taking the only
  pod out of the Service while the database is unreachable gains nothing,
  since requests fail either way; the server listens only once its
  start-up checks of the database have passed, so a pod that answers had a
  migrated, checked database behind it when it started; and Kubernetes
  takes a terminating pod out of the endpoints whatever its probe says.
  The start-up probe allows 60 s (every 2 s, 30 failures), at least 10 s
  more than the server's start-up checks may take (45 s: reaching the
  database, trying again for up to 35 s while it cannot, then the schema
  safety check; server design 5.3), so it never restarts a server still
  reaching the database: the server refuses by itself first and exits 1.
  Requests 128 Mi and 5 m CPU *(my call)*,
  with a memory limit of 512 Mi so a runaway process is restarted rather
  than starving its neighbours. Security context: non-root, user 1001, no
  privilege escalation, all capabilities dropped, read-only root
  filesystem (the server writes nothing to disk; the smoke test runs the
  image read-only to prove it). It tolerates spot nodes, as the fleet does.
  A CSI volume named `secrets-store` mounted read-only on the container.
- **Shutdown, with no `preStop` hook.** Kubernetes sends SIGTERM and
  removes the pod from the Service's endpoints at about the same time, so
  for a moment traffic can still arrive. The server covers that window
  itself: on SIGTERM it keeps serving for `SHUTDOWN_DELAY` (default 5 s,
  left at the default), while the endpoint removal takes effect, then
  stops accepting connections and drains requests for up to 20 s. A
  `preStop` sleep is neither needed nor possible, since the runtime image
  has no shell. `terminationGracePeriodSeconds` must exceed the delay plus
  the 20 s drain, so 30 s is the minimum; it is set to 40 s.
- **What previews require of the base,** each pinned by the manifest test:
  the `secrets-store` volume and its mount are present (bifrost's patch
  removes both and fails if either is missing) and are the only volume and
  mount (it would strip any other); the container has no `env:` entries,
  only `envFrom` (bifrost replaces `envFrom` alone); and the synced Secret's
  keys are exactly `DATABASE_URL`, `IDP_CLIENT_ID` and `IDP_CLIENT_SECRET`,
  because a preview reads them through `envFrom`.
- **Replicas: 1** in every environment, because sign-in's refresh handling,
  its budget for calls to identity and its filter limiter are per process.
  The rollout strategy allows one extra pod during a deploy; for those few
  seconds two processes exist, which is accepted *(my call)*.
- **Service `gray`:** ClusterIP, port 80 to 3000. No LoadBalancer or
  NodePort anywhere: the tunnel and the ingress are the only ways in.
- **ConfigMap `gray-config`:** values common to every environment.
- The base contains **nothing about migrations** and no service account, so
  previews, which render only the base, are unaffected by the Job.

### 6.2 Staging and production overlays

Each overlay adds:

- `namespace.yaml`; a ServiceAccount `gray-{env}-ksa` and another,
  `gray-{env}-migrate-ksa`, each annotated with its Google account.
- `configmap-env.yaml` (`gray-{env}-env-config`), section 8.
- **The application's secrets:** a SecretProviderClass `gray-{env}-secrets`
  mapping `gray_{env}_database_url`, `gray_{env}_idp_client_id` and
  `gray_{env}_idp_client_secret`, synced to a Kubernetes Secret of the same
  name, from which the container takes `DATABASE_URL`, `IDP_CLIENT_ID` and
  `IDP_CLIENT_SECRET`. The synced Secret is what bifrost copies for
  previews.
- **The migrate Job** (6.3).
- A Deployment patch setting the service account and the secret wiring.
- Staging only: an Ingress (section 7).
- Production only: the nightly backup, a CronJob (section 15).

### 6.3 The migrate Job

- A Job in each of the two overlays, annotated as an ArgoCD `Sync` hook
  with the previous hook deleted before a new one is created (a Job's
  template cannot be changed in place, so it cannot be an ordinary
  resource). Sync waves order the phase: the namespace, service accounts,
  secret classes and ConfigMaps first; then the Job; then the Deployment.
- The same image name as the Deployment, so ArgoCD's image override changes
  both together and a build only ever applies its own migrations.
- `command: ["/app/gray-server", "migrate"]`, `serviceAccountName:
  gray-{env}-migrate-ksa`, the same security context as the application,
  `restartPolicy: Never`, a retry limit of 1 (`backoffLimit`) and a
  deadline of 25 minutes (`activeDeadlineSeconds: 1500`).
- **The owner's database URL reaches it as a file, never as a Kubernetes
  Secret.** A SecretProviderClass `gray-{env}-migrate` maps
  `gray_{env}_migrate_database_url` to a file and has **no** synced-Secret
  block. The Job mounts it read-only and passes its path in
  `DATABASE_URL_FILE`. The CSI driver fetches the value with the Job's own
  identity, which is the only one Secret Manager allows to read it.
- This needs one addition to the server: `gray-server migrate` accepts
  `DATABASE_URL_FILE` as an alternative to `DATABASE_URL` (exactly one must
  be set), reading the file once and trimming a trailing newline. Previews
  keep using `DATABASE_URL`, which bifrost sets.
- The Job's pod starts as cold as the server's, so `gray-server migrate`
  makes its first connection as `serve` does, trying again for up to 35 s
  while the database cannot be reached (server design 5.3, "Reaching the
  database"); nothing after that connection is tried again.
- If the Job fails, ArgoCD does not change the Deployment and the running
  pod keeps serving the old version. A missing secret leaves the Job's pod
  waiting to start rather than failing, so the Job's deadline is what ends
  it.
- **Rollback is forward-only once a migration has run.** The server refuses
  to start unless the database is at exactly its own migration version, so
  after the Job migrates, no earlier image can start: not a `bif` rollback,
  and not the old pod if it restarts before the new one is ready. A release
  with no migration rolls back normally. This is accepted for now *(my
  call)*; the fix for a bad release that carried a migration is another
  release.
- A test over the manifests (`api/internal/deploytest`, as Haruspex has)
  pins what a careless edit would break: the base has no Job, no migrate
  volume and no service account; each overlay's Job uses the application's
  image name and the migrate service account; the migrate class has no
  synced Secret; the application's class and container never mention the
  migrate secret; each environment refers only to its own secrets.

### 6.4 ArgoCD

- `k8s/argocd/applications.yaml`: Applications `gray-staging` and
  `gray-prod` in the `default` project, tracking `main`, with automated
  sync, prune and self-heal, and a `retry` policy with backoff: ArgoCD does
  not otherwise retry a failed automated sync of the same revision, so one
  transient migration failure (the database waking, the migration lock
  held) would leave an environment stuck until the next commit. Both
  Applications carry a seed image override naming a real built image, the
  field `bif promote` and the Image Updater write. Without one the first
  sync's Job cannot pull its image, the Deployment is never created, the
  Image Updater finds nothing to update and `bif promote` refuses because
  production is running nothing. The seed is therefore set in a second
  commit, after the first build exists (section 12).
- `k8s/argocd/image-updater.yaml`: an Image Updater for staging only,
  accepting tags that are bare commit SHAs.
- Both are applied once by hand (section 11).

## 7. Traffic

- **Production:** a Cloudflare Tunnel public hostname, `app.graytasks.com`,
  routed to `http://gray.gray-prod.svc.cluster.local`. Added by hand, then
  recorded in the infra repository's tunnel document.
- **Staging:** an Ingress of class `nginx` for `staging.graytasks.com` with
  a certificate from the `letsencrypt-dns01` issuer, plus a DNS-only CNAME
  to the staging ingress's tailnet name. This needs a Cloudflare API token
  for the `graytasks.com` zone, added to the infra repository the way the
  other zones' tokens are.
- **A rate limit at the edge** (production): a Cloudflare rule on
  `/oauth/login` and `/oauth/callback`, per visitor address. Cloudflare's
  free plan counts over a fixed ten-second period, so the rule is about 5
  requests in 10 seconds *(my call; to be confirmed against the plan when
  the zone exists)*. The server's sign-in design leaves one thing only the
  edge can stop: a flood of sign-in attempts exhausting its budget for calls
  to identity, so that real sign-ins fail while it lasts. A per-address rule
  does not stop a flood from many addresses; that remains a known limit.
- The server does **not** trust any client-address header. If a later
  feature needs the visitor's address, it may use Cloudflare's header only
  because the Service is reachable through the tunnel alone.

## 8. Configuration

In `gray-{env}-env-config`. None of these values is secret.

| Variable | Production | Staging |
|---|---|---|
| `ENV` | `prod` | `staging` |
| `APP_BASE_URL` | `https://app.graytasks.com` | `https://staging.graytasks.com` |
| `IDP_PUBLIC_URL` | `https://identity.ethanswan.com` | `https://identity-staging.tailc06f30.ts.net` |
| `IDP_BASE_URL` | `http://identity.identity-prod.svc.cluster.local` | `http://identity.identity-staging.svc.cluster.local` |
| `IDP_AUDIENCE` | `https://app.graytasks.com` | `https://staging.graytasks.com` |
| `API_RESOURCE_URL` | `https://app.graytasks.com/api` | `https://staging.graytasks.com/api` |
| `MCP_RESOURCE_URL` | `https://app.graytasks.com/mcp` | `https://staging.graytasks.com/mcp` |
| `CLI_CLIENT_ID` | the production CLI client's id | the staging CLI client's id |
| `ALLOWED_USER_IDS` | the owner's identity user id | the same |
| `DATABASE_MAX_CONNS` | `12` | `12` |
| `SENTRY_DSN_FILE` | `/mnt/secrets/SENTRY_DSN` | `/mnt/secrets/SENTRY_DSN` |

`MCP_RESOURCE_URL` is the MCP server's resource, `APP_BASE_URL` followed
by `/mcp` (MCP design, 6.7); a preview inherits staging's, which is not
its own origin, so a preview serves no MCP.

`SENTRY_DSN_FILE` names the file of the secrets volume that holds
Sentry's DSN, for feedback and error reports (feedback and errors design,
section 9). The app's class maps `gray_<env>_sentry_dsn` to it, never
synced to `gray-<env>-secrets`, only once the owner has stored the secret
(runbook, "Feedback and error tracking: turning it on"); until then there
is no file and reporting is off. A preview mounts no secrets, so it never
reports.

`DATABASE_MAX_CONNS` is the server's pool size, from 8 to 1,000; 12 is its
default, stated so that a change is a visible edit. The server runs at most
four filters at once, each holding a connection for a few seconds, and
refuses to start with fewer than eight.

Gray's audiences are the `https` URIs above, not a name in Haruspex's
style such as `ethanswan:gray`: identity accepts that form only for
registrations that predate its resource model.

The owner's identity user id is not secret and is committed in the
ConfigMap with a comment saying whose it is.

## 9. Identity registrations

Per environment, registered with `identity-cli` (commands in the runbook):

- **A resource for browser sessions:** `https://app.graytasks.com` (staging:
  `https://staging.graytasks.com`), with no scopes.
- **A resource for the API:** `…/api`, with scopes `gray:read` and
  `gray:write`.
- **A confidential web client** whose default resource is the session
  resource, with redirect `https://<host>/oauth/callback`. The production
  client is marked trusted, so users are not asked for consent. The staging
  client also lists `https://*.preview.footstrike.run/oauth/callback` so
  previews can sign in; a client with a wildcard cannot be trusted, so
  staging and previews show the consent screen.
- **A public command-line client** with redirect
  `http://127.0.0.1/callback`, allowed the API resource and its two scopes.

Staging's identity database is periodically replaced by a copy of
production's. A client's id and secret are generated when it is created, so
a client registered separately in each database would be two different
clients, and the staging one would vanish at the next copy. **Clients, the
staging ones included, are therefore registered in production's identity
only,** and reach staging's when it is refreshed from production, as
identity's integration guide says. Resources are keyed by their URI and may
be registered in both. The owner refreshes staging's identity database by
resetting its Neon branch from its parent; the runbook does that right
after registering, and staging sign-in does not work until it has been
done.

## 10. Database

- One Neon project. The production branch is the project's default; a
  `staging` branch is created from it. Bifrost cuts preview branches from
  `staging`.
- The application connects through Neon's pooled host as `gray_app`; the
  migrate Job connects to the direct host as `neondb_owner`.
- **Bootstrap, once per long-lived branch** (the application's database
  address cannot exist before the migration that creates its role): run the
  migrations as the owner; then, as the owner, enable login for `gray_app`
  and set its password; then store the two addresses as secret values.
  Creating the `staging` branch after production's bootstrap copies the
  roles and the password, so staging needs only its own two addresses.
- No role is ever created in Neon's console: a role made there is a member
  of `neon_superuser`, which the server's start-up check refuses.
- Bifrost builds a preview's database address by asking Neon's API for the
  connection string of `gray_app` on the preview branch. Neon's
  documentation does not say whether its API can return the password of a
  role created by SQL, nor whether a child branch keeps such a role's
  password; it does both, as the runbook's one API call right after the
  bootstrap shows (step 4g). Were it to stop, previews for Gray would wait
  on a bifrost change, and staging and production would be unaffected.

## 11. Build, infrastructure and bifrost

- **`cloudbuild.yaml`:** build the image with a registry layer cache and
  push it tagged with the short commit SHA. **`cloudbuild-preview.yaml`:**
  the same, tagged `preview-<sha>`, reading the cache but not writing it.
  Both run on Cloud Build's default machine (e2-standard-2: 2 vCPUs), on
  the `gcr.io/cloud-builders/docker` digest its workers in the global
  region were seen to hold, so that the step need not pull it first; that
  the us-central1 workers hold it too is unverified (`cloudbuild.yaml`
  says how to tell and what to restore). The cache is written `mode=max`,
  every stage's layers, since the workers start empty; a build fetches
  only the layers it unpacks, and most of a warm build's time is unpacking
  the Go image under the dependencies' layer, which every build needs to
  link its commit's binary.
- **Pulumi (infra repository):** a `gray-build` trigger on pushes to `main`;
  `gray` added to the preview-trigger list; the Cloudflare DNS token secret
  (a token with Zone:Read and DNS:Edit on the zone) and certificate solver
  for the `graytasks.com` zone, with the new secret added to the issuer's
  dependencies. The production uptime check on
  `https://app.graytasks.com/api/live` (which touches no database: a
  check every minute of one that did would keep it awake) is a **second,
  later** Pulumi change, applied once production answers, so it does not
  alert in the
  meantime.
- **Bifrost's registry:** an entry for `gray` with its two URLs and a
  `preview` block: the Neon project and database, `role: gray_app`,
  `migrateRole: neondb_owner`, `parent: staging`, `migrate:
  ["/app/gray-server", "migrate"]`, and the environment templates a preview
  needs (its own base URL; identity's internal and public URLs). `parent:
  staging` is checked against the Neon endpoint in staging's database
  address, as the registry's comments require; omitted or wrong, previews
  would be cut from production.
- **A CI check in this repository** that the manifests render (`kustomize
  build` of each overlay and of the base as bifrost would use it) and that
  the manifest test passes.

## 12. Runbook: what the owner does by hand

Written out in full, with exact commands, as `docs/deploy-runbook.md`. In
order:

1. **Cloudflare:** the domain is registered at Cloudflare, so its zone
   already exists; create an API token for it (Zone:Read, DNS:Edit) and
   give it to Pulumi.
2. **Google Cloud:** connect the `gray` repository to Cloud Build, which
   Pulumi needs before it can create a trigger for it.
3. **Infra:** apply the first Pulumi change (triggers, DNS token).
4. **Neon:** bootstrap the production branch (section 10), create `staging`,
   and make the one API call that checks previews can get `gray_app`'s
   address.
5. **Identity:** register the resources and clients (section 9) in
   production's identity; reset staging identity's Neon branch from its
   parent; note the client ids
   and secrets.
6. **Secrets:** add the eight values.
7. **This repository, first merge:** the manifests, with the two CLI client
   ids in the ConfigMaps. The merge builds the first image.
8. **This repository, second merge:** set both Applications' seed image to
   that first build's tag.
9. **ArgoCD:** apply the Applications and the Image Updater once. Staging
   and production both come up on the seed image.
10. **Cloudflare:** add the tunnel route for production, the DNS record for
    staging, and the rate-limit rule.
11. **Bifrost:** merge the registry entry, deploy and promote bifrost, and
    rebuild the local `bif` (`make install`).
12. **Check:** staging signs in over the tailnet; production signs in;
    `bif promote gray` works on the next change.
13. **Infra:** apply the second Pulumi change (the uptime check).

## 13. Tests

- The manifest test of 6.3.
- `kustomize build` of each overlay and of the base in CI.
- The image: built in CI on pull requests (not pushed, and with no registry
  cache, so the job needs no credential), and a smoke test
  that the container starts `serve` against a migrated test database,
  passes its start-up checks including the stack check, and answers
  `/api/live` and a signed-out API request; and that `migrate` with
  `DATABASE_URL_FILE` applies migrations.
- `gray-server migrate`: `DATABASE_URL_FILE` read correctly; both variables
  set, or neither, is an error; the file's content never appears in a log
  or error.

## 14. Known limits

- One replica. A second needs a shared store for sign-in's refresh
  handling.
- No rollback past a migration (section 6.3).
- The edge rate limit is per address; a flood from many addresses can still
  make sign-ins fail while it lasts.
- A preview's application can read the owner credential for its own
  database branch.
- The owner credential's separation holds against the application's pod,
  its service account and the namespace's default account, but not against
  cluster components that can create pods in the namespace: ArgoCD, and
  bifrost's own service account, could run a pod under the migrate account
  and read it.
- Staging and previews show identity's consent screen.
- A long migration: the migrate command gives up after ten minutes, and a
  second migration starting while one runs waits only fifteen seconds for
  its lock. Neither matters at this size; both must be revisited before a
  migration that rewrites a large table.
- Neon's free tier suspends a compute after 5 minutes of inactivity, and
  nothing in the deployment keeps it awake: no probe and no uptime check
  touches the database, the nightly backup only once a day (section 15),
  and the server's pool sends nothing on an idle
  connection and closes one after 4 minutes unused (4 to 5, as it checks
  once a minute), keeping no minimum open, in case Neon counts an open idle
  connection as activity. So the first request after an idle period waits
  for Neon to resume the compute, which Neon gives as a few hundred
  milliseconds. The
  server allows 5 seconds to open a connection (when the connection string
  sets no `connect_timeout`) and 10 seconds for each `/api/v1` request (30
  for sign-in), so a resume within that only slows the request. A resume
  slower than 5 seconds would fail it with `500 DATABASE_ERROR` ("Database
  error"), or one past the request's deadline with `503 TIMEOUT` and
  `Retry-After`; the next request finds the compute awake.

## 15. Backups

Neon's free plan keeps 6 hours of production's history, restorable to any
moment in it, and one manual snapshot; nothing on it keeps yesterday's
database. So production is also dumped every night, off Neon, and kept
for 90 days. Staging and previews are not: staging's data is a copy, and
previews render only the base, which holds no Job.

- **What runs:** a CronJob, `gray-backup`, in `k8s/prod` alone, at 06:00
  UTC (`timeZone: Etc/UTC`): midnight in Chicago, once the owner's day is
  over, and clear of GKE's maintenance window, 08:00 to 12:00 UTC, even
  starting as late as its starting deadline (an hour) allows and running
  as long as its deadline (15 minutes) does. `concurrencyPolicy: Forbid`,
  three attempts at most (`backoffLimit: 2`), each a fresh dump under a
  name of its own, three finished Jobs of each outcome kept with their
  logs. Sync wave 1, beside the Deployment, so a sync changes it only
  after the migration has succeeded.
- **As whom:** the migrate Job's account, `gray-prod-migrate-ksa`, and its
  credential, the owner's connection string to Neon's direct host, as a
  file from the class `gray-prod-migrate`, mounted on the dump container
  alone and named in `DATABASE_URL_FILE`; no new secret. Only the owner
  can dump: every table forces row-level security, and `pg_dump` refuses
  to run where a policy would hide a row. So the owner credential has two
  consumers, both under the one account, both reading it as a file.
- **The dump:** `pg_dump --format=custom --create --lock-wait-timeout=30s`
  of the whole database, from the smoke test's `postgres:18-alpine`
  (client and server both 18), into an in-memory volume of 128 MiB. Owners
  and grants are kept, since they are the security model; `--create` adds
  the database's own definition and privileges, which a restore into a
  database made by hand leaves out. A table a migration holds for 30
  seconds fails the attempt rather than wait. The container checks the
  archive reads back (`pg_restore --list`) and takes the migration version
  from the dump's own copy of `public.schema_migrations`, so the name it
  gives, `gray-prod-<UTC time>-v<version>.dump`, is the snapshot's.
- **The upload:** a second container, `curlimages/curl`, asks GKE's
  metadata server for a token as the migrate account's Google account and
  sends one `PUT` to Cloud Storage's XML API, with
  `x-goog-if-generation-match: 0`, so that it only ever creates, and the
  dump's MD5, which Cloud Storage checks. The account holds
  `roles/storage.objectCreator` on the bucket and nothing else there: it
  can add a dump and cannot list, read, replace or delete one, so a
  compromised pod cannot destroy earlier dumps. `gcloud storage cp` needs
  `storage.objects.get` and `.list` besides, which is why the upload is two
  requests by hand. The token reaches curl on its standard input. The
  container deletes the dump however it ends.
- **The bucket** is infra's: `gray-backups-prod` in `us-central1`, private,
  a lifecycle rule deleting each object after 90 days, a 30-day retention
  policy (unlocked) and 7 days of soft delete. It is named once, in the
  CronJob's `BUCKET`. The owner reads the dumps as the project's owner.
- **Failure is loud:** each container ends with one line in `gray-server
  migrate`'s text form, `level=INFO` with the object and its size, or,
  from its exit trap, on any failure, one `level=ERROR`; infra's log alert
  on `gray-prod` matches that text in the two containers, by name, and
  emails the owner. A failed Job also shows in bifrost. Neither container
  prints the connection string, the token or any data; libpq quotes a
  malformed connection string's parts in its errors, so the password is
  struck from everything `pg_dump` prints.
- **Cost:** a dump takes seconds, and the compute suspends 5 minutes
  after it, about 0.025 CU-hours a night at 0.25 CU, 0.8 of the free
  plan's 100 a month; a few MB of storage. It is the one periodic job that
  touches the database (`k8s/CLAUDE.md`).
- **Restoring:** `pg_restore --no-owner --exit-on-error
  --single-transaction` into an empty database of the same cluster (a
  branch of production has the roles, which a dump never holds), then
  `after-restore.sql`: the views go back to `gray_views`, which only a
  superuser could restore during `pg_restore` itself (a role may give a
  view to `gray_views` only while `gray_views` may create in its schema),
  and `PUBLIC` loses `TEMPORARY` on the database. The runbook's "Backups"
  has the whole procedure, including the quarterly proof that a dump
  restores to a copy that `check.sql` finds the same as production and
  that the server's schema safety check passes.
- **Tests:** `internal/deploytest` holds the manifest (production alone;
  at most once a day; the credential's path; the pod's hardening; pinned
  images; the bucket named once; the scripts unchanged by Kubernetes's
  expansion and free of tracing); `internal/dbtest` runs both scripts as
  the manifest has them in the test container, the dump against a migrated
  database with rows in every table, restores it as the runbook does and
  compares, and drives every failure path with stand-ins for `pg_dump` and
  `curl`. What no test reaches is Cloud Storage itself: the first real run
  is the test of the upload (runbook, "Before it first runs").
