# Deploying Gray Tasks: the owner's runbook

Everything that must be done by hand to put Gray on the platform, in order.
It follows section 12 of the deployment design
(`docs/superpowers/specs/2026-12-01-deploy-design.md`); the implementation
plan (`docs/superpowers/plans/2026-12-01-deploy.md`) prepares the pull
requests these steps merge:

| Pull request | Repository | Merged in step |
|---|---|---|
| I1: 2nd-gen repository, regional triggers, DNS token and solver | infra | 3 |
| G1: image, manifests, CI | gray | 7 |
| G2: the seed image | gray | 8 |
| B1: the registry entry (bifrost already reads regional triggers, since bifrost #97) | bifrost | 11 |
| I2: uptime check, tunnel record | infra | 13 |

Each step says what to run, what success looks like, and what to do if it
fails. Do them in order: later steps assume the earlier ones succeeded.

## Before you start

**Tools.** `gcloud`, logged in with access to `ethans-services`; `kubectl`
with the `main-cluster` context; `pulumi`, logged in, `prod` stack;
`psql` from PostgreSQL 18 (`brew install libpq`, then put its `bin` on your
`PATH`); `jq`, `openssl` and `curl`; Go and a C compiler, to build
`gray-server` for the bootstrap; `identity-cli`, built from your identity
checkout; `bif`.

**Secrets.** No value in this runbook is ever typed or pasted on a command
line, printed, written to a file, committed, or pasted into a chat, an issue
or a pull request.

- Paste a secret only at a hidden prompt: `put_secret` below,
  `pulumi config set --secret`, or `read -rs`.
- Never run `gcloud secrets versions access` on its own; its output is the
  secret. Use it only through `secret_value` inside `$(...)` or `<(...)`,
  which hands the value straight to another program.
- After copying a secret from a dashboard, clear the clipboard with
  `pbcopy < /dev/null`. If you use a clipboard manager, pause it first.
- Do all of step 4 in one terminal session: `gray_app`'s password exists only
  in a shell variable until it is stored.

**Helpers.** Paste these into the shell you will use (zsh or bash):

```sh
# The latest value of a secret. Use only inside $(...) or <(...).
secret_value() { gcloud secrets versions access latest --secret="$1" --project=ethans-services; }

# Reads a value at a hidden prompt and adds it as the newest version of secret $1.
put_secret() {
  local value
  printf 'Paste the value for %s (it will not be shown), then press Enter: ' "$1" >&2
  IFS= read -rs value; printf '\n' >&2
  if [ -z "$value" ]; then echo 'Nothing entered; nothing added.' >&2; return 1; fi
  printf '%s' "$value" | gcloud secrets versions add "$1" --data-file=- --project=ethans-services
  unset value
}

# Prints only the host of the connection string on standard input, and
# nothing at all if the input does not look like one.
url_host() { sed -nE 's#^[a-z]+://[^@]*@([^/:?]+).*$#\1#p'; }
```

**Placeholders.** Values in angle brackets are yours to fill in; none is
secret.

| Placeholder | What it is | Found in |
|---|---|---|
| `<gray-checkout>`, `<infra-checkout>`, `<identity-checkout>`, `<bifrost-checkout>` | your local clones | |
| `<neon-project-id>` | Gray's Neon project id | step 4a |
| `<gray-db>` | Gray's database: `neondb`, or `gray` if 4c says so | step 4c |
| `<prod-pooled-host>`, `<staging-pooled-host>` | the branch's `ep-…-pooler…neon.tech` host | step 4e, 4f |
| `<staging-branch-id>` | the `staging` branch's `br-…` id | step 4g |
| `<first-sha>` | the first image's tag | step 7 |

## 1. Cloudflare: a DNS token for `graytasks.com`

The domain is registered at Cloudflare, so the zone already exists.
cert-manager needs a token scoped to it to issue staging's certificate.

1. Cloudflare dashboard → **My Profile → API Tokens → Create Token → Create
   Custom Token**. Name it `cert-manager graytasks.com DNS-01`. Permissions:
   **Zone / Zone / Read** and **Zone / DNS / Edit**. Zone Resources:
   **Include / Specific zone / graytasks.com**. **Continue to summary →
   Create Token**, then copy the token.
2. Check it while it is on the clipboard:

   ```sh
   curl -sS --header @<(printf 'Authorization: Bearer %s\n' "$(pbpaste)") \
     https://api.cloudflare.com/client/v4/user/tokens/verify | jq -r '.result.status'
   ```

   Expect `active`.
3. Give it to Pulumi, on PR I1's branch:

   ```sh
   cd <infra-checkout> && git fetch && git switch <PR I1 branch>
   pulumi config set --secret cloudflare-dns-api-token-gray   # paste at the hidden prompt
   pbcopy < /dev/null
   pulumi config | grep cloudflare-dns-api-token-gray         # shows [secret], never the value
   git add Pulumi.prod.yaml && git commit -m "Add the graytasks.com DNS token (encrypted)" && git push
   ```

   `Pulumi.prod.yaml` holds only the ciphertext, as it does for the other
   three zones' tokens.

**If it fails:** a token without **Zone / Zone / Read** is accepted here but
makes the DNS-01 challenge hang in step 10, with no clear error. Roll the
token (dashboard → the token → Roll) and repeat 3.

## 2. Google Cloud: a 2nd-gen GitHub connection for Cloud Build

Gray's triggers use a Cloud Build **2nd-gen** repository connection, where the
rest of the fleet still uses the 1st-gen GitHub App mapping. You make the
connection once, by hand; Pulumi then adds the `gray` repository under it and
both triggers (step 3). The connection belongs to the `eswan18` GitHub
account, not to Gray, so when the other `eswan18` services move to 2nd gen,
reuse it: each needs only a repository under it. Repositories of the
`Footstrike` organisation would need a connection of their own.

A connection cannot be global, and a trigger must be in its repository's
region, so the connection is in **`us-central1`**, the cluster's and the
registry's region, and so are both of Gray's triggers.

1. Console → project `ethans-services` → **Cloud Build → Repositories** →
   the **2nd gen** tab → **Create host connection** → provider **GitHub**.
   Region **`us-central1`**, name **`github-eswan18`** (exactly: Pulumi refers
   to it by this name). Leave encryption at its default. **Connect**.
2. GitHub asks you to authorise the Cloud Build GitHub App for your account:
   **Authorize**. Cloud Build stores the resulting token as a secret in Secret
   Manager in `ethans-services` itself. Then choose where the app is
   installed: the `eswan18` account. If it is already installed there (the
   fleet's 1st-gen triggers use the same app), pick that installation. Either
   way, make sure its repository access includes `gray` (GitHub → Settings →
   Applications → Google Cloud Build → Configure → Repository access).
3. Back on the Repositories page, do **not** link the repository: Pulumi
   creates it in step 3.
4. Check the connection finished:

   ```sh
   gcloud builds connections describe github-eswan18 --region=us-central1 --project=ethans-services \
     --format='value(installationState.stage)'
   ```

   Expect `COMPLETE`. (If that prints nothing, run the command without
   `--format` and look for `installationState`.)
5. Check that the Cloud Build service agent can read the connection's token.
   This prints only the secret's resource name and its readers, never the
   token:

   ```sh
   token_version="$(gcloud builds connections describe github-eswan18 --region=us-central1 \
     --project=ethans-services --format='value(githubConfig.authorizerCredential.oauthTokenSecretVersion)')"
   printf '%s\n' "$token_version"      # projects/…/locations/us-central1/secrets/<name>/versions/<n>
   token_secret="$(printf '%s' "$token_version" | sed -E 's#^.*/secrets/([^/]+)/.*$#\1#')"
   CLOUDSDK_API_ENDPOINT_OVERRIDES_SECRETMANAGER=https://secretmanager.us-central1.rep.googleapis.com/ \
   gcloud secrets get-iam-policy "$token_secret" --location=us-central1 --project=ethans-services --format=json \
     | jq -r '.bindings[]? | select(.role == "roles/secretmanager.secretAccessor") | .members[]'
   ```

   Cloud Build stores the token as a REGIONAL secret in `us-central1`, which
   is why the command names the location and the regional endpoint; the
   global endpoint answers "does not match the expected format".

   Expect `serviceAccount:service-754418346661@gcp-sa-cloudbuild.iam.gserviceaccount.com`.
   If it is not listed, grant it:

   ```sh
   CLOUDSDK_API_ENDPOINT_OVERRIDES_SECRETMANAGER=https://secretmanager.us-central1.rep.googleapis.com/ \
   gcloud secrets add-iam-policy-binding "$token_secret" --location=us-central1 --project=ethans-services \
     --member=serviceAccount:service-754418346661@gcp-sa-cloudbuild.iam.gserviceaccount.com \
     --role=roles/secretmanager.secretAccessor
   ```

   Never read this secret's value: it is your GitHub token.

**Success:** `github-eswan18` is listed on the **2nd gen** tab in
`us-central1`, its state is `COMPLETE`, and the service agent can read its
token.

**If it fails:** a state of `PENDING_USER_OAUTH` or `PENDING_INSTALL_APP`
means GitHub's half was not finished. Open the link that
`gcloud builds connections describe github-eswan18 --region=us-central1 --project=ethans-services --format='value(installationState.actionUri)'`
prints and complete it. A connection made in another region or under another
name: delete it (**Repositories → 2nd gen → the connection → Delete**) and
make it again as above. Step 3's `pulumi up` fails to create `gray-repository`
until this step is right.

## 3. Infra: the first Pulumi change

1. When PR I1's checks pass, merge it.
2. ```sh
   cd <infra-checkout> && git switch main && git pull
   pulumi preview
   ```
   Expect exactly five changes: `+ gray-repository`
   (`gcp:cloudbuildv2:Repository`), `+ gray-build` and `+ gray-preview-build`
   (`gcp:cloudbuild:Trigger`, both in `us-central1`),
   `+ cloudflare-dns-token-gray` (`kubernetes:core/v1:Secret`) and
   `~ letsencrypt-dns01` (its `spec`). If anything else appears, stop:
   something has drifted. The connection itself is not among them: it is
   yours (step 2), and Pulumi only names it.
3. `pulumi up`.

**Success:** Gray's triggers are regional, so every command names the region:

```sh
gcloud builds triggers describe gray-build --region=us-central1 --project=ethans-services \
  --format='value(name,repositoryEventConfig.push.branch)'
gcloud builds triggers describe gray-preview-build --region=us-central1 --project=ethans-services --format='value(name)'
kubectl get clusterissuer letsencrypt-dns01 -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}{"\n"}'
```

print `gray-build ^main$`, `gray-preview-build` and `True`.

**If it fails:** `gray-repository` failing to create, naming the connection,
means step 2 (no connection called `github-eswan18` in `us-central1`, or not
`COMPLETE`). A trigger error about the repository's region means the
connection is in another region (step 2, "If it fails"). A missing config
key means step 1's commit is not on `main`.

## 4. Neon: bootstrap production, create staging, check previews

The application's address cannot exist before the migration that creates its
role, so: migrate as the owner, then give `gray_app` a login and a password,
then store the two addresses. Never create a role in Neon's console: a role
made there is a member of `neon_superuser`, which the server's start-up check
refuses.

### 4a. The project

If Gray's Neon project does not exist yet: Neon console → **New project**,
name `gray`, Postgres **18**, the region your other projects use. Its default
branch, `production`, is Gray's production. If Neon also created a
`development` branch, delete it (**Branches → development → Delete**): it
would predate `gray_app`'s login and could be mistaken for staging.

Note `<neon-project-id>` (**Settings → General → Project ID**).

### 4b. The owner's address for production

Project dashboard → **Connect**: branch `production`, database `neondb`,
role `neondb_owner`, **Connection pooling off** (the migrations hold a
session lock, which the pooler cannot keep). Copy the connection string.

```sh
put_secret gray_prod_migrate_database_url    # paste at the hidden prompt
pbcopy < /dev/null
secret_value gray_prod_migrate_database_url | url_host
```

**Success:** `Created version [1] …`, then a host `ep-…neon.tech` whose first
label does **not** end in `-pooler`.

**If it fails:** a `-pooler` host means pooling was on; copy again with it
off and run `put_secret` again (the newest version wins).

### 4c. Check the database's collation

The server's schema safety check refuses a database whose default collation
is a libc locale other than `C`, `POSIX` or `C.UTF-8` (`collation:` in
`api/internal/schemacheck`). Check before migrating:

```sh
psql "$(secret_value gray_prod_migrate_database_url)" -X -c \
  "SELECT datlocprovider, datcollate, datlocale FROM pg_database WHERE datname = current_database();"
```

**Passing answers:**

- `datlocprovider` is `b` (builtin) or `i` (ICU), whatever the other two
  columns say; or
- `datlocprovider` is `c` (libc) and `datcollate` is exactly `C`, `POSIX`,
  `C.UTF-8` or `C.utf8` (the spellings the rule accepts).

If it passes, `<gray-db>` is `neondb`; go on to 4d.

**If it fails** (for example `c` with `en_US.UTF-8`), create Gray's own
database with an acceptable locale, as the owner:

```sh
psql "$(secret_value gray_prod_migrate_database_url)" -X -v ON_ERROR_STOP=1 -c \
  "CREATE DATABASE gray LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8' TEMPLATE template0;"
```

Then **Connect** again with database `gray` (same branch and role, pooling
off), copy, `put_secret gray_prod_migrate_database_url`,
`pbcopy < /dev/null`, and re-run the check; expect `b`. From here on
`<gray-db>` is `gray`: it goes in both connection strings below, in step 4g,
and in the bifrost registry entry (step 11). Nothing will use `neondb`.

### 4d. Run the migrations as the owner

Build the server from `main` and migrate production through its direct host,
the address arriving as a file descriptor, never on the command line or the
screen:

```sh
cd <gray-checkout> && git switch main && git pull
(cd api && go build -o "$TMPDIR/gray-server" ./cmd/gray-server)
DATABASE_URL_FILE=<(secret_value gray_prod_migrate_database_url) "$TMPDIR/gray-server" migrate; echo "exit $?"
```

**Success:** a line `msg="database is up to date" version=<n>`, where `<n>`
is the highest number in `api/migrations/`, and `exit 0`.

**If it fails:** the log names the cause and never the address. "does not
bypass row-level security" means the address is not the owner's; a lock
timeout or a session error means a pooled host (4b); "dirty" means a
migration failed partway: follow "When a migration fails" in `README.md`,
using `psql "$(secret_value gray_prod_migrate_database_url)"` for its SQL.

### 4e. `gray_app`'s login and password, and the application's address

First make sure the statement that sets the password will not be logged:

```sh
psql "$(secret_value gray_prod_migrate_database_url)" -X -At -c 'SHOW log_statement;'
```

Expect `none`. If it is `ddl`, `mod` or `all`, use the alternative below
instead of the here-document.

Generate a password that is never shown, and set it:

```sh
GRAY_APP_PASSWORD="$(openssl rand -hex 32)"
psql "$(secret_value gray_prod_migrate_database_url)" -X -q -v ON_ERROR_STOP=1 <<SQL
\set VERBOSITY terse
\set pw '$GRAY_APP_PASSWORD'
ALTER ROLE gray_app LOGIN PASSWORD :'pw';
SQL
psql "$(secret_value gray_prod_migrate_database_url)" -X -At -c \
  "SELECT rolcanlogin FROM pg_roles WHERE rolname = 'gray_app';"
```

Expect nothing (at most `ALTER ROLE`) from the first `psql` and `t` from the
second. The shell
history keeps `$GRAY_APP_PASSWORD`, not its value, and terse errors never
quote the statement.

*Alternative, if statement logging is on:* `\password` hashes the password
before sending it.

```sh
openssl rand -hex 32 | tr -d '\n' | pbcopy
psql "$(secret_value gray_prod_migrate_database_url)" -X
#   => ALTER ROLE gray_app LOGIN;
#   => \password gray_app      -- paste twice; nothing is shown
#   => \q
GRAY_APP_PASSWORD="$(pbpaste)"; pbcopy < /dev/null
```

Now the application's address. **Connect** again, branch `production`,
database `<gray-db>`, any role, **Connection pooling on**, and read the host
(`ep-…-pooler.<region>…neon.tech`) and the parameters after `?`
(`sslmode=require&channel_binding=require` today). The host is
`<prod-pooled-host>`; neither is secret.

```sh
printf 'postgresql://gray_app:%s@%s/%s?sslmode=require&channel_binding=require' \
  "$GRAY_APP_PASSWORD" '<prod-pooled-host>' '<gray-db>' \
  | gcloud secrets versions add gray_prod_database_url --data-file=- --project=ethans-services
psql "$(secret_value gray_prod_database_url)" -X -At -c 'SELECT current_user;'
```

**Success:** `Created version …`, then `gray_app`.

**If it fails:** `password authentication failed` means the stored address
and the role disagree: run the `ALTER ROLE` again with the same
`$GRAY_APP_PASSWORD`. A TLS or channel-binding error means the parameters
differ from the dialog's: rebuild the address with the dialog's parameters
and add it again.

### 4f. The `staging` branch and its two addresses

Neon console → **Branches → New branch**: name `staging`, parent
`production`, current data, with a compute. Created now, it copies
production's schema, `gray_app` and its password.

```sh
# The owner's address: Connect → branch staging, database <gray-db>,
# role neondb_owner, pooling off → copy.
put_secret gray_staging_migrate_database_url
pbcopy < /dev/null
secret_value gray_staging_migrate_database_url | url_host     # not -pooler, and not production's host
DATABASE_URL_FILE=<(secret_value gray_staging_migrate_database_url) "$TMPDIR/gray-server" migrate; echo "exit $?"

# The application's address: Connect → branch staging, pooling on → read the host.
printf 'postgresql://gray_app:%s@%s/%s?sslmode=require&channel_binding=require' \
  "$GRAY_APP_PASSWORD" '<staging-pooled-host>' '<gray-db>' \
  | gcloud secrets versions add gray_staging_database_url --data-file=- --project=ethans-services
psql "$(secret_value gray_staging_database_url)" -X -At -c 'SELECT current_user;'
unset GRAY_APP_PASSWORD
```

**Success:** `database is up to date` with `exit 0` (nothing to apply),
then `gray_app`.

**If it fails:** `password authentication failed` for `gray_app` means the
branch was created before 4e: delete it and create it again.

### 4g. Check that previews can get `gray_app`'s address

Bifrost builds a preview's database address by asking Neon's API for
`gray_app`'s connection string on the preview's branch, a child of
`staging` (`ConnectionURI` in bifrost's `internal/neon/neon.go`:
`GET /api/v2/projects/{project}/connection_uri` with `branch_id`,
`database_name` and `role_name`). Whether Neon can return the password of a
role made by SQL, on a branch made after it, is not documented. One call
answers it, with the same key bifrost uses:

```sh
NEON_API_KEY="$(secret_value bifrost_prod_neon_api_key)"
neon_api() {
  curl --fail --silent --show-error \
    --header @<(printf 'Authorization: Bearer %s\n' "$NEON_API_KEY") \
    --header 'Accept: application/json' "https://console.neon.tech/api/v2$1"
}
neon_api '/projects/<neon-project-id>/branches' | jq -r '.branches[] | "\(.id) \(.name)"'   # note staging's id
uri="$(neon_api '/projects/<neon-project-id>/connection_uri?branch_id=<staging-branch-id>&database_name=<gray-db>&role_name=gray_app' | jq -r '.uri // empty')"
if [ -n "$uri" ]; then psql "$uri" -X -At -c 'SELECT current_user;'; else echo 'Neon returned no address'; fi
unset uri NEON_API_KEY
```

The address goes from `curl` to a variable to `psql` and is never shown.

**Success:** `gray_app`. Previews will work; keep PR B1's `preview:` block.

**If it fails:** an HTTP error from `curl`, `Neon returned no address`, or
`password authentication failed` from `psql` all mean Neon cannot hand out
`gray_app`'s address. Staging and production are unaffected. Record the
result; in step 11, merge PR B1 without its `preview:` block, and Gray's
previews wait on a bifrost change. Do not "fix" it by resetting `gray_app`'s
password in Neon's console: that changes it on one branch only and breaks
the stored addresses.

## 5. Identity: register the resources and clients

Register everything in **production's** identity only, then reset staging
identity's branch so it receives the same registrations: a client's id and
secret are generated when it is made, so one registered separately in
staging would be a different client and would vanish at the next refresh.

```sh
cd <identity-checkout> && git switch main && git pull && make build
./identity-cli --env prod resource list     # its first line, on stderr, names the prod database
```

### 5a. Four resources

```sh
./identity-cli --env prod resource create --uri https://app.graytasks.com --name "Gray Tasks"
./identity-cli --env prod resource create --uri https://app.graytasks.com/api --name "Gray Tasks API" \
  --scope "gray:read=Read your tasks, projects, labels and saved filters" \
  --scope "gray:write=Create, change and delete your tasks, projects, labels and saved filters"
./identity-cli --env prod resource create --uri https://staging.graytasks.com --name "Gray Tasks (staging)"
./identity-cli --env prod resource create --uri https://staging.graytasks.com/api --name "Gray Tasks API (staging)" \
  --scope "gray:read=Read your tasks, projects, labels and saved filters" \
  --scope "gray:write=Create, change and delete your tasks, projects, labels and saved filters"
```

**Success:** each prints the resource; `./identity-cli --env prod resource
list` shows all four. A session resource has no scopes; that is intended.

### 5b. The two web clients

A confidential client's secret is printed once and cannot be read again, so
this function sends it straight to Secret Manager and shows the rest:

```sh
create_web_client() {   # $1: the secrets' prefix; the rest: client create's flags
  local prefix="$1" out id secret; shift
  out="$(./identity-cli --env prod client create "$@" --confidential)" || return 1
  printf '%s\n' "$out" | grep -v 'Client Secret'
  id="$(printf '%s\n' "$out" | sed -n 's/^ *Client ID: *//p')"
  secret="$(printf '%s\n' "$out" | sed -n 's/^ *Client Secret: *//p')"
  if [ -z "$id" ] || [ -z "$secret" ]; then
    echo 'Could not read the id or the secret: delete this client and run again.' >&2; return 1
  fi
  printf '%s' "$id" | gcloud secrets versions add "${prefix}_idp_client_id" --data-file=- --project=ethans-services
  printf '%s' "$secret" | gcloud secrets versions add "${prefix}_idp_client_secret" --data-file=- --project=ethans-services
  unset out secret
}

create_web_client gray_prod --name "Gray Tasks" \
  --redirect-uris "https://app.graytasks.com/oauth/callback" \
  --scopes "openid,profile,email" \
  --default-resource "https://app.graytasks.com" \
  --trusted

create_web_client gray_staging --name "Gray Tasks (staging)" \
  --redirect-uris "https://staging.graytasks.com/oauth/callback,https://*.preview.footstrike.run/oauth/callback" \
  --scopes "openid,profile,email" \
  --default-resource "https://staging.graytasks.com"
```

Production's client is trusted, so users see no consent screen. Staging's is
not, and cannot be: its wildcard redirect, which lets previews sign in,
rules it out.

**Success:** each shows the client's details (without its secret), then
two `Created version …` lines.

**If it fails:** if the client was created but a secret was not stored, the
secret is lost: `./identity-cli --env prod client delete <client-id>` and
run that `create_web_client` again.

### 5c. The two command-line clients

Public clients; their ids are not secret.

```sh
./identity-cli --env prod client create --name "Gray CLI" \
  --redirect-uris "http://127.0.0.1/callback" \
  --scopes "gray:read,gray:write" \
  --resources "https://app.graytasks.com/api"
./identity-cli --env prod client create --name "Gray CLI (staging)" \
  --redirect-uris "http://127.0.0.1/callback" \
  --scopes "gray:read,gray:write" \
  --resources "https://staging.graytasks.com/api"
```

**Success:** each prints `Client Secret: (none - public client)`. Note both
**Client ID**s: step 7 puts them in the ConfigMaps.

### 5d. Refresh staging identity from production

Neon console → identity's project → **Branches** → identity's staging
branch (`development`, the branch identity's bifrost registry entry names as
`parent`) → **Reset from parent** → confirm. Never reset `production`.

**Success:**

```sh
./identity-cli --env staging resource list   # the four Gray resources
./identity-cli --env staging client list     # the four Gray clients
```

**If it fails:** if they are missing, the reset was of another branch or did
not finish; check the branch's parent is `production` and reset again.
Staging sign-in (step 12) does not work until this is done.

## 6. Secrets: check the eight values

Steps 4 and 5 stored each value the moment it existed, since a password or a
client secret existed nowhere else. Check that all eight have an enabled
version, without reading any:

```sh
for s in gray_prod_database_url gray_prod_migrate_database_url gray_prod_idp_client_id gray_prod_idp_client_secret \
         gray_staging_database_url gray_staging_migrate_database_url gray_staging_idp_client_id gray_staging_idp_client_secret; do
  printf '%-36s %s\n' "$s" "$(gcloud secrets versions list "$s" --project=ethans-services --filter='state=ENABLED' --format='value(name)' --limit=1)"
done
gcloud secrets get-iam-policy gray_prod_migrate_database_url --project=ethans-services --format='value(bindings.members)'
```

**Success:** every line ends in a version number, and the owner's address
is readable only by `gray-prod-migrate-sa`.

**If it fails:** a blank line names the secret to add again, in the step
that creates it (4b, 4e, 4f or 5b).

## 7. Gray, the first merge

1. PR G1 (#20) already carries both command-line client ids from step 5c,
   and your identity user id. Check them before merging, on the pull
   request's branch, since the files are not on `main` yet:

   ```sh
   cd <gray-checkout> && gh pr checkout 20
   grep -H -E 'CLI_CLIENT_ID|ALLOWED_USER_IDS' k8s/prod/configmap-env.yaml k8s/staging/configmap-env.yaml
   ```

   `k8s/prod/configmap-env.yaml` must name the **Gray CLI** client and
   `k8s/staging/configmap-env.yaml` the **Gray CLI (staging)** client.
2. When `Go`, `Go (musl)`, `Secrets` and `Image` pass, mark the pull request
   ready and merge it. Merging starts `gray-build`.
3. Gray's builds run in `us-central1`; without `--region` the list shows only
   global builds, and Gray's would seem missing.

   ```sh
   gcloud builds list --region=us-central1 --project=ethans-services \
     --filter='substitutions.TRIGGER_NAME="gray-build"' \
     --limit=1 --format='table(id,status,substitutions.SHORT_SHA)'
   gcloud artifacts docker tags list us-central1-docker.pkg.dev/ethans-services/containers/gray \
     --project=ethans-services --format='value(tag)'
   ```

**Success:** the build is `SUCCESS`, and its `SHORT_SHA` is among the tags
(with `buildcache`). That SHA is `<first-sha>`. Nothing is deployed yet.
bifrost shows no build badge for Gray until PR B1 is deployed (step 11).

**If it fails:** `gcloud builds log <id> --region=us-central1 --project=ethans-services`
shows why. Fix it in a new pull request; the first successful build is then
`<first-sha>`. If no build started, check the trigger (step 3) and that the
connection's GitHub App installation can see `gray` (step 2). If the build
failed at once with `SHORT_SHA is '', not a short commit SHA`, the 2nd-gen
trigger did not set `SHORT_SHA`: the build refuses to push an image without
its commit's tag. Report it, because the build files then need the tag from
another substitution.

## 8. Gray, the second merge: the seed image

Without a real image named in the Applications, the first sync's Job could
not pull its image and nothing would start. Give `<first-sha>` to the
implementing agent (plan Task 8, PR G2), or make the change yourself on a
branch, as one commit with both parts:

1. In `k8s/argocd/applications.yaml`, in **both** Applications, replace the
   two comment lines under `spec.source` that say the seed is added by the
   second merge with:

   ```yaml
       kustomize:
         images:
           - us-central1-docker.pkg.dev/ethans-services/containers/gray=us-central1-docker.pkg.dev/ethans-services/containers/gray:<first-sha>
   ```

2. In `api/internal/deploytest/argocd_test.go`, change `const seeded = false`
   to `const seeded = true`. While it is false, the test refuses any seed;
   once it is true, it requires one in each Application.

**Success:** CI passes: `TestApplicationsSeedImage` requires exactly one
seed in each Application, a bare short SHA, the same in both. PR G2 merges.
It builds a second image, which staging will move to after step 9; that is
expected.

## 9. ArgoCD: apply the Applications

First check that the seed names an image that exists. The tests check only
the tag's form, and a mistyped SHA would leave both environments in
`ImagePullBackOff` through long retries:

```sh
cd <gray-checkout> && git switch main && git pull
grep -o 'containers/gray:[0-9a-f]*$' k8s/argocd/applications.yaml   # twice, both <first-sha>
gcloud artifacts docker images describe \
  us-central1-docker.pkg.dev/ethans-services/containers/gray:<first-sha> --project=ethans-services
```

It must describe the image (with its digest). If it says the image is not
found, the seed is wrong: correct it on `main` (step 8) before going on.
Then apply:

```sh
kubectl apply -f k8s/argocd/applications.yaml -f k8s/argocd/image-updater.yaml
kubectl -n argocd get applications gray-staging gray-prod -w
```

In each Application's first sync, the namespace, service accounts, secret
classes and ConfigMaps come first, then the `gray-migrate` Job, then the
Deployment.

**Success:** both become `Synced` and `Healthy` within a few minutes. Then,
for `gray-prod` and `gray-staging`:

```sh
kubectl -n gray-prod get job gray-migrate                # COMPLETIONS 1/1
kubectl -n gray-prod logs job/gray-migrate               # msg="database is up to date" version=… build=<first-sha>
kubectl -n gray-prod rollout status deploy/gray          # successfully rolled out
kubectl -n gray-prod logs deploy/gray | grep -E '"msg":"(starting|listening)"'   # "build":"<first-sha>" on starting
kubectl -n gray-prod port-forward svc/gray 8080:80 &
sleep 2; curl -s localhost:8080/api/live; kill %1        # {"status":"ok"}
```

The server writes `listening` only once it has reached the database as
`gray_app` and its schema safety check, the migration among its rules, has
passed; nothing anonymous asks the database again after that. Step 12
checks the database through a signed-in request.

Shortly after, staging's Image Updater moves it to PR G2's build:
`kubectl -n argocd get application gray-staging -o jsonpath='{.spec.source.kustomize.images}'`.

**If it fails:**

| What you see | Cause and fix |
|---|---|
| The `gray-migrate` Job's pod `ImagePullBackOff` on `override-required`, and no Deployment | No seed image: step 8. The Job never starts, so nothing else changes; its deadline ends it after 25 minutes |
| Job pod stuck `ContainerCreating`, `FailedMount` in `kubectl describe pod -l job-name=gray-migrate` | The migrate secret has no version (step 6), or the migrate account's binding is missing (infra). The Job's deadline ends it after 25 minutes and ArgoCD retries; after the fix, to retry at once, terminate the running operation first (ArgoCD's UI: the Application, then **Terminate** on the running sync), then **Sync** |
| A manual sync fails at once, "another operation is already in progress" | A sync, waiting on the `gray-migrate` hook, is still running. Terminate it first (ArgoCD's UI: the Application, then **Terminate**), then sync |
| Job `Failed` | `kubectl logs job/gray-migrate`; for "dirty", see "When a migration fails" in `README.md`. The Deployment was not changed |
| Pod `CreateContainerConfigError: secret "gray-prod-secrets" not found` | Normal for a few seconds: the CSI driver creates the Secret when the pod's volume mounts. If it lasts, `kubectl describe pod` shows the mount failure |
| Pod exits 1, log says `refusing to start` | The log lists every problem: `migration:` (the database is not at this build's migration), `collation:` (step 4c), `role:` (`gray_app` has an attribute or membership it must not; never create roles in Neon's console) |

## 10. Cloudflare: tunnel route, staging DNS record, rate limit

**The production route.** Zero Trust → **Networks → Tunnels** → the fleet's
tunnel → **Routes → Add route → Published application**: subdomain `app`,
domain `graytasks.com`, no path; service type **HTTP**, URL
`gray.gray-prod.svc.cluster.local`. Save. This also creates the proxied DNS
record.

```sh
curl -sS -o /dev/null -w '%{http_code}\n' https://app.graytasks.com/api/live   # 200
```

If it fails: a 404 is the tunnel's catch-all (check the hostname); a 502
means the service URL is wrong; a DNS error means the record was not made
(add a proxied CNAME `app` → `<tunnel-id>.cfargotunnel.com`).

**The staging record.** `graytasks.com` → **DNS → Records → Add record**:
type **CNAME**, name `staging`, target `staging-ingress.tailc06f30.ts.net`,
proxy status **DNS only** (grey cloud: Cloudflare's edge cannot reach a
tailnet address). Save.

```sh
dig +short staging.graytasks.com                          # staging-ingress.tailc06f30.ts.net. then an address
kubectl -n gray-staging get certificate                   # staging-graytasks-com-tls  READY True
curl -sS https://staging.graytasks.com/api/live           # on the tailnet: {"status":"ok"}
```

The certificate is issued by DNS-01 and may take a few minutes. If it stays
not ready, `kubectl -n gray-staging describe challenge` says why; a hang
with no error is step 1's missing **Zone / Read**.

**The sign-in rate limit.** `graytasks.com` → **Security → WAF → Rate
limiting rules → Create rule**:

- Name: `Gray sign-in`
- If incoming requests match (edit expression):
  `(http.request.uri.path eq "/oauth/login") or (http.request.uri.path eq "/oauth/callback")`
- With the same characteristics: **IP**
- When rate exceeds: **5** requests per **10 seconds**
- Then: **Block**, for **10 seconds**
- Deploy.

Check the period your plan allows before deciding: the dialog offers only
your plan's periods and durations (on the free plan, 10 seconds for both,
one rule, IP only). If it offers others, keep about 5 sign-in requests per
10 seconds per address. The expression uses only the path, which every plan
permits; it needs no host, because only `app.graytasks.com` passes through
Cloudflare's edge (staging is DNS-only).

```sh
for i in 1 2 3 4 5 6 7 8; do curl -s -o /dev/null -w '%{http_code} ' https://app.graytasks.com/oauth/login; done; echo
```

**Success:** five redirects (`3xx`), then `429`. Wait ten seconds and one
more request redirects again. `/oauth/login` only sets sign-in cookies and
redirects; these requests call nothing.

## 11. Bifrost: the registry entry

PR B1 adds Gray to bifrost's registry. bifrost already finds, runs and reads
Cloud Build triggers and builds outside the `global` location, which Gray's
`us-central1` triggers need: that change (bifrost #97) is merged and
promoted.

1. **Verify the parent branch by endpoint, not by name.**

   ```sh
   secret_value gray_staging_database_url | url_host
   ```

   The host's first label, less `-pooler`, is an endpoint id `ep-…`. Neon
   console → Gray's project → **Branches → staging → Computes** must show
   the same id. If not, staging's address names another branch: fix it
   (step 4f) first.
2. Check PR B1's entry in `internal/registry/registry.yaml` (and the
   assertions in `registry_test.go`) against what a preview of Gray needs.
   Gray's Neon project is `delicate-lake-93475504` and its database
   `neondb` (step 4); step 4g showed Neon returns `gray_app`'s address, so
   the entry keeps its `preview:` block:

   ```yaml
   gray:
     urls:
       staging: https://staging.graytasks.com
       prod: https://app.graytasks.com
     preview:
       neon:
         project: delicate-lake-93475504
         database: neondb
         role: gray_app
         migrateRole: neondb_owner
         parent: staging
       migrate: ["/app/gray-server", "migrate"]
       env:
         APP_BASE_URL: "{{ url self }}"
         IDP_BASE_URL: "{{ internalUrl identity }}"
         IDP_PUBLIC_URL: "{{ url identity }}"
   ```

   - `APP_BASE_URL` is required: without it a preview's sign-in redirects
     to staging. `IDP_BASE_URL` and `IDP_PUBLIC_URL` are optional: unless
     identity is in the same preview they resolve to staging's own values.
   - It must not set `IDP_AUDIENCE`, `API_RESOURCE_URL`, `MCP_RESOURCE_URL`,
     `CLI_CLIENT_ID`, `ALLOWED_USER_IDS`, `DATABASE_MAX_CONNS`, `ENV` or
     `DATABASE_URL_FILE`. Each of the first seven inherits staging's value
     from `k8s/staging/configmap-env.yaml` (a preview's inherited
     `MCP_RESOURCE_URL` names staging, not the preview, so a preview serves
     no MCP, as intended), and `DATABASE_URL_FILE` beside the
     `DATABASE_URL` bifrost gives the migrate initContainer would make
     `migrate` refuse to run.
   - No `required:`, `baseDir` or `stagingDir`: the fleet's `base` and
     `staging` are Gray's.
3. When its checks pass, merge it. Wait for `bif status bifrost` to show
   staging on the new commit, then `bif promote bifrost`.
4. Rebuild your local `bif`, which carries the registry it was built with:

   ```sh
   cd <bifrost-checkout> && git switch main && git pull && make install
   ```

**Success:** `bif status gray` lists staging and production on Gray images
and Gray's latest build, and bifrost shows a Gray card with a build badge and
a pipeline link that opens `us-central1`'s build history. Previews copy staging's synced Secret; check
it holds exactly the three keys, without reading any value:

```sh
kubectl -n gray-staging get secret gray-staging-secrets -o json | jq -r '.data | keys[]'
```

Then, if previews are on, try one: `bif preview up <a gray branch>`; when it
is ready, on the tailnet, `curl -sS https://gray-<tag>.preview.footstrike.run/api/live`
answers `{"status":"ok"}` (a preview answers only once its start-up
checks of its database have passed); then `bif preview down <tag>`. This is the first
run of a 2nd-gen manual trigger for a branch, so also confirm it built your
branch, not `main`:

```sh
gcloud builds list --region=us-central1 --project=ethans-services \
  --filter='substitutions.TRIGGER_NAME="gray-preview-build"' --limit=1 \
  --format='table(id,status,substitutions.BRANCH_NAME,substitutions.SHORT_SHA)'
```

`BRANCH_NAME` must be the branch you named. If it is `main`, the trigger ignores
the branch bifrost passes: report it, since previews would then show `main`.

**If it fails:** `bif` says `gray` is unknown: rebuild it (4). A preview
fails with "no preview build trigger configured for gray": the running
bifrost did not find `gray-preview-build` when it started, since it lists
triggers once, at start-up. Either the trigger is not in `us-central1`
(step 3), or listing that location failed then, which bifrost's log says;
restart bifrost once that is fixed. It fails starting or reading Gray's build: `gcloud builds list
--region=us-central1 --project=ethans-services --filter='substitutions.TRIGGER_NAME="gray-preview-build"' --limit=3`
shows whether Cloud Build ran it and on which branch; a permission error
names what bifrost's account lacks, which infra does not yet grant (the plan,
open question 12). A preview fails at its Neon stage: step 4g's answer has changed. It fails waiting for
pods: `kubectl -n preview-<tag> logs deploy/gray -c migrate`, then
`-c gray`. It fails copying the secret: staging's pod is not running, and
the synced Secret exists only while a pod mounts its class.

## 12. Check

- **Staging, on the tailnet.** In a browser, open
  `https://staging.graytasks.com/oauth/login`, sign in at staging identity,
  and approve the consent screen (expected: the staging client cannot be
  trusted). Then open `https://staging.graytasks.com/api/v1/me` in the same
  browser: your user, as JSON. The page sign-in returns you to may be an
  error until the web app exists; `/api/v1/me` is the check.
- **Production.** The same at `https://app.graytasks.com`, with no consent
  screen.
- **Configuration.** `curl -s https://app.graytasks.com/api/v1/config | jq`
  shows `prod`, identity's public URL, the **Gray CLI** client id and the
  resource `https://app.graytasks.com/api`; staging's shows its own.
- **Promotion.** After the next merge to `main`, `bif status gray` shows
  staging ahead of production. `bif promote gray`; ArgoCD runs
  `gray-migrate` in `gray-prod`, then rolls the Deployment, and
  `kubectl -n gray-prod get deploy gray -o jsonpath='{.spec.template.spec.containers[0].image}'`
  names the new SHA.

**If it fails:** sign-in errors at identity mean the registrations
(step 5) or, for staging, the reset (5d); a `403` "not invited" means
`ALLOWED_USER_IDS`; the server's log (`kubectl -n gray-<env> logs deploy/gray`)
names any other cause without quoting a token.

## 13. Infra: the uptime check

Only now that production answers, so that it does not alert in the meantime.

1. Record the tunnel's live configuration version:

   ```sh
   kubectl logs -n cloudflared deploy/cloudflared | grep "Updated to new configuration" | tail -n 1
   ```

   On PR I2's branch, set the "Config version" row of
   `docs/cloudflare-tunnel.md` to that `version=` with today's date, and
   check the logged configuration includes `app.graytasks.com`.
2. In `<infra-checkout>`, on PR I2's branch, check that its entry asks
   `/api/live`, which never touches the database: the check runs every
   minute from three regions, and one that touched the database would keep
   Neon's compute from ever suspending.

   ```sh
   grep -n '"gray"' __main__.py     # "gray": ("app.graytasks.com", "/api/live"),
   ```

3. Merge PR I2, then:

   ```sh
   cd <infra-checkout> && git switch main && git pull
   pulumi preview     # exactly one change: + gray-prod-uptime
   pulumi up
   ```

**Success:** Cloud Monitoring → **Uptime checks** → "gray prod health" is
passing from all three regions within a few minutes.

**If it fails:** a failing check while `curl https://app.graytasks.com/api/live`
answers 200 is the checker's path or host; compare with Haruspex's entry,
but keep the path `/api/live`.

## The web app's first release

The web app ships in the server's image (`/app/web`, `WEB_DIST`), so the
release that first holds it deploys as any other. Before `bif promote
gray` takes it to production, check what no automated test can:

1. **The suite on the merge commit.** From the root, on `main` at the
   merge: `make web-install && make web-e2e`. It must pass.
2. **Back after signing out.** In real Safari and real Chrome, on
   staging: sign in, sign out from the account menu, press the browser's
   Back. The sign-in screen must show, never the previous user's tasks.
3. **Cloudflare leaves the page alone.** In the dashboard for
   `graytasks.com`: Speed → Optimization, Rocket Loader off; Scrape
   Shield, Email Address Obfuscation off. Then fetch the page through the
   zone and compare its headers with the server's:
   `curl -sI https://app.graytasks.com/` must show `Cache-Control:
   no-store` and the `Content-Security-Policy` that
   `scripts/smoke-image.sh` names as `app_policy`, unchanged. Anything the
   zone injects would be blocked by that policy and break the page.
4. **Sign-in from an installed app.** On an iPhone, open
   `https://app.graytasks.com` in Safari, Share → Add to Home Screen, open
   it from the home screen, and sign in: it leaves for identity and must
   come back to the installed app, signed in.
5. **Staging under a deploy.** With staging open in a browser tab, the
   console open: check it shows no `Content-Security-Policy` violation as
   you use the app; then merge something small and watch the rolling
   deploy reach the tab. The tab must go on working, or reload itself once
   and then work; never a blank page.

The web design (`docs/superpowers/specs/2026-12-03-web-design.md`) also
lists what needs a real phone to verify; none of it blocks the release.

## MCP: register, connect, check

The MCP server (`/mcp`; README's "The MCP server" and the MCP design,
`docs/superpowers/specs/2026-12-05-mcp-server-design.md`) is served only
where `MCP_RESOURCE_URL` is `APP_BASE_URL` followed by `/mcp`, which both
ConfigMaps set. Its tokens are for that resource alone, which identity
issues only once it is registered: until then an assistant cannot sign
in, and nothing else changes. Register first, then deploy.

### Register the two resources, in both identity databases

Unlike section 5's resources and clients, register these in **production's
and staging's** identity databases alike. A resource carries no generated
secret, so the two registrations are identical, and staging's survives
the next refresh of staging identity from production because production
has it too; no reset of staging's branch is needed.

```sh
cd <identity-checkout> && git switch main && git pull && make build
for env in prod staging; do
  ./identity-cli --env "$env" resource create --uri https://app.graytasks.com/mcp \
    --name "Gray Tasks (assistants)" \
    --scope "gray:read=Read your tasks, projects, labels and saved filters" \
    --scope "gray:write=Create, change and delete your tasks, projects, labels and saved filters" \
    --dynamic-clients
  ./identity-cli --env "$env" resource create --uri https://staging.graytasks.com/mcp \
    --name "Gray Tasks (assistants, staging)" \
    --scope "gray:read=Read your tasks, projects, labels and saved filters" \
    --scope "gray:write=Create, change and delete your tasks, projects, labels and saved filters" \
    --dynamic-clients
done
```

`--dynamic-clients` lets a client identified by its metadata document, as
claude.ai and Claude Code are (identity admits those whose `client_id`
host is on its `CIMD_ALLOWED_HOSTS`), ask for the resource; no client is
registered. The consent screen names the client's host, the resource's
name and host, and each scope's text.

**Success:** `./identity-cli --env prod resource list` and `./identity-cli
--env staging resource list` each show both `/mcp` resources, with their
two scopes.

### Deploy, and check the endpoint

Merging the pull request that set `MCP_RESOURCE_URL` deploys staging; `bif
promote gray` deploys production, as for any change. Then, on each:

```sh
kubectl -n gray-<env> logs deploy/gray | grep 'api: serving MCP'    # resource=https://<host>/mcp
curl -sS https://app.graytasks.com/.well-known/oauth-protected-resource/mcp
#   {"resource":"https://app.graytasks.com/mcp","authorization_servers":["https://identity.ethanswan.com"],...}
curl -sS -o /dev/null -D - -X POST -H 'Content-Type: application/json' -d '{}' https://app.graytasks.com/mcp \
  | grep -i -e '^HTTP' -e '^www-authenticate'
#   HTTP/2 401 and Bearer resource_metadata="https://app.graytasks.com/.well-known/oauth-protected-resource/mcp", scope="gray:read gray:write"
```

(Staging the same, from the tailnet, with its host.) A log line `api: MCP
is off; /mcp answers 503` says why it is not served: the variable is
missing, malformed (the line says how, without quoting it), or not on
`APP_BASE_URL`'s origin.

**Cloudflare.** Production is behind Cloudflare, and Claude's servers call
from `160.79.104.0/21`. If connecting claude.ai fails with a 403 that
carries no `X-Request-Id` header (so not Gray's), a WAF or bot rule is
blocking them: `graytasks.com` → **Security → WAF → Custom rules → Create
rule**, name `Gray MCP`, expression `(http.request.uri.path eq "/mcp") or
(http.request.uri.path eq "/.well-known/oauth-protected-resource/mcp")`,
action **Skip** the rules that blocked it, and deploy. The sign-in rate
limit (section 10) covers `/oauth/*` only and does not touch these.

### Staging, with Claude Code on the tailnet

Staging and staging identity are on the tailnet, so claude.ai cannot
reach them; Claude Code on a tailnet machine can:

```sh
claude mcp add --transport http gray-staging https://staging.graytasks.com/mcp
```

then `/mcp` in a Claude Code session, choose `gray-staging`, sign in at
staging identity and allow. Then ask it to run every tool once, in this
order, so that each has something to act on, and read each result:

1. `get_overview`, `list_projects`, `list_filters`.
2. `create_project` "MCP check"; `create_label` "probe" in it;
   `list_labels` of it.
3. `add_task` "Check the MCP server" in "MCP check", due today, label
   "probe"; `list_tasks` with `project` "MCP check"; `get_task` of its ref.
4. `update_task` (priority 1); `add_comment`; `set_task_labels` to `[]`
   and back to `["probe"]`.
5. `complete_task` with today as `occurrence_date`, then `reopen_task`.
6. `add_task` "Repeat check", due today, `rrule` `FREQ=DAILY`;
   `skip_task` with today as `occurrence_date`.
7. `move_task` "Check the MCP server" to the personal project (it says
   the label came off).
8. `save_filter` "MCP check" with `where` `priority = 1`; `list_tasks`
   with `filter` "MCP check"; `update_filter` its `where` to `priority <=
   2`; `rename_label` "probe" to "probed"; `rename_project` "MCP check" to
   "MCP checked".
9. `delete_filter`, `delete_label`, `delete_task` (both tasks, by their
   ids from `get_task`), `delete_project`. Claude Code asks before each
   of these four, and before nothing else.

**Success:** every tool answered, the writes show in staging's web app,
and the four deletes asked first.

### Production, with claude.ai on a computer and a phone

claude.ai → **Settings → Connectors → Add custom connector**, URL
`https://app.graytasks.com/mcp`, **Connect**, sign in at identity and
allow. Ask "what's on my plate today?" (`get_overview`), then a change
and a read-back, on a computer; then the same in the phone app, which
uses the connectors added on claude.ai. Claude Code, on any machine:

```sh
claude mcp add --transport http gray https://app.graytasks.com/mcp
```

**The idle check.** Leave the assistant idle after its last call and
watch the Neon project's compute: it suspends about five minutes later.
Listing tools touches no database, so a client that only lists them
keeps nothing awake; if the compute stays active, `kubectl -n gray-prod
logs deploy/gray | grep 'mcp: tool call'` shows whether something is
calling tools. The next call after it suspended waits for it to wake,
usually 1 to 3 seconds, at most 8; one that waits longer is a tool error
saying nothing was done (a web or CLI request, `503 TIMEOUT`), and the
log has the warning `auth: a user lookup ran out of time before the
database answered`. Now and then is a slow wake; every request, a
database that does not answer, for which Neon's console is the place to
look (server design 5.3, "Waking the database").

### Revoking, and turning it off

- **One assistant:** identity's connected apps page
  (`https://identity.ethanswan.com/oauth/connected-apps`) → disconnect.
  Gray checks tokens itself and never asks identity about one, so the
  assistant's access ends when its access token expires, within the hour.
- **One person:** remove them from `ALLOWED_USER_IDS`; refused at their
  next request, as everywhere.
- **New sign-ins:** `./identity-cli --env <env> resource update
  https://app.graytasks.com/mcp --dynamic-clients=false` (in both
  databases) stops identity issuing new tokens for it; issued ones work
  until they expire.
- **The endpoint:** remove `MCP_RESOURCE_URL` from
  `k8s/<env>/configmap-env.yaml` and deploy (`TestEnvironmentConfig`
  expects it, so change `section8` in
  `api/internal/deploytest/config_test.go` with it): `/mcp` then answers
  503 and its metadata 404.

## Rolling back

Rollback is forward-only past a migration. The server refuses to start unless
the database is at exactly its own migration version, so once the migrate Job
has applied a release's migration, no earlier image can start again.

**Did the release carry a migration?**
`git diff --stat <previous-sha> <current-sha> -- api/migrations` lists a new
file if it did.

**No migration: roll back normally.**

- Production: in bifrost, **Rollback** on Gray's production card, or by hand:

  ```sh
  kubectl -n argocd patch application gray-prod --type merge -p \
    '{"spec":{"source":{"kustomize":{"images":["us-central1-docker.pkg.dev/ethans-services/containers/gray=us-central1-docker.pkg.dev/ethans-services/containers/gray:<previous-sha>"]}}}}'
  ```

  ArgoCD runs the older image's Job (nothing to apply) and rolls the
  Deployment back.
- Staging: the Image Updater moves staging to the newest build, so a patch
  would not last. Revert the change on `main`; the revert's build reaches
  staging on its own.

**A migration: do not roll back; fix forward.** An attempt changes nothing:
the older image's migrate Job fails first (its binary does not know the
database's version), so ArgoCD never touches the Deployment, retries, then
shows the sync as failed while the current release keeps serving. Undo the
attempt by setting the image back to the current SHA (bifrost, or the patch
above). Then fix forward: revert or repair on `main`, let staging take it,
and `bif promote gray`. To undo the schema change itself, write a new
migration.

**During a deploy,** if the old pod restarts after the Job has migrated, it
refuses to start; the new pod becomes ready moments later. If the new one
also fails, fix forward.

**A migration that failed partway** leaves the database marked dirty: follow
"When a migration fails" in `README.md`, connecting with
`psql "$(secret_value gray_<env>_migrate_database_url)"`.

## Migrations

Most of what keeps a migration safe is automatic, so an ordinary one needs
nothing by hand. One that changes security policies needs one step more, a
restore point. Everything after that is for when something goes wrong, or
when you want to look.

### An ordinary migration

Merge the pull request, glance at staging, promote:

1. **Merge.** Staging takes the release by itself (README.md, "From a
   merge to staging and production").
2. **Glance at staging.** bifrost or ArgoCD shows `gray-staging` synced
   and healthy, and staging answers:
   `GRAY_SERVER=https://staging.graytasks.com gray ls`, or the app in a
   browser on the tailnet.
3. **Promote:** `bif promote gray`.

Nothing else is done by hand, because:

- **It runs before the new server.** ArgoCD runs the `gray-migrate` Job
  first (sync wave 0) and touches the Deployment (wave 1) only if it
  succeeds; the old pod serves until the new one is ready.
- **It is all or nothing.** Each new migration is one transaction
  (`TestMigrationsAreOneTransaction`): one that fails leaves nothing behind.
- **A lock failure is undone and retried.** On SQLSTATE 55P03 or 40P01 the
  previous version is recorded again, not dirty, and the Job's second
  attempt and ArgoCD's five sync retries start it over.
- **A wrong schema never serves.** The server's start-up schema check
  (`internal/schemacheck`'s `migration:` rule) refuses to start unless the
  database is at exactly its version, not dirty; the old pod keeps serving
  meanwhile.

One gap: there is one replica, and the old pod cannot start again against
the new version, so if it restarts between the Job and the new pod's
readiness, production is down until the new pod is ready.

### A migration that changes policies

A migration that changes row-level security, grants, roles or the views
(as 0011 did) has one more step, because there are no down migrations:
**just before `bif promote gray`, make a restore point.** In Neon, create a
branch of `production` from the current point in time (**Branches → New
branch**), named `before-<version>-<date>`; or confirm in the project's
settings that Neon's history window covers this moment and will for as
long as you might want to go back. If the migration must be undone, the
way back is Neon's restore of `production` to that point, then the
previous image ("Rolling back", above); anything written after the point
is lost. Delete the branch once the release has run for a while.

Then promote as for any migration. Staging needs no restore point unless
you want one.

### If something goes wrong

These use the owner's address, the direct host, through one more helper;
`<env>` is `staging` or `prod`:

```sh
# psql as the owner on <env>'s direct host: owner_psql <env> [psql arguments]
owner_psql() { local env=$1; shift; psql "$(secret_value "gray_${env}_migrate_database_url")" -X "$@"; }
```

- **The Job's log** says what happened:

  ```sh
  kubectl -n gray-<env> logs job/gray-migrate -f
  ```

  - `msg="database is up to date" version=<version>`: it is applied.
  - "could not lock a table it needed (SQLSTATE 55P03)" or "(SQLSTATE
    40P01)", then "version `<previous>` is recorded again, not dirty, so
    the next run starts it over": nothing was applied and nothing needs
    repair; the retries run it again by themselves (`kubectl -n
    gray-<env> logs -l job-name=gray-migrate --tail=50`). If every attempt
    gives up, look for a long transaction (below).
  - Anything else, "stays recorded as dirty, for a person to repair" among
    it, leaves the new version recorded, dirty: follow "When a migration
    fails" in `README.md`, with `owner_psql <env>` for its SQL. Record the
    previous version only once you know nothing of the migration was
    applied (for 0011, the query under "Migration 11" below).
- **The Deployment.** If the new pod does not become ready, its log says
  why; fix forward ("Rolling back"):

  ```sh
  kubectl -n gray-<env> rollout status deploy/gray --timeout=10m
  kubectl -n gray-<env> logs deploy/gray
  ```

- **The version:** `<version>|f` is applied; a `t` is dirty.

  ```sh
  owner_psql <env> -At -c 'SELECT version, dirty FROM public.schema_migrations;'
  ```

- **A long transaction.** A migration that locks its tables first (0011,
  and any later one that changes a policy or locks two or more tables)
  gives up after 30 seconds while a session holds one of them:

  ```sh
  owner_psql <env> -c "SELECT pid, usename, application_name, state,
      date_trunc('second', now() - xact_start) AS in_transaction, wait_event_type
    FROM pg_stat_activity
    WHERE datname = current_database() AND pid <> pg_backend_pid() AND xact_start IS NOT NULL
    ORDER BY xact_start;"
  ```

  Nothing, or rows a few seconds old, is normal: each of the server's
  statements ends within 9 seconds. A row in a transaction for longer, or
  `idle in transaction`, is most likely a `psql` of yours left open: end
  it, and let the retries run.
- **Undoing a migration:** the restore point (above), then the previous
  image.

### Optional checks

None is needed; each is here for when you want to look.

- **Statistics.** Whether Postgres has ever analyzed each table:

  ```sh
  owner_psql <env> -c "SELECT relname, n_live_tup, n_mod_since_analyze, last_analyze, last_autoanalyze
    FROM pg_stat_user_tables WHERE schemaname = 'gray' ORDER BY relname;"
  ```

  If `labels`, `projects`, `project_members` or `users` has both
  `last_analyze` and `last_autoanalyze` empty, you may analyze them once,
  by hand; it changes no data and takes a moment. Never schedule it:
  anything periodic that touches the database keeps Neon's compute from
  suspending. Autovacuum analyzes a table only after more than 50 of its
  rows change, so a small account's tables may never have been.

  ```sh
  owner_psql <env> -v ON_ERROR_STOP=1 -c 'ANALYZE gray.labels, gray.projects, gray.project_members, gray.users;'
  ```

- **The CLI against staging**, in a project made for it, so that no task
  of yours is touched. Every command should answer, with no `TIMEOUT` and
  no `DATABASE_ERROR`; nothing is deleted for good, only marked deleted.

  ```sh
  export GRAY_SERVER=https://staging.graytasks.com    # this shell only
  gray whoami || gray login
  gray project add rollout-check
  gray label add urgent --project rollout-check
  gray add "Rollout check" -P rollout-check -l urgent --due today   # prints the task's short id: <ref>
  gray ls
  gray ls --where "'urgent' = ANY(labels)"           # the new task among the rows
  gray show <ref>
  gray edit <ref> -p 1
  gray done <ref>
  gray label rm urgent --project rollout-check --yes # deleting a label retires its links
  gray show <ref>                                    # no labels now
  gray project rm rollout-check --yes
  unset GRAY_SERVER
  ```

### Migration 11: membership as an array

Migration 11 (`0011_membership_array.up.sql`) changes all 17 policies that
test project membership, replaces `gray.is_project_member` with
`gray.member_project_ids`, rebuilds an index of `gray.task_labels`, and
fences `api.tasks` (section 8 of the membership design,
`docs/superpowers/specs/2026-12-03-membership-performance-design.md`). It
changes policies, so make the restore point first (`before-0011-<date>`);
nothing else is done by hand.

- **Its catalog checks** (optional), on either environment:

  ```sh
  owner_psql <env> -At -v ON_ERROR_STOP=1 <<'SQL'
  SELECT 'version: ' || version || ', dirty: ' || dirty FROM public.schema_migrations;
  SELECT 'definers: ' || string_agg(p.oid::regprocedure::text, ', ' ORDER BY p.proname)
    FROM pg_proc p WHERE p.pronamespace = 'gray'::regnamespace AND p.prosecdef;
  SELECT 'policies naming is_project_member: ' || count(*) FROM pg_policies
    WHERE schemaname = 'gray' AND (qual LIKE '%is_project_member%' OR with_check LIKE '%is_project_member%');
  SELECT 'task_labels indexes: ' || string_agg(indexname, ', ' ORDER BY indexname)
    FROM pg_indexes WHERE schemaname = 'gray' AND tablename = 'task_labels';
  SELECT 'api.tasks: ' || array_to_string(reloptions, ',') || ', fenced: '
         || (pg_get_viewdef('api.tasks'::regclass) LIKE '%OFFSET 0%')
    FROM pg_class WHERE oid = 'api.tasks'::regclass;
  SQL
  ```

  **Applied:**

  ```
  version: 11, dirty: false
  definers: gray.create_project(text), gray.ensure_user(text,text,text), gray.member_project_ids()
  policies naming is_project_member: 0
  task_labels indexes: task_labels_pkey, task_labels_task_id_project_id_idx, task_labels_task_id_project_id_label_id_live_key
  api.tasks: security_barrier=true, fenced: true
  ```

- **For the membership design's record** (optional): whether Neon
  compiles with JIT, `owner_psql prod -At -c "SELECT pg_jit_available(),
  current_setting('jit');"`.
- **Whether anything of 11 was applied**, the one check needed after a
  failure that leaves 11 recorded dirty, before recording 10 by hand:

  ```sh
  owner_psql prod -At -v ON_ERROR_STOP=1 <<'SQL'
  SELECT 'member_project_ids absent: ' || (to_regprocedure('gray.member_project_ids()') IS NULL)
      || ', is_project_member present: ' || (to_regprocedure('gray.is_project_member(uuid)') IS NOT NULL)
      || ', old index present: ' || (to_regclass('gray.task_labels_project_id_task_id_label_id_live_key') IS NOT NULL)
      || ', new index absent: ' || (to_regclass('gray.task_labels_task_id_project_id_label_id_live_key') IS NULL)
      || ', policies naming is_project_member: '
      || (SELECT count(*) FROM pg_policies WHERE schemaname = 'gray'
            AND (qual LIKE '%is_project_member%' OR with_check LIKE '%is_project_member%'))
      || ', api.tasks unfenced: ' || (pg_get_viewdef('api.tasks'::regclass) NOT LIKE '%OFFSET 0%');
  SQL
  ```

  **Nothing applied:** `member_project_ids absent: true, is_project_member
  present: true, old index present: true, new index absent: true, policies
  naming is_project_member: 17, api.tasks unfenced: true`. Only then:

  ```sh
  owner_psql prod -v ON_ERROR_STOP=1 -c 'UPDATE public.schema_migrations SET version = 10, dirty = false;'
  ```

  and sync `gray-prod` again in ArgoCD. The file is one transaction of 36
  statements, so it is applied whole or not at all; if the query shows
  every change made (`false, false, false, false, 0, false`), 11 is fully
  applied: record `version = 11` instead. Anything between is not 11's
  doing: stop and look before changing the record.

## Migration 12: label names

Migration 12 (`0012_label_names.up.sql`) adds the constraint
`labels_name_not_a_date_shortcut` to `gray.labels`: no live label may be
named one or more ASCII digits and then one of `d`, `w`, `m` or `y`, in
either case, such as `3d`, `10W` or `1m`, the body of a date shortcut like
`+3d`. Deleted labels may keep any name. It checks every live label as it
adds the constraint, so one already named so, in a live project or a
deleted one, makes it fail: nothing of it is applied, but version 12 is
left recorded as dirty, and until that is repaired the release before it
serves on but its pod cannot restart. So run the pre-flight below on
staging before merging, and on production before `bif promote gray`. A
preview of the branch migrates a copy of staging's database, so it fails
the same way while staging holds such a label.

It locks `gray.labels` with migration 11's loop, for at most 30 seconds,
so "If something goes wrong" applies to it as written, and before it
"The version" is `11|f`. The restore point of "A migration that changes
policies" (`before-0012-<date>`) is optional, since nothing of yours
changes. The `owner_psql` helper is the one under "If something goes
wrong".

1. **Pre-flight.** List every live label the constraint would refuse:

   ```sh
   owner_psql <env> -v ON_ERROR_STOP=1 <<'SQL'
   SELECT l.id, l.name, p.name AS project, p.deleted_at IS NOT NULL AS project_deleted
     FROM gray.labels l JOIN gray.projects p ON p.id = l.project_id
     WHERE l.deleted_at IS NULL AND l.name ~ '^[0123456789]+[dDwWmMyY]$'
     ORDER BY p.name, l.name;
   SQL
   ```

   **Success:** `(0 rows)`. Otherwise, for each row:

   - `project_deleted` `f`: rename the label, or delete it, through the
     release that is running, with either release's gray (the new one
     refuses only a new name of this shape), and `GRAY_SERVER` set to
     staging's address on staging:
     `gray label rename '<name>' '<new name>' --project '<project>'`, or
     `gray label rm '<name>' --project '<project>'`.
   - `project_deleted` `t`: no request reaches a deleted project's
     labels, so mark the label deleted too, which changes nothing anyone
     sees, since its project is gone from every view:

     ```sh
     owner_psql <env> -v ON_ERROR_STOP=1 -c "UPDATE gray.labels SET deleted_at = now() WHERE id = '<id>';"
     ```

   Then run the query again.
2. **If it failed anyway.** The Job's log shows `check constraint
   "labels_name_not_a_date_shortcut" of relation "labels" is violated by
   some row (SQLSTATE 23514)`, and every retry `Dirty database version
   12`. Check that nothing of 12 was applied:

   ```sh
   owner_psql <env> -At -c "SELECT version || '|' || dirty || '|' || (SELECT count(*) FROM pg_constraint
     WHERE conname = 'labels_name_not_a_date_shortcut') FROM public.schema_migrations;"
   ```

   **Expected:** `12|t|0` (the file is one transaction, so `0`). Fix the
   labels as in step 1, then record version 11 again and sync the
   Application again in ArgoCD:

   ```sh
   owner_psql <env> -v ON_ERROR_STOP=1 -c 'UPDATE public.schema_migrations SET version = 11, dirty = false;'
   ```

   If the count is `1`, 12 is fully applied: record `version = 12`
   instead.
3. **The migration's check**, on staging and then on production:

   ```sh
   owner_psql <env> -At -c "SELECT version || '|' || dirty FROM public.schema_migrations;" \
     -c "SELECT conname || '|' || convalidated FROM pg_constraint WHERE conname = 'labels_name_not_a_date_shortcut';"
   ```

   **Success:** `12|f` and `labels_name_not_a_date_shortcut|t`; and
   `gray label add 3d` answers that a label cannot be named like a date
   shortcut, before sending anything.

## Migration 13: overdue across daylight saving

Migration 13 (`0013_overdue_instants.up.sql`) replaces
`gray.tasks_computed` so that `is_overdue` compares instants: a timed task
is overdue once the first moment the user's clock shows its due date and
time has passed, and no longer stops being overdue for up to an hour
after the user's zone falls back (schema design, section 7, `is_overdue`). It
changes no row, policy or grant, and `due_date` and `due_time` mean what
they meant. It is an ordinary migration: merge, glance at staging,
promote ("An ordinary migration"). It does replace a view, which "A
migration that changes policies" covers, but as for 12 the restore point
(`before-0013-<date>`) is optional: nothing of yours changes, and a fault
in the view is fixed by the next migration.

One thing is its own: it waits for the view. It locks no table, so it has
no lock loop, and replacing the view queues behind any request that is
reading tasks, for at most the 5 seconds of its lock timeout; requests
that arrive meanwhile wait behind it, for a moment in the usual case. Of
the tables it holds only what no request's lock conflicts with, so,
unlike 11, which held its seven tables while it replaced the views, it
cannot deadlock with a request (`TestOverdueMigrationQueuesForTheView`).
If a session holds the view for longer, it gives up with 55P03, version
12 is recorded again, not dirty, and the Job's retries run it again ("If
something goes wrong": a long transaction, with 5 seconds in place of
30).

- **Its check** (optional), on staging and then on production:

  ```sh
  owner_psql <env> -At -c "SELECT version || '|' || dirty FROM public.schema_migrations;" \
    -c "SELECT pg_get_viewdef('gray.tasks_computed'::regclass) LIKE '%first_at%';"
  ```

  **Applied:** `13|f` and `t`.

## Migration 14: label names ignore case

Migration 14 (`0014_label_names_ignore_case.up.sql`) makes the names of a
project's live labels unique ignoring case: the unique index
`labels_project_id_folded_name_live_key` replaces
`labels_project_id_name_live_key`, so one project can no longer hold
`Urgent` and `urgent`, nor `Café` typed two ways (with the accent as its
own character or as a mark), nor `a b` and `a  b` (schema design, section
6.6). Deleted labels may keep any name. It checks every live label first,
so if two of one project's already share a name this way, in a live
project or a deleted one, it fails: nothing of it is applied, but version
14 is left recorded as dirty, and until that is repaired the release
before it serves on but its pod cannot restart. So run the pre-flight
below on staging before merging, and on production before `bif promote
gray`. A preview of the branch migrates a copy of staging's database, so
it fails the same way while staging holds such labels.

Otherwise it is an ordinary migration: merge, glance at staging, promote
("An ordinary migration"). It locks `gray.labels` with migration 11's
loop, for at most 30 seconds, so "If something goes wrong" applies to it
as written, and before it "The version" is `13|f`. The restore point of
"A migration that changes policies" (`before-0014-<date>`) is optional,
since nothing of yours changes. Between the Job and the new pod's
readiness the old release still serves, and answers a new label whose
name is taken in another case with `DATABASE_ERROR` rather than naming
the label, since it knows only the old index; nothing is written. The
`owner_psql` helper is the one under "If something goes wrong".

1. **Pre-flight.** List every live label whose name another live label of
   its project has, ignoring case, set by set (`folded` is the name they
   share):

   ```sh
   owner_psql <env> -v ON_ERROR_STOP=1 <<'SQL'
   SELECT p.name AS project, p.deleted_at IS NOT NULL AS project_deleted, l.folded, l.id, l.name
     FROM (SELECT k.*, count(*) OVER (PARTITION BY k.project_id, k.folded) AS alike
             FROM (SELECT id, project_id, name,
                          casefold(btrim(regexp_replace(normalize(name, NFC),
                            '[\t\n\v\f\r \U00000085\U000000a0\U00001680\U00002000\U00002001\U00002002\U00002003\U00002004\U00002005\U00002006\U00002007\U00002008\U00002009\U0000200a\U00002028\U00002029\U0000202f\U0000205f\U00003000]+',
                            ' ', 'g'), ' ')) AS folded
                     FROM gray.labels WHERE deleted_at IS NULL) k) l
     JOIN gray.projects p ON p.id = l.project_id
     WHERE l.alike > 1
     ORDER BY p.name, p.id, l.folded, l.name, l.id;
   SQL
   ```

   **Success:** `(0 rows)`. Otherwise keep one label of each set, and for
   each other one:

   - `project_deleted` `f`: rename it to a name no other label of its
     project has in any case, or delete it, through the release that is
     running, with either release's gray, and `GRAY_SERVER` set to
     staging's address on staging. Name it by its id, since gray reads a
     name in any case and would find the whole set:
     `gray label rename <id> '<new name>'`, or `gray label rm <id>`.
     Deleting a label takes it off its tasks; to keep them labelled, put
     the label you keep on them first: `gray ls --where "'<name>' =
     ANY(labels)"` lists them (the comparison there is exact), and `gray
     edit <ref> --add-label <id of the label you keep>` labels each.
   - `project_deleted` `t`: no request reaches a deleted project's labels,
     so mark the label deleted, which changes nothing anyone sees, since
     its project is gone from every view:

     ```sh
     owner_psql <env> -v ON_ERROR_STOP=1 -c "UPDATE gray.labels SET deleted_at = now() WHERE id = '<id>';"
     ```

   Then run the query again.
2. **If it failed anyway.** The Job's log shows `sqlstate=23505
   constraint=labels_project_id_folded_name_live_key table=labels`, and
   every retry `Dirty database version 14`. Postgres's message, which the
   log leaves out, says how many labels clash; the pre-flight query of
   step 1 says which. This is the repair of "When a migration fails" in
   `README.md`, for 14: check that nothing of 14 was applied, fix the
   labels, record 13 again, and let the migration run again. Check:

   ```sh
   owner_psql <env> -At -c "SELECT version || '|' || dirty
       || '|' || (to_regclass('gray.labels_project_id_folded_name_live_key') IS NOT NULL)
       || '|' || (to_regclass('gray.labels_project_id_name_live_key') IS NOT NULL) FROM public.schema_migrations;"
   ```

   **Expected:** `14|t|false|true` (the file is one transaction). Fix the
   labels as in step 1, then record version 13 again and sync the
   Application again in ArgoCD:

   ```sh
   owner_psql <env> -v ON_ERROR_STOP=1 -c 'UPDATE public.schema_migrations SET version = 13, dirty = false;'
   ```

   If it shows `14|t|true|false`, 14 is fully applied: record `version =
   14` instead.
3. **The migration's check**, on staging and then on production:

   ```sh
   owner_psql <env> -At -c "SELECT version || '|' || dirty FROM public.schema_migrations;" \
     -c "SELECT string_agg(indexname, ', ' ORDER BY indexname) FROM pg_indexes WHERE schemaname = 'gray' AND tablename = 'labels';"
   ```

   **Success:** `14|f` and `labels_pkey,
   labels_project_id_folded_name_live_key`; and, in a project with a label
   `urgent`, `gray label add Urgent` answers `NAME: a label named "urgent"
   already exists in this project`.

## Migration 15: track record

Migration 15 (`0015_track_record.up.sql`) adds what a repeating task's
track record needs (track record design, section 4): the column
`gray.tasks.repeat_changed_at`, when how a task repeats last changed (its
repeat mode, or its rule other than an end date), kept by the trigger
`set_repeat_changed_at`, which `gray_app` cannot write around; and the
column `gray.task_events.rolled_forward`, whether "Moves to the next
occurrence" wrote a skipped event, with its one `INSERT` grant to
`gray_app`. Neither column has a default, so no row is rewritten; every
existing task's `repeat_changed_at` and every existing event's
`rolled_forward` is null, and a task's record counts from when it was made.
It checks no data, so there is no pre-flight, and nothing in it can fail
but a lock.

It is an ordinary migration: merge, glance at staging, promote ("An
ordinary migration"). It locks `gray.tasks` and `gray.task_events` together
with migration 11's loop, for at most 30 seconds, so "If something goes
wrong" applies to it as written, and before it "The version" is `14|f`. If
a session holds either table throughout, it gives up with 55P03, version
14 is recorded again, not dirty, and the Job's retries run it again. It
adds one column grant and changes no policy or view, so the restore point
of "A migration that changes policies" (`before-0015-<date>`) is optional,
as for 12 and 14: no row of yours changes.

Between the Job and the new pod's readiness the release before still
serves, and works as it did: it reads no new column; its edits of a rule
or a repeat mode move `repeat_changed_at` through the trigger; and its
completions, skips and rolls name the columns they set, so their events'
`rolled_forward` is null, unknown, which the record reads from the
event's shape as it reads every event from before the migration
(`TestTrackRecordMigrationKeepsWhatIsThere`). Release a `gray` that shows
the record only once the new server serves: against the old one, `gray
show` of a repeating task prints the task, then says the record could not
be read, and exits 1. The `owner_psql` helper is the one under "If
something goes wrong".

- **Its check** (optional), on staging and then on production:

  ```sh
  owner_psql <env> -At -c "SELECT version || '|' || dirty FROM public.schema_migrations;" \
    -c "SELECT (to_regprocedure('gray.set_repeat_changed_at()') IS NOT NULL)
        || '|' || (SELECT count(*) FROM pg_trigger WHERE tgrelid = 'gray.tasks'::regclass AND tgname = 'set_repeat_changed_at')
        || '|' || has_column_privilege('gray_app', 'gray.task_events', 'rolled_forward', 'INSERT')
        || '|' || has_column_privilege('gray_app', 'gray.tasks', 'repeat_changed_at', 'UPDATE');"
  ```

  **Applied:** `15|f` and `true|1|true|false`: the trigger's function and
  the trigger are there, `gray_app` may write `rolled_forward` on insert,
  and may not write `repeat_changed_at`. Before it, the second query fails,
  since the column it names is not there yet.
- **After a release has served for a while** (optional): an event written
  since has `rolled_forward` set, `t` for a roll and `f` for anything a
  person did; `null` only for those from before, or from the release
  before during the deploy:

  ```sh
  owner_psql <env> -c "SELECT kind, rolled_forward, count(*) FROM gray.task_events
    WHERE occurred_at > now() - interval '1 day' GROUP BY 1, 2 ORDER BY 1, 2;"
  ```

## Backups: where they are, and proving one restores

Production is backed up every night, at 06:00 UTC, by the CronJob
`gray-backup` in `gray-prod` (`k8s/prod/backup-cronjob.yaml`): a `pg_dump`
of the whole database as the owner, in pg_dump's custom format, put in a
private Cloud Storage bucket. The bucket is named once, in the CronJob's
`BUCKET`; the commands below read it from there. Each dump is named for
the moment it was taken and the migration the database was at, such as
`gray-prod-20261206T060002Z-v14.dump` (`-dirty` before `.dump` if that
migration was recorded dirty). The bucket keeps a dump for 90 days, when
its lifecycle rule deletes it; for its first 30 days its retention policy
keeps anyone, you included, from deleting it, and a deleted dump can be
recovered for 7 more days. The job's account may add a dump and nothing
else: it cannot list, read, replace or delete one. You read them as
yourself, the project's owner.

The backup is the second resort. Neon's own history keeps the last 6
hours of production, restorable to any moment in them; a dump is for a
mistake found later than that, or for the loss of the Neon project
itself. Neither covers what was written after it was taken.

The `owner_psql` helper is the one under "If something goes wrong", and
`secret_value` and `url_host` are under "Before you start". One more:

```sh
# The backup bucket's name, as the CronJob names it.
backup_bucket() {
  kubectl -n gray-prod get cronjob gray-backup \
    -o jsonpath='{.spec.jobTemplate.spec.template.spec.containers[?(@.name=="backup-upload")].env[?(@.name=="BUCKET")].value}'
}
```

### Before it first runs

The bucket, its rules and the job's permission to add to it are infra's
(`eswan18/ethans-services-infra` pull request 90). Merge it and run
`pulumi up` **before** the Gray pull request that adds the CronJob is
merged; otherwise every night's upload fails. That merge is what
deploys it: ArgoCD syncs `k8s/prod` from `main` as soon as it changes,
and `bif promote gray` moves only the server's image, which the backup
does not run. Then, once `kubectl -n gray-prod get cronjob gray-backup`
finds it, run the first backup by hand rather than wait for the night: it
is the first test of the upload, which nothing before production can
exercise (no other account and bucket are set up this way).

```sh
kubectl -n gray-prod create job --from=cronjob/gray-backup gray-backup-first
kubectl -n gray-prod wait --for=condition=complete job/gray-backup-first --timeout=10m
kubectl -n gray-prod logs job/gray-backup-first -c backup-dump
kubectl -n gray-prod logs job/gray-backup-first -c backup-upload
```

**Success:** the job completes, and the two logs end
`level=INFO msg="backup: dumped" object=gray-prod-<time>-v<version>.dump bytes=<n>`
and `level=INFO msg="backup: uploaded" object=gs://<bucket>/<object> bytes=<n>`.
Then `gcloud storage ls -l "gs://$(backup_bucket)/"` lists the dump, at
that size. Delete the job when you have read it:
`kubectl -n gray-prod delete job gray-backup-first`.

**If it fails,** the failing container's log ends
`level=ERROR msg="backup: dump failed"` or `msg="backup: upload failed"`,
with what came before it saying why. The job tries three times, so it
says it three times. The upload asks GKE's metadata server for a token as
the migrate account, then creates the object with one `PUT` to Cloud
Storage's XML API, only if no object of that name exists
(`x-goog-if-generation-match: 0`), with the dump's MD5; Cloud Storage's
answer is printed as it came:

- `403` with `AccessDenied` from `storage.googleapis.com`: the account
  may not create objects in the bucket. Infra's binding is not applied,
  or names another account or bucket.
- `404` with `NoSuchBucket`: no bucket of that name. Infra is not
  applied, or `BUCKET` in `k8s/prod/backup-cronjob.yaml` is not its name;
  correct it there, the one place it is named.
- An error from `169.254.169.254`, or "the metadata server gave no access
  token": Workload Identity does not map `gray-prod-migrate-ksa` to its
  Google account; infra's binding `[gray-prod/gray-prod-migrate-ksa]`,
  which the migrate Job also needs to read its secret.
- `412` with `PreconditionFailed`: an object of that name exists, which
  only happens when an upload that succeeded was sent again; the dump is
  there.
- `400` with `BadDigest`: the bytes that arrived were not the dump's;
  run it again.
- From the dump: "password authentication failed" or "could not
  translate host name" means the owner's address
  (`gray_prod_migrate_database_url`, step 4b), which the migrate Job uses
  too; "lock timeout" means a migration held a table for 30 seconds, and
  the next attempt runs it again.

Then delete the failed job, fix the cause, and run it again as above.

### Every night

bifrost shows the CronJob and its last runs on Gray's production card.
By hand:

```sh
kubectl -n gray-prod get cronjob gray-backup        # LAST SCHEDULE: about 06:00 UTC today
kubectl -n gray-prod get jobs --sort-by=.metadata.creationTimestamp
```

A failure prints one `level=ERROR` line from the failing container, which
infra's log alert on `gray-prod` sends you by email; a failed job shows on
bifrost too. The three most recent successful and failed jobs are kept,
with their logs (`kubectl -n gray-prod logs job/<name> -c backup-dump`,
and `-c backup-upload`). Read them as above, fix the cause, and run one by
hand:

```sh
kubectl -n gray-prod create job --from=cronjob/gray-backup "gray-backup-$(date -u +%Y%m%d%H%M)"
```

One missed night is no emergency: yesterday's dump is there, and Neon's
history covers the last 6 hours. The backup is the one periodic job that
touches the database (`k8s/CLAUDE.md`): it wakes production's compute
once a day, about 0.8 of the 100 CU-hours a month the free plan allows.
Never make it more frequent.

### The dumps

```sh
gcloud storage ls -l "gs://$(backup_bucket)/" | sort -k2 | tail -n 3   # the newest three
gcloud storage cp "gs://$(backup_bucket)/<object>" "$TMPDIR/gray.dump"
chmod 600 "$TMPDIR/gray.dump"
pg_restore --list "$TMPDIR/gray.dump" | grep -c 'TABLE DATA'
```

A dump holds every user's data: keep the copy in `$TMPDIR`, nowhere that
syncs, and delete it when you are done. The count is the number of tables:
10 today, the nine of `gray` and `public.schema_migrations`.

### Proving a dump restores

Do this once after the first backup, and then once a quarter: a backup
never restored is not a backup. It takes about 20 minutes and changes
nothing in production. Do not use Gray from step 1 until step 5 is done:
step 5 compares the restored copy with production as it is then.

You need two SQL files from this section; save each block below as the
file its first line names, in a directory of your own:

```sql
-- after-restore.sql: as the owner, on a database pg_restore --no-owner has just filled.
-- The views go back to gray_views, which the restore cannot do: a role that is not a
-- superuser may give a view to gray_views only while gray_views may create in the view's
-- schema, which the migrations allow only for that moment. And PUBLIC loses TEMPORARY,
-- a privilege of the database itself, which is not among its contents.
BEGIN;
GRANT CREATE ON SCHEMA gray, api TO gray_views;
DO $$
DECLARE
    v regclass;
BEGIN
    FOR v IN SELECT c.oid::regclass FROM pg_class c
             WHERE c.relkind = 'v' AND c.relnamespace IN ('gray'::regnamespace, 'api'::regnamespace)
    LOOP
        EXECUTE format('ALTER VIEW %s OWNER TO gray_views', v);
    END LOOP;
END
$$;
REVOKE CREATE ON SCHEMA gray, api FROM gray_views;
DO $$
BEGIN
    EXECUTE format('REVOKE TEMPORARY ON DATABASE %I FROM PUBLIC', current_database());
END
$$;
COMMIT;
```

```sql
-- check.sql: run on the restored database and on production; the two must print the same.
SELECT 'settings', set_config('search_path', 'pg_catalog', false) || ' ' || set_config('TimeZone', 'UTC', false)
       || ' ' || set_config('DateStyle', 'ISO, MDY', false);
SELECT 'migration', version || ' dirty=' || dirty FROM public.schema_migrations;
SELECT 'PUBLIC may create temporary objects', has_database_privilege('public', current_database(), 'TEMPORARY')::text;
SELECT 'rows ' || c.oid::regclass,
       (xpath('/row/r/text()', query_to_xml(format(
           'SELECT count(*) || '' '' || md5(coalesce(string_agg(t::text, chr(10) ORDER BY t::text), '''')) AS r FROM %s t',
           c.oid::regclass), false, true, '')))[1]::text
  FROM pg_class c
 WHERE c.relkind IN ('r', 'p') AND c.relnamespace IN ('gray'::regnamespace, 'public'::regnamespace)
 ORDER BY 1;
SELECT 'schema ' || n.nspname, pg_get_userbyid(n.nspowner) || ' ' || coalesce(n.nspacl::text, '')
  FROM pg_namespace n WHERE n.nspname IN ('gray', 'api') ORDER BY 1;
SELECT 'relation ' || c.oid::regclass || ' ' || c.relkind::text,
       pg_get_userbyid(c.relowner) || ' ' || coalesce(c.relacl::text, '') || ' '
       || coalesce(array_to_string(c.reloptions, ','), '') || ' rls=' || c.relrowsecurity || ' forced=' || c.relforcerowsecurity
  FROM pg_class c WHERE c.relnamespace IN ('gray'::regnamespace, 'api'::regnamespace) ORDER BY 1;
SELECT 'column ' || a.attrelid::regclass || '.' || a.attname, a.attacl::text
  FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
 WHERE c.relnamespace IN ('gray'::regnamespace, 'api'::regnamespace) AND a.attacl IS NOT NULL ORDER BY 1;
SELECT 'policy ' || p.polrelid::regclass || ' ' || p.polname,
       p.polcmd::text || ' ' || p.polpermissive || ' ' || p.polroles::regrole[]::text || ' '
       || md5(coalesce(pg_get_expr(p.polqual, p.polrelid), '') || '|' || coalesce(pg_get_expr(p.polwithcheck, p.polrelid), ''))
  FROM pg_policy p JOIN pg_class c ON c.oid = p.polrelid
 WHERE c.relnamespace IN ('gray'::regnamespace, 'api'::regnamespace) ORDER BY 1;
SELECT 'view ' || c.oid::regclass, md5(pg_get_viewdef(c.oid))
  FROM pg_class c WHERE c.relkind = 'v' AND c.relnamespace IN ('gray'::regnamespace, 'api'::regnamespace) ORDER BY 1;
SELECT 'function ' || p.oid::regprocedure,
       pg_get_userbyid(p.proowner) || ' definer=' || p.prosecdef || ' ' || coalesce(p.proconfig::text, '') || ' '
       || coalesce(p.proacl::text, '') || ' ' || md5(pg_get_functiondef(p.oid))
  FROM pg_proc p WHERE p.pronamespace IN ('gray'::regnamespace, 'api'::regnamespace) ORDER BY 1;
SELECT 'trigger ' || t.tgrelid::regclass || ' ' || t.tgname, t.tgenabled::text || ' ' || md5(pg_get_triggerdef(t.oid))
  FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid
 WHERE NOT t.tgisinternal AND c.relnamespace IN ('gray'::regnamespace, 'api'::regnamespace) ORDER BY 1;
SELECT 'constraint ' || r.conrelid::regclass || ' ' || r.conname, md5(pg_get_constraintdef(r.oid))
  FROM pg_constraint r WHERE r.connamespace IN ('gray'::regnamespace, 'api'::regnamespace) ORDER BY 1;
SELECT 'index ' || i.indexrelid::regclass, md5(pg_get_indexdef(i.indexrelid))
  FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
 WHERE c.relnamespace IN ('gray'::regnamespace, 'api'::regnamespace) ORDER BY 1;
SELECT 'default privileges ' || pg_get_userbyid(d.defaclrole) || ' ' || d.defaclnamespace::regnamespace::text
       || ' ' || d.defaclobjtype::text, d.defaclacl::text
  FROM pg_default_acl d ORDER BY 1;
SELECT 'extension ' || extname, extversion FROM pg_extension ORDER BY 1;
```

`check.sql` prints, for every table of `gray` and `public`, its count of
rows and a checksum of all of them; and the migration version; whether
`PUBLIC` may create temporary objects; and the owner, grants, options and
row security (`rls=true forced=true` on every table) of everything in
`gray` and `api`, the views' owner `gray_views` and `security_barrier`
among them, with every policy, column grant, function, trigger,
constraint and index.

1. **A fresh dump.**

   ```sh
   job="gray-backup-check-$(date -u +%Y%m%d)"
   kubectl -n gray-prod create job --from=cronjob/gray-backup "$job"
   kubectl -n gray-prod wait --for=condition=complete "job/$job" --timeout=10m
   kubectl -n gray-prod logs "job/$job" -c backup-upload    # level=INFO msg="backup: uploaded" object=gs://…
   ```

   Fetch the object it names, as under "The dumps", to `$TMPDIR/gray.dump`.
2. **An empty database to restore into.** A scratch branch of
   production: Neon's free plan allows 10 branches in the project,
   `production` included, and `staging`, each open preview, each
   `before-…` restore point and each `_old_` branch count too, so count
   them first (**Branches**). It costs nothing within that. **Branches →
   New branch**, name `restore-check-<date>`, parent `production`, current
   data. A branch copies production's roles (`gray_app`, `gray_views`,
   `gray_filter`, and the owner's right to `SET ROLE gray_views`), which
   the dump names but does not hold. Then **Connect** → branch
   `restore-check-<date>`, database `<gray-db>`, role `neondb_owner`,
   pooling off → copy:

   ```sh
   IFS= read -rs BRANCH_URL; pbcopy < /dev/null
   psql "$BRANCH_URL" -X -v ON_ERROR_STOP=1 -c \
     "CREATE DATABASE restore_check LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8' TEMPLATE template0;"
   ```

   **Connect** again, database `restore_check`, the rest the same → copy:
   `IFS= read -rs RESTORE_URL; pbcopy < /dev/null`.

   *Or, without a branch,* a local Postgres 18, with the roles made as the
   migrations make them, by migrating a throwaway database as a role named
   `neondb_owner` (the dump names it as the owner). Build `gray-server` as
   step 4d does, but from the commit production runs (its image's tag,
   `kubectl -n gray-prod get deploy gray -o
   jsonpath='{.spec.template.spec.containers[0].image}'`), since step 5's
   check expects that commit's migration:

   ```sh
   pw=$(openssl rand -hex 16); app_pw=$(openssl rand -hex 16)
   docker run -d --rm --name gray-restore -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD="$(openssl rand -hex 16)" \
     postgres:18-alpine@sha256:0115267ab5a509022df9319c77be365cef335adb71556c75f60f5360ee247e71
   until docker exec gray-restore pg_isready -q -h 127.0.0.1; do sleep 1; done
   docker exec -i gray-restore psql -U postgres -X -q -v ON_ERROR_STOP=1 -v pw="$pw" <<'SQL'
   CREATE ROLE neondb_owner LOGIN CREATEROLE BYPASSRLS PASSWORD :'pw';
   CREATE DATABASE roles OWNER neondb_owner LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8' TEMPLATE template0;
   CREATE DATABASE restore_check OWNER neondb_owner LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8' TEMPLATE template0;
   SQL
   DATABASE_URL_FILE=<(printf 'postgresql://neondb_owner:%s@127.0.0.1:55432/roles?sslmode=disable' "$pw") \
     "$TMPDIR/gray-server" migrate
   docker exec -i gray-restore psql -U postgres -X -q -v ON_ERROR_STOP=1 -v pw="$app_pw" <<'SQL'
   ALTER ROLE gray_app LOGIN PASSWORD :'pw';
   SQL
   RESTORE_URL="postgresql://neondb_owner:$pw@127.0.0.1:55432/restore_check?sslmode=disable"
   ```

   If the restore in step 3 stops at a role or an extension only Neon
   has, use a branch instead.
3. **Restore**, everything but owners, then `after-restore.sql`:

   ```sh
   pg_restore --no-owner --exit-on-error --single-transaction --dbname="$RESTORE_URL" "$TMPDIR/gray.dump"
   psql "$RESTORE_URL" -X -q -v ON_ERROR_STOP=1 -f after-restore.sql
   ```

   Both print nothing. Without `--no-owner` the restore stops at
   `ALTER VIEW gray.tasks_computed OWNER TO gray_views` with "permission
   denied for schema gray": only a superuser could restore the views'
   owner that way. Everything else is the owner's, which restores it.
   Leave out `--create`: the dump holds the database's own definition and
   privileges too, for a restore that makes the database itself, but this
   one restores into the database you made.
4. **The same as production:**

   ```sh
   diff <(owner_psql prod -At -v ON_ERROR_STOP=1 -f check.sql) \
        <(psql "$RESTORE_URL" -X -At -v ON_ERROR_STOP=1 -f check.sql) && echo IDENTICAL
   ```

   **Success:** `IDENTICAL`. `owner_psql prod` only reads, and wakes
   production for a few minutes. A difference only in some `rows` lines
   means production changed after step 1: start again from step 1. Any
   other difference is a fault in the backup or this procedure; keep the
   branch and look.
5. **The server's own check.** The server refuses to start against a
   database its schema safety check finds unsafe, and lists every
   problem; started against the restored copy as `gray_app`, it must
   start. Use a `gray-server` built from the commit production runs, as
   the local alternative in step 2 says. On a branch, `gray_app`'s
   password is production's, which production's application address
   holds:

   ```sh
   restore_host=$(printf '%s' "$RESTORE_URL" | url_host)
   DATABASE_URL="$(secret_value gray_prod_database_url | sed -E "s#@[^/]+/[^?]*#@${restore_host}/restore_check#")" \
     HOST=127.0.0.1 PORT=3999 APP_BASE_URL=http://127.0.0.1:3999 \
     IDP_BASE_URL=http://127.0.0.1:9 IDP_PUBLIC_URL=http://127.0.0.1:9 IDP_AUDIENCE=http://127.0.0.1:3999 \
     "$TMPDIR/gray-server" serve
   ```

   (Locally, `DATABASE_URL="postgresql://gray_app:$app_pw@127.0.0.1:55432/restore_check?sslmode=disable"`.)
   **Success:** a line `"msg":"listening"`; press Ctrl-C twice. A refusal
   (`refusing to start: schemacheck: …`) names each problem by its rule:
   `view:` for a view that is not `gray_views`'s (`after-restore.sql`
   did not run), `migration:` for a version other than the binary's
   (a `gray-server` from another commit), and so on.
6. **Clean up.** **Branches → `restore-check-<date>` → Delete** (or
   `docker rm -f gray-restore`), then
   `unset BRANCH_URL RESTORE_URL pw app_pw`, `rm "$TMPDIR/gray.dump"` and
   `kubectl -n gray-prod delete job "$job"`. The branch's compute ran for
   a few minutes: a few hundredths of a CU-hour.

### Restoring for real

First choose the resort:

1. **Within the last 6 hours:** Neon's instant restore of `production`
   to a moment before the mistake (**Branches → production → Restore**).
   It is exact to the millisecond, but whole: everything written after
   that moment is lost, so first note what was. It keeps the state it
   replaced as a branch `production_old_<time>`, which needs one of the
   10 branch slots; delete it once you are sure.
2. **Older than that, or the Neon project lost:** the newest dump from
   before the mistake. Everything written after it was taken is lost.

Restoring a dump to production, by hand:

1. **Stop the server writing.** Turn off ArgoCD's automated sync for
   `gray-prod`, which would otherwise undo the next command, then stop the
   server:

   ```sh
   kubectl -n argocd patch application gray-prod --type merge -p '{"spec":{"syncPolicy":{"automated":null}}}'
   kubectl -n gray-prod scale deploy/gray --replicas=0
   ```

2. **Restore into a new database beside the broken one,** on
   production's branch, exactly as steps 2 and 3 of "Proving a dump
   restores", with `production` in place of the scratch branch and
   `gray_restored` in place of `restore_check`; then check it with
   `check.sql`, whose `rows` lines are what the dump held. Its `migration`
   line must be no later than the version production's image expects; the
   migrate Job brings an earlier one forward in step 4.
3. **Swap the names,** as the owner, each from the other database, since
   a session cannot rename the database it is connected to, with nothing
   else connected to either (`<owner address of X>` is the owner's
   address, pooling off, with database `X`):

   ```sh
   psql "<owner address of gray_restored>" -X -v ON_ERROR_STOP=1 -c 'ALTER DATABASE <gray-db> RENAME TO <gray-db>_broken;'
   psql "<owner address of <gray-db>_broken>" -X -v ON_ERROR_STOP=1 -c 'ALTER DATABASE gray_restored RENAME TO <gray-db>;'
   ```

   Production's addresses name `<gray-db>`, which is now the restored
   copy.
4. **Start again.** Put the automated sync back (a patch, never `kubectl
   apply` of `k8s/argocd/applications.yaml`, whose seed image would
   replace production's):

   ```sh
   kubectl -n argocd patch application gray-prod --type merge \
     -p '{"spec":{"syncPolicy":{"automated":{"prune":true,"selfHeal":true}}}}'
   ```

   ArgoCD then syncs `gray-prod`: the migrate Job brings the database to
   the image's migration, the Deployment returns to one replica, and the
   server starts only if its schema safety check passes. Keep
   `<gray-db>_broken` until you are sure, then drop it.

If the Neon project itself is gone, no branch has the roles. Make a new
project as step 4a does, store its owner's address (4b), and check its
collation (4c). Make the three roles by migrating a throwaway database
in it (4d, with that database in the address), then give `gray_app` its
login and password and store the application's address (4e). Restore
into the empty `<gray-db>` as step 3 of "Proving a dump restores" does,
check it, then make staging again and check previews (4f, 4g), and start
again as in step 4.

None of this has been done for real. The quarterly proof rehearses the
restore and its checks; the swap and a new project are not rehearsed.
