---
name: import-existing-project
description: Generate Terraform configuration for an existing Ory Network project. Inventories the project via the Ory Console and Admin APIs, builds terraform import blocks with the correct per-resource import IDs, generates configuration with terraform plan -generate-config-out, and refines it until terraform plan converges to no changes. Use when adopting Terraform for an Ory Network project that was configured through the Console UI, CLI, or API, or when asked to reverse-engineer .tf files from a live project.
---

# Import an existing Ory Network project into Terraform

Onboard a live Ory Network project into Terraform so that `terraform plan`
reports no changes. Terraform's built-in `import` blocks and
`terraform plan -generate-config-out` do the mechanical part; this skill fills
in the Ory-specific knowledge: where each resource is discovered, how each
import ID is built, which attributes to prune from generated config, and which
secrets can never be read back.

**Safety first:** every step below is read-only against Ory until the final
`terraform apply`, and that apply only records imports (`0 to add, 0 to change,
0 to destroy`). Never run `terraform destroy` in the working directory — the
imported resources are real. To undo a mistaken import, use
`terraform state rm <address>`; it removes the resource from state without
touching the live project.

## Prerequisites

- Terraform >= 1.5 (`import` blocks and `-generate-config-out`).
- `curl` and `jq` (used by the inventory script).
- A **workspace API key** (`ory_wak_...`, create under Workspace Settings > API
  keys) and, to cover OAuth2 clients / JWKS / trusted issuers, a **project API
  key** (`ory_pat_...`).
- The project UUID. List a workspace's projects with the workspace API key:

  ```bash
  curl -sH "Authorization: Bearer $ORY_WORKSPACE_API_KEY" \
    "${ORY_CONSOLE_API_URL:-https://api.console.ory.com}/workspaces/$ORY_WORKSPACE_ID/projects" \
    | jq -r '.projects[] | "\(.id)  \(.slug)  \(.name)"'
  ```

  Use this workspace-scoped endpoint, not `GET /projects` (that path needs a
  browser session token and returns 403 for an API key). The `ory list
  projects` CLI also works, but only against Ory's **production** console with
  an interactive `ory auth` session — it ignores `ORY_CONSOLE_API_URL`, so it
  cannot reach other environments, and it rejects `--workspace` when
  `ORY_WORKSPACE_API_KEY` is set. The curl call above is environment-agnostic.

Export the credentials as environment variables; the provider and the
inventory script both read them:

```bash
export ORY_WORKSPACE_API_KEY=ory_wak_...
export ORY_PROJECT_API_KEY=ory_pat_...     # optional but recommended
export ORY_PROJECT_ID=<project-uuid>
export ORY_PROJECT_SLUG=<project-slug>
```

Non-default environments (e.g. staging) also need endpoint overrides, both for
the script and the provider block: `ORY_CONSOLE_API_URL` (default
`https://api.console.ory.com`) and `ORY_PROJECT_API_URL` (a printf template,
default `https://%s.projects.oryapis.com`).

## Workflow

### 1. Inventory the project and build import blocks

Run the bundled script from an empty working directory:

```bash
<path-to-skill>/scripts/generate-imports.sh > imports.tf
```

It dumps the project revision (`GET /projects/{id}`), walks every list
endpoint, and emits one `import` block per importable resource with the
correct ID format (see the reference table below). Data-plane objects
(identities, relationship tuples) and unrecoverable ones (project API key
values) come out as explanatory comments instead of import blocks.

Review `imports.tf` and delete blocks for resources you do not want Terraform
to manage. Everything Terraform imports it will also plan to change or destroy
later, so import deliberately.

### 2. Scaffold the working directory

```hcl
# versions.tf
terraform {
  required_providers {
    ory = { source = "ory/ory" }
  }
}

# provider.tf — keys come from the ORY_* environment variables
provider "ory" {
  project_id   = "<project-uuid>"
  project_slug = "<project-slug>"
}
```

Setting `project_id`/`project_slug` on the provider matters: several import IDs
(social/SAML providers, email templates, single-segment forms) resolve the
project from provider configuration.

### 3. Generate configuration

```bash
terraform init
terraform plan -generate-config-out=generated.tf
```

Expect the "Config generation is experimental" warning; that is fine. If a
resource fails to generate (e.g. conflicting or unknown attributes), remove its
import block, note it, and hand-write that resource later.

### 4. Refine the generated config

`generated.tf` is a starting point, not the final code. Apply these rules:

- **Drop `null` attributes and empty strings/lists** — they are noise and some
  (write-only arguments) are invalid to set explicitly.
- **Drop computed/read-only attributes** the API owns (`id`, timestamps,
  revision IDs, `state`, verification statuses). If Terraform errors with
  "Invalid or unknown key" or "value must be configured only by the provider",
  delete that attribute. Exception: keep `state` on `ory_scim_client`. There
  it is a configurable `enabled`/`disabled` switch that defaults to
  `enabled`, so dropping it re-enables a disabled client on the first apply.
- **Re-supply secrets.** The API never returns SMTP connection URIs, social
  provider client secrets, SCIM client secrets, event stream HTTPS secrets, or
  OAuth2 client secrets (values come back masked or absent). Wire them to `variable` blocks marked `sensitive`, or use the
  write-only variants (`client_secret_wo`, `smtp_connection_uri_wo`, ...) with
  `*_wo_version` to keep them out of state entirely.
  `courier_http_request_config_auth_basic_auth_password`,
  `courier_http_request_config_auth_api_key_value`, and
  `oidc_subject_identifiers_pairwise_salt` behave the same way but have
  **no** `_wo` variant, so they must come from a `sensitive` variable.
  `smtp_connection_uri_wo` is the only write-only argument on
  `ory_project_config`.
- **`ory_project_config` generates only the attributes named in its import
  ID.** The provider refreshes only attributes already tracked in state (so
  unmanaged settings never drift), and a bare `{project_id}` import tracks
  nothing, which makes `-generate-config-out` emit an all-null block. The
  script therefore emits the `{project_id}:attr,attr` form: the provider reads
  each named attribute from the live project during import, so the generated
  block carries their current values and the first plan reports only the
  import. The default list covers the readable settings the Console surfaces
  (CORS, session, sign-in methods, flow URLs and lifespans, OAuth2 TTLs and
  URLs), filtered to the keys the project actually reports. Set
  `ORY_PROJECT_CONFIG_FIELDS=attr,attr` before running the script to choose
  the list yourself; readable strings, booleans, integers, lists of strings,
  maps of strings, and the hook toggles
  (`selfservice_flows_*_hook_*`) are all accepted. The limits:
  - An attribute the project does not report fails the whole import with
    `Project Config Import Field Unavailable`. The API omits keys that hold
    their default, so drop that attribute from the list and set it by hand if
    you want to own it.
  - Secrets, nested objects (`courier_channels`,
    `session_tokenizer_templates`, `session_whoami_rules`,
    `courier_http_request_config`, `oauth2_token_hook_auth`),
    `allowed_return_urls` (the server appends its
    own entries) and `courier_http_request_config_body` are rejected. Copy
    those from the revision dump as described below.
  - Keep `cors_enabled` in the list. It is the one attribute with a schema
    default (`false`); leaving it out of both the import and the config
    makes the first apply disable public CORS on a project that has it
    enabled. The provider warns about this on import.

  For attributes outside the list, add them to the block and copy current
  values from the revision dump (`GET /projects/{id}` under
  `.services.identity.config`, `.services.oauth2.config`,
  `.services.permission.config`, and `.services.account_experience.config`).
  The first plan shows those attributes as additions (`+`) even when the values
  match the server, and the first apply just records them in state because the
  PATCH is idempotent.

  Five attributes do not sit where the dump suggests, so copying by name fails:

  | Attribute | Where the dump holds it |
  |---|---|
  | `enable_ax_v2` | `.services.account_experience.config.enabled` |
  | `disable_account_experience_welcome_screen` | no service config at all; only `GET /normalized/projects/{id}` |
  | `selfservice_methods_code_config_max_submissions` | reported under `...code.config.max_submissions`, written to `...code.max_submissions` |
  | `oidc_subject_identifiers_pairwise_salt` | a redacted secret; write-only in the provider, so re-supply it from your secret store |
  | `courier_http_request_config_body` | a `https://storage.googleapis.com/.../<sha512>.jsonnet` URL, never the payload |

  Do **not** copy the `courier_http_request_config_body` URL into config. The
  API rejects a storage URL it did not mint. Set `base64://${base64encode(...)}`
  with the Jsonnet payload instead; the provider resolves the URL back to it by
  comparing the SHA-512 in the URL with the value in state.
- **Replace literal IDs with references** where resources relate, e.g.
  `project_id = ory_project.main.id` instead of the hardcoded UUID.
- **Split into files** (`project.tf`, `oauth2.tf`, `social.tf`, ...) once the
  plan converges.

### 5. Converge

```bash
terraform plan
```

Five `ory_project_config` attributes never converge if you set them empty,
because the server substitutes its own default or refuses to clear the key. If
the dump shows one of these as empty or absent, omit the attribute rather than
writing an empty value, otherwise this step cannot finish:
`account_experience_enabled_locales`,
`selfservice_methods_passkey_config_rp_origins`, `webauthn_rp_origins`,
`selfservice_methods_totp_config_issuer`, and
`selfservice_methods_captcha_config_allowed_domains`.

Iterate on the config until the plan reports **only imports**:
`Plan: N to import, 0 to add, 0 to change, 0 to destroy.` Then:

```bash
terraform apply   # records the imports in state; changes nothing remotely
terraform plan    # must now report: No changes.
```

If the second plan still shows diffs, fix the config (not the project) and
re-plan. Typical causes are listed under Troubleshooting.

### 6. Aftercare

- Keep the `import` blocks in the repo (they are idempotent and document
  provenance) or delete them after the apply — either works.
- Add state hygiene: the state now contains project config and possibly
  private JWKS keys; store it in an encrypted backend, not in git.
- Commit the refined `.tf` files; secrets stay in variables / `*_wo` arguments.

## Resource reference

Console API = `https://api.console.ory.com` with the workspace API key.
Project API = `https://{slug}.projects.oryapis.com` with the project API key.

| Resource | Discover via | Import ID |
|---|---|---|
| `ory_workspace` | `.workspace_id` on the project payload (the script emits this one commented out) | `{workspace_id}` |
| `ory_project` | `GET /workspaces/{ws}/projects` (console) | `{project_id}` |
| `ory_project_config` | `GET /projects/{id}` (console) | `{project_id}:attr_a,attr_b` reads the named attributes during import (the script emits this form); a bare `{project_id}` imports nothing but the ID |
| `ory_custom_domain` | `GET /projects/{id}/cname` (console) | `{project_id}/{domain_id}` |
| `ory_event_stream` | `GET /projects/{id}/eventstreams` (console) | `{project_id}/{stream_id}` |
| `ory_organization` | `GET /projects/{id}/organizations` (console) | `{project_id}/{org_id}` |
| `ory_project_api_key` | `GET /projects/{id}/tokens` (console) | `{project_id}/{key_id}` — value unrecoverable |
| `ory_project_member` | `GET /projects/{id}/members` (console, Console user token only): `source == "project"` with role `developer` or `viewer`, plus pending and accepted invites from `GET /projects/{id}/invites` | `{project_id}/{email}` |
| `ory_workspace_member` | `GET /workspaces/{ws}/members` plus pending invites from `GET /workspaces/{ws}/invites` (console, Console user token only; the script emits these commented out) | `{workspace_id}/{email}` |
| `ory_social_provider` | revision: `.services.identity.config.selfservice.methods.oidc.config.providers[]` | `{provider_id}` (e.g. `google`) |
| `ory_saml_provider` | revision: `...methods.saml.config.providers[]` | `{provider_id}` |
| `ory_scim_client` | `GET /normalized/projects/{id}` (console): `.current_revision.scim_clients[]` | `{project_id}/{client_id}`, secret unrecoverable |
| `ory_action` | revision: `...selfservice.flows.<flow>.<timing>...hooks[]` where `hook == "web_hook"` | after: `{project_id}:{flow}:after:{auth_method}:{METHOD}:{url}`; before: `{project_id}:{flow}:before:{METHOD}:{url}`; submit, login only: `{project_id}:login:submit:{METHOD}:{url}`; failure, login only: `{project_id}:login:failure:{METHOD}:{url}` |
| `ory_rules_hook` | revision: `...selfservice.flows.<flow>.<timing>...hooks[]` where `hook == "rules"`, at most one per hook list | after on login, registration and settings: `{project_id}:{flow}:after:{auth_method}`; every other position: `{project_id}:{flow}:{timing}` |
| `ory_email_template` | revision: `...courier.templates.<base>.<valid\|invalid>.email` with non-empty `subject` or `body.html` / `body.plaintext` | `{base}_{valid\|invalid}` (e.g. `recovery_code_valid`) |
| `ory_account_experience_translation` | revision: `.services.account_experience.config.translations`, one key per locale with custom text | `{project_id}/{locale}`; the import downloads the stored messages |
| `ory_oauth2_client` | `GET /admin/clients` (project) | `{client_id}` |
| `ory_oidc_dynamic_client` | same list; `GET /admin/clients` carries no field that distinguishes a DCR client, so pick them out yourself | `{client_id}` (identical to `ory_oauth2_client`, so switching resource type is a one-word edit) |
| `ory_json_web_key_set` | `GET /admin/keys/{set}` (project); no list-all endpoint, set IDs must be known | `{project_id}/{set_id}` |
| `ory_trusted_oauth2_jwt_grant_issuer` | `GET /admin/trust/grants/jwt-bearer/issuers` (project) | `{grant_id}` |
| `ory_identity` | `GET /admin/identities` (project) | `{identity_id}` |
| `ory_relationship` | revision: `.services.permission.config.namespaces[]` + `GET /relation-tuples?namespace=` (project) | `namespace:object#relation@subject_id`, or a subject set `namespace:object#relation@subject_ns:subject_obj#subject_rel` |
| `ory_identity_schema` | revision: `...identity.schemas[]`, plus `GET /identity-schemas` (console) for workspace-scoped schemas the revision omits | **not importable** (immutable by design) |

Single-segment forms (`{domain_id}`, `{org_id}`, `{key_id}`, `{stream_id}`,
`{set_id}`, `{locale}`) also work when the provider block sets `project_id`;
prefer the explicit `{project_id}/...` form in generated files.

## Caveats

- **Identity schemas cannot be imported.** They are immutable; leave existing
  schemas unmanaged and manage only newly created schemas. Read a single schema
  with the `ory_identity_schema` data source, or list every schema the project
  can see with `ory_identity_schemas`. The project revision lists only schemas
  explicitly added to the project, so the plural data source and the console
  `GET /identity-schemas` endpoint see workspace-scoped schemas the revision
  omits.
- **Secrets never round-trip.** SMTP connection URI, pairwise subject
  identifier salt, social/SAML client secrets, SCIM client secrets, event
  stream HTTPS secrets, OAuth2 client secrets, tokenizer template keys:
  re-supply via variables or write-only `*_wo` arguments. Until you do, some of
  these show a perpetual diff or import as empty.
- **An HTTPS `ory_event_stream` generates with `https_endpoint = null`.** The
  endpoint is sensitive because it can carry Basic credentials, and config
  generation writes every sensitive value as null. The plan then fails
  validation until `https_endpoint` is set. Fill in the real endpoint. When
  `https_auth_type` is `api_key` or `bearer`, also fill in `https_auth_secret`.
  The first apply sends both, in place.
- **`ory_scim_client` imports with an empty secret and a stored mapper URL.**
  The API redacts `authorization_header_secret` in every response, and it
  rewrites `mapper_url` into a content-addressed object-storage URL. Set both
  in config after the import: the first apply uploads the mapper and rotates
  the secret to the configured value, in place. Also import the matching
  `ory_organization` and reference it as
  `organization_id = ory_organization.<name>.id`, because deleting an
  organization deletes its SCIM clients server-side.
- **Members need a Console user token.** The member and invite routes answer a
  workspace API key with HTTP 401, so the script skips members unless
  `ORY_WORKSPACE_API_KEY` holds the access token from `ory auth`. A project
  owner, and a person whose only project role comes from the workspace, cannot
  be imported as `ory_project_member`. Remove the import block of the person
  whose token runs Terraform: the API refuses to remove the signed-in user.
- **`ory_project_api_key` values** exist only at creation time. Importing one
  yields a resource whose `value` is null; rotating it through Terraform means
  destroy + create (a brand-new key).
- **`ory_trusted_oauth2_jwt_grant_issuer.jwk` forces a one-time replace on
  import.** The public-key `jwk` is required, forces replacement when changed,
  and is never returned by the read endpoint, so import leaves it empty. Supply
  the issuer's original public JWK in config; the first apply then destroys and
  re-creates the trust once to store it (a functional no-op re-registration —
  the issuer/subject/scope are unchanged). Plans after that first apply are
  clean. If a transient re-registration is unacceptable, leave the issuer
  unmanaged.
- **Default `hydra.*` JWKS sets** (`hydra.openid.id-token`,
  `hydra.jwt.access-token`) are system-managed — do not import them. Importing
  a JWKS that holds private keys puts private key material into state.
- **An uploaded JWKS set generates with `key_id`, `algorithm`, and `use`.**
  Ory cannot tell a set uploaded with `ory import jwk` from a generated one, so
  the import reads these attributes from the first key. To keep managing the
  uploaded keys, replace the three attributes with `jwks = file("...")` that
  holds the same JWKS document. The first apply uploads the document in place
  and does not replace the set.
- **Identities and relationship tuples are data, not configuration.** Import
  only the handful that are genuinely config-like (service accounts, seed
  tuples).
- **`ory_social_provider.auto_link`** is write-only in the API; an import will
  not populate it. Re-add it to config manually where used (enterprise
  feature).
- **B2B SSO providers come back as `ory_social_provider` with an
  `organization_id`.** An OIDC provider scoped to an organization lives in the
  same `...methods.oidc.config.providers[]` array as a plain social provider, so
  the inventory finds both. Import the matching `ory_organization` as well and
  replace the generated literal UUID with a reference
  (`organization_id = ory_organization.<name>.id`) so Terraform orders the
  create and the destroy correctly. Dropping the attribute clears the link and
  leaves the organization with no SSO provider (issue #339).
- **Organizations require a B2B plan; event streams require an enterprise
  plan.** On other plans those endpoints return empty lists or
  `feature_not_available` errors — skip the resources.
- **A flat `after` hooks array is only importable on some flows.** The
  auth-method placeholder (`_`, `none`, or empty) in an `after` import ID is
  **not** ignored. The provider resolves it to the default `password`. That is
  harmless only for flows whose hooks are not scoped by auth method, which means
  recovery and verification. For `login`, `registration`, and `settings` the
  provider always reads
  `.../flows/<flow>/after/<auth_method>/hooks`, so a webhook sitting in the flat
  `.../after/hooks` array on one of those flows cannot be imported at all. Move
  it under an auth method in the Console first. The inventory script reports
  these instead of emitting a doomed import block.
- **`ory_project.environment` must be set explicitly.** It is `Optional` and
  `Computed` with a static default of `prod`, and it no longer forces
  replacement, so it is changed **in place**. On a `stage` or `dev` project,
  leaving it out of config plans `~ environment = "dev" -> "prod"` and the first
  apply really promotes the project's tier, consuming a production slot in the
  workspace subscription. Copy the imported project's actual environment into
  config before the first apply. `home_region` still forces replacement, so
  that one fails loudly instead.
- **`cors_enabled` has a static schema default** (`false`). The script keeps
  it in the import field list so its live value lands in state and config. If
  you import `ory_project_config` with a bare project ID or a list that omits
  it, the attribute is null after import, the default materializes on the next
  plan, and applying that plan disables public CORS on a project that has it
  enabled. The provider warns about this on import; set the attribute to the
  project's current value before the first apply.
- **`ory_action` and `ory_project_config` share two hook arrays.** The
  `selfservice_flows_login_after_<method>_hook_require_verified_address`
  attributes for the password, oidc, passkey and webauthn methods, and the three
  `selfservice_flows_settings_after_profile_hook_*` attributes write into the
  same `login.after.<method>.hooks` and `settings.after.profile.hooks` arrays
  that `ory_action` read-modify-writes. The inventory script only reports
  `hook == "web_hook"` entries, so the non-webhook hooks those attributes
  control are invisible to it. Add them to `ORY_PROJECT_CONFIG_FIELDS` (they
  import as `true` when the hook is present and `false` when it is absent) or
  set them on `ory_project_config` by hand if the Console has them enabled,
  otherwise they stay unmanaged and an `ory_action` delete on the same array
  can drop them.
- **`ory_social_provider` blanks provider keys its schema does not model.**
  Create and Update replace the whole provider object, so any key Ory stores
  that the provider version does not know about is dropped on the next apply.
  Use a current provider release before importing social providers, and check
  the revision dump for keys that do not appear in the resource schema.

## Troubleshooting

- **`project_id forces replacement` after import** — the `project_id` in the
  resource/provider differs from the imported one. Align them; nothing needs
  to be recreated.
- **Perpetual diff on a secret attribute** — the API returns the value masked
  (or not at all). Move it to the write-only `*_wo` variant or set the config
  value to match what you originally provisioned.
- **`403 feature_not_available`** — the attribute or resource is gated by a
  higher plan (e.g. `use_auto_link`, event streams). Remove it from config or
  have the feature enabled for the project.
- **Import of a `before`-timing action fails with `Invalid Import ID`** — the
  URL's own colons broke the import ID parser in provider versions before the
  fix for issue #280. Upgrade the provider; both documented before formats
  then work.
- **`Cannot import non-existent remote object`** — three causes, in order of
  likelihood. First, the inventory went stale: the resource was deleted between
  running the script and the plan. Remove that import block, or re-run the
  script. Second, the project is **soft deleted**: `GET /projects/{id}` still
  answers HTTP 200 with `state = "deleted"`, so every request succeeds while
  nothing can be imported. The script now refuses to run against such a project.
  Third, for an `ory_action` on `login`, `registration`, or `settings`, the
  auth-method segment does not match where the hook actually lives. See the flat
  `after` hooks caveat above.
- **A resource silently disappears from state on a later plan** — the provider
  now removes a resource from state instead of erroring when the API reports it
  gone, for `ory_project`, `ory_project_config`, `ory_workspace`,
  `ory_organization`, `ory_scim_client`, `ory_oauth2_client`,
  `ory_oidc_dynamic_client`, and `ory_trusted_oauth2_jwt_grant_issuer`. After onboarding, deleting one of these
  in the Console makes the next plan propose a **create**, not an error. That is
  expected; re-apply to restore it, or remove it from config.
- **`429 Too Many Requests` during the converge apply** — a bulk import of many
  `ory_oauth2_client` or `ory_identity` resources can exceed the request budget.
  The provider retries a 429 with exponential backoff and jitter, 6 times by
  default. Raise `max_retries` on the provider block (maximum 20, or set
  `ORY_MAX_RETRIES`) for a very large project.
- **`value must be one of` on an `ory_action` auth method** — `profile` and
  `saml` are valid auth methods on some flows but were only added in later
  provider releases, and the accepted set is now per-flow: `login` has no
  `profile`, `registration` has no `profile`, `totp`, or `lookup_secret`, and
  `settings` has no `code`. Upgrade the provider. Writing an unsupported
  flow-and-method pair returns HTTP 200 and is silently discarded, so the
  provider warns at plan time instead of failing.
- **`value must be one of` on an `ory_action` timing of `failure`**: login
  failure hooks live at `selfservice.flows.login.failure.hooks`, and only
  provider releases that support `timing = "failure"` can import them. Upgrade
  the provider.
- **`value must be one of` on an `ory_action` timing of `submit`**: login
  submit hooks live at `selfservice.flows.login.submit.hooks`, and only
  provider releases that support `timing = "submit"` can import them. Upgrade
  the provider.
- **Generated attribute rejected on plan** — delete it; it is computed-only.
  `-generate-config-out` emits every attribute it saw in state, including ones
  that are not valid to configure.
- **`Missing Required Attribute` / `Missing Configuration for Required
  Attribute` on plan (config generation succeeded)** — the attribute is
  required but the API never returns it, so `-generate-config-out` left it
  null. This hits `ory_social_provider.client_secret` (per provider type),
  `ory_trusted_oauth2_jwt_grant_issuer.jwk`, and similar. Supply the value in
  config (a `variable`, a `*_wo` argument, or the literal you originally
  provisioned). See the `jwk` caveat above for the one-time replace it causes.
