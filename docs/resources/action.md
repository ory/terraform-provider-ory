---
page_title: "ory_action Resource - ory"
subcategory: ""
description: |-
  Manages an Ory Action (webhook) for identity flows.
---

# ory_action (Resource)

Manages an Ory Action (webhook) for identity flows.

Actions allow you to trigger webhooks at specific points in identity flows (login, registration, recovery, settings, verification).

To block a flow or require a second factor at login without hosting a webhook, use [`ory_rules_hook`](rules_hook).

-> **Plan:** Available on all Ory Network plans.

## Example Usage

```terraform
# Post-registration webhook
resource "ory_action" "welcome_email" {
  flow        = "registration"
  timing      = "after"
  auth_method = "password"
  url         = "https://api.example.com/webhooks/welcome"
  method      = "POST"
  body        = <<-JSONNET
    function(ctx) {
      email: ctx.identity.traits.email,
      name: ctx.identity.traits.name,
      created_at: ctx.identity.created_at
    }
  JSONNET
}

# Pre-login validation
resource "ory_action" "validate_login" {
  flow          = "login"
  timing        = "before"
  url           = "https://api.example.com/webhooks/validate"
  method        = "POST"
  can_interrupt = true # Allow webhook to block login
}

# Post-login webhook for SAML single sign-on (SSO) logins
resource "ory_action" "after_login_saml" {
  flow        = "login"
  timing      = "after"
  auth_method = "saml"
  url         = "https://api.example.com/webhooks/after-login-saml"
  method      = "POST"
}

# Login submit webhook: runs on every login submission, before Ory checks the
# credentials. With can_interrupt = true, the endpoint can block the attempt by
# answering 400 or 403 with a messages body. Submit hooks exist only on the
# login flow and run for every authentication method.
resource "ory_action" "login_risk_check" {
  flow          = "login"
  timing        = "submit"
  url           = "https://api.example.com/webhooks/login-risk"
  method        = "POST"
  can_interrupt = true
  body          = <<-JSONNET
    function(ctx) {
      method: ctx.submission.method,
      step: ctx.submission.step,
      identifier: std.get(ctx.submission, "identifier", null)
    }
  JSONNET
}

# Login failure webhook: runs in the background each time Ory rejects a login
# attempt, for example a wrong password. Failure hooks exist only on the login
# flow, run for every authentication method, and cannot parse the response or
# interrupt the flow.
resource "ory_action" "failed_login" {
  flow   = "login"
  timing = "failure"
  url    = "https://api.example.com/webhooks/failed-login"
  method = "POST"
  body   = <<-JSONNET
    function(ctx) {
      failure: ctx.failure
    }
  JSONNET
}

# Post-settings webhook for profile/trait updates. The profile method exists only
# on the settings flow.
resource "ory_action" "after_profile_update" {
  flow        = "settings"
  timing      = "after"
  auth_method = "profile"
  url         = "https://api.example.com/webhooks/profile-updated"
  method      = "POST"
}

# Webhook with write-only (ephemeral) authentication secrets sourced from Vault.
# The *_wo secrets are never stored in Terraform state or plan (Terraform 1.11+).
# Bump the matching *_wo_version whenever a secret rotates so Terraform re-sends it.
ephemeral "vault_kv_secret_v2" "webhook_auth" {
  mount = "secret"
  name  = "ory/webhook-auth"
}

resource "ory_action" "secured_webhook" {
  flow        = "registration"
  timing      = "after"
  auth_method = "password"
  url         = "https://api.example.com/webhooks/secured"
  method      = "POST"

  webhook_auth_type                           = "basic_auth"
  webhook_auth_basic_auth_user                = "webhook-user"
  webhook_auth_basic_auth_password_wo         = ephemeral.vault_kv_secret_v2.webhook_auth.data["password"]
  webhook_auth_basic_auth_password_wo_version = "1"
}

# Async audit log (fire and forget)
resource "ory_action" "audit_log" {
  flow            = "settings"
  timing          = "after"
  auth_method     = "password"
  url             = "https://api.example.com/webhooks/audit"
  method          = "POST"
  response_ignore = true
}

# Post-verification sync
# The verification (and recovery) flow is not scoped by authentication method,
# so auth_method is omitted here — the hook always runs after verification.
resource "ory_action" "sync_verified" {
  flow   = "verification"
  timing = "after"
  url    = "https://api.example.com/webhooks/user-verified"
  method = "POST"
}

# Post-registration enrichment (parse response to modify identity)
resource "ory_action" "enrich_identity" {
  flow           = "registration"
  timing         = "after"
  auth_method    = "password"
  url            = "https://api.example.com/webhooks/enrich"
  method         = "POST"
  response_parse = true # Parse the webhook response to update identity traits
  body           = <<-JSONNET
    function(ctx) {
      identity_id: ctx.identity.id,
      email: ctx.identity.traits.email
    }
  JSONNET
}

# Webhook with basic auth
resource "ory_action" "with_basic_auth" {
  flow        = "registration"
  timing      = "after"
  auth_method = "password"
  url         = "https://api.example.com/webhooks/secured"
  method      = "POST"

  webhook_auth_type                = "basic_auth"
  webhook_auth_basic_auth_user     = var.webhook_user
  webhook_auth_basic_auth_password = var.webhook_password
}

# Webhook with API key auth (sent as header)
resource "ory_action" "with_api_key" {
  flow        = "login"
  timing      = "after"
  auth_method = "password"
  url         = "https://api.example.com/webhooks/login"
  method      = "POST"

  webhook_auth_type          = "api_key"
  webhook_auth_api_key_name  = "X-API-KEY"
  webhook_auth_api_key_value = var.api_key
  webhook_auth_api_key_in    = "header"
}
```

## Authentication Methods

The `auth_method` attribute specifies which authentication method triggers the webhook. It applies only to `timing = "after"` webhooks on the `login`, `registration`, and `settings` flows.

| Value | Description |
|-------|-------------|
| `password` | Password-based authentication (default) |
| `oidc` | Social/OIDC authentication (Google, GitHub, etc.) |
| `code` | One-time code (magic link, OTP) |
| `profile` | Profile/trait update (settings flow only) |
| `webauthn` | Hardware security keys |
| `passkey` | Passkey authentication |
| `totp` | Time-based one-time password |
| `lookup_secret` | Recovery/backup codes |
| `saml` | SAML single sign-on (SSO) |

~> **Note:** `auth_method` only applies to `timing = "after"` webhooks on the `login`, `registration`, and `settings` flows. The `recovery` and `verification` flows are **not** scoped by authentication method — their after-hooks always run — so `auth_method` is ignored for them and should be omitted. For `timing = "before"` hooks, the webhook runs before any authentication method is invoked. `timing = "submit"` and `timing = "failure"` hooks run for every authentication method, so `auth_method` is ignored for them too.

### Method Availability by Flow

Not every method exists on every flow. Ory accepts a hook written to an
unsupported flow and method pair with HTTP 200 but discards it, so the provider
warns during `terraform plan` and the apply then fails verification.

| Method | `login` | `registration` | `settings` |
|--------|---------|----------------|------------|
| `password` | yes | yes | yes |
| `oidc` | yes | yes | yes |
| `code` | yes | yes | no |
| `profile` | no | no | yes |
| `webauthn` | yes | yes | yes |
| `passkey` | yes | yes | yes |
| `totp` | yes | no | yes |
| `lookup_secret` | yes | no | yes |
| `saml` | yes | yes | yes |

The `profile` method covers the settings flow's profile/trait update step, which
Ory stores at `selfservice.flows.settings.after.profile.hooks`:

```hcl
resource "ory_action" "profile_updated" {
  flow        = "settings"
  timing      = "after"
  auth_method = "profile"
  url         = "https://api.example.com/webhooks/profile-updated"
  method      = "POST"
}
```

## Login Submit Hooks

Set `timing = "submit"` to call a webhook on every login submission. Ory calls
the webhook before it looks up the identifier, checks a credential, sends a
code, or redirects the user to an identity provider. This is the "Submit-Hook
(On submission)" execution timing in the Ory Console. Ory stores these hooks at
`selfservice.flows.login.submit.hooks`. Use them to ask a fraud detection
service about each login attempt, including the identifier step of
identifier-first login.

```hcl
resource "ory_action" "login_risk_check" {
  flow          = "login"
  timing        = "submit"
  url           = "https://api.example.com/webhooks/login-risk"
  method        = "POST"
  can_interrupt = true
  body          = <<-JSONNET
    function(ctx) {
      method: ctx.submission.method,
      step: ctx.submission.step,
      identifier: std.get(ctx.submission, "identifier", null),
      risk_token: std.get(std.get(ctx.flow, "transient_payload", {}), "risk_token", null)
    }
  JSONNET
}
```

The Jsonnet body gets `ctx.submission`, together with the request's
`transient_payload` in `ctx.flow.transient_payload`. It has no `ctx.identity`
and no `ctx.session`. `ctx.submission` has these fields:

- `method`: the authentication method of the submission, for example
  `password`, `code`, `identifier_first`, `oidc`, or `saml`.
- `step`: the next action of Ory. `identifier` looks up the identifier,
  `verify` checks a credential, `redirect` sends the user to the identity
  provider, and `provider_verified` signs in a user whom the identity provider
  already authenticated.
- `identifier`: the identifier as the user submitted it. Ory leaves it out
  unless the method has one.
- `provider`: the social sign-in or SAML provider that the user chose. Ory
  leaves it out for other methods.
- `password_breaches_min`: a lower bound of the number of known data breaches
  that contain the submitted password, or `null` when there is no result.

Ory runs submit hooks once per request. An identifier-first password login runs
them twice: once for the identifier and once for the password. To skip a step
or a method, cancel the webhook in the Jsonnet body with `error "cancel"`. A
canceled webhook sends no request, and the submission continues.

The response settings control whether the webhook can block the submission:

| Settings | Behavior |
|----------|----------|
| `can_interrupt = true` | Ory waits for the endpoint. A `400` or `403` response with a `messages` body blocks the submission and shows the messages on the flow. An error response without valid `messages`, a `429` or `5xx` response, a timeout, or an unreachable endpoint fails the submission with a generic error. |
| `response_ignore = true` | Ory calls the endpoint in the background, so the webhook cannot block the submission. |
| Both `false`, the default | Ory waits for the endpoint. An error response, a timeout, or an unreachable endpoint fails the submission with a generic error. The endpoint cannot show its own messages. |

Submit hooks have these constraints:

- They exist only on the `login` flow. Ory accepts a submit hook written to
  another flow with HTTP 200 but discards it, so the provider rejects any other
  `flow` during `terraform plan`.
- They run for every authentication method, so `auth_method` is ignored.
- Ory has no identity to update at the submit step, so `response_parse` must
  stay `false`. The Ory API rejects `true` with HTTP 400, and the provider
  reports the error during `terraform plan`.
- `can_interrupt` and `response_ignore` cannot both be `true`, because a
  webhook that runs in the background cannot block. The Ory API rejects the
  combination with HTTP 400, and the provider reports the error during
  `terraform plan`.
- A webhook that Ory waits for adds its response time to every login
  submission, including attempts with a wrong password. Plan the endpoint's
  capacity for all login attempts, not only for successful logins.

See [Login `submit` trigger](https://www.ory.com/docs/kratos/hooks/configure-hooks#login-submit-trigger)
in the Ory documentation for the response format and the full list of methods
and steps.

## Login Failure Hooks

Set `timing = "failure"` to call a webhook each time Ory rejects a login
attempt, for example a wrong password or a rejected social sign-in. This is the
"Failure-Hook (On failure)" execution timing in the Ory Console. Ory stores
these hooks at `selfservice.flows.login.failure.hooks`. Use them to report
failed logins to a fraud detection or audit service.

```hcl
resource "ory_action" "failed_login" {
  flow   = "login"
  timing = "failure"
  url    = "https://api.example.com/webhooks/failed-login"
  method = "POST"
  body   = <<-JSONNET
    function(ctx) {
      failure: ctx.failure
    }
  JSONNET
}
```

The Jsonnet body gets `ctx.failure`, together with the request's
`transient_payload`. `ctx.failure` has these fields:

- `method`: the authentication method, for example `password`.
- `identifier`: the submitted identifier. Ory leaves it out when the attempt
  submitted none.
- `identity_id`: the matched identity ID, or `null` when no identity matched.
- `provider`: the social sign-in provider that rejected the login. Ory leaves
  it out unless a provider rejected the login.

Jsonnet fails on a missing field, so read an optional field with
`std.get(ctx.failure, "identifier", null)` instead of `ctx.failure.identifier`.

Failure hooks have these constraints:

- They exist only on the `login` flow. Ory accepts a failure hook written to
  another flow with HTTP 200 but discards it, so the provider rejects any other
  `flow` during `terraform plan`.
- They run for every authentication method, so `auth_method` is ignored.
- Ory always runs them in the background and makes one delivery attempt with a
  10-second timeout. They cannot change the login response, so `response_parse`
  and `can_interrupt` must stay `false`. The Ory API rejects `true` with HTTP
  400, and the provider reports the error during `terraform plan`.
- `response_ignore` has no effect at runtime. The Ory Console stores
  `response_ignore = true` for a failure hook it creates, so set
  `response_ignore = true` when you import one to avoid a plan diff.

## Webhook Authentication

Webhooks can be configured with authentication to secure the endpoint. Two types are supported:

### Basic Auth

```hcl
resource "ory_action" "secured_webhook" {
  flow        = "registration"
  timing      = "after"
  auth_method = "password"
  url         = "https://api.example.com/webhooks/welcome"
  method      = "POST"

  webhook_auth_type                = "basic_auth"
  webhook_auth_basic_auth_user     = var.webhook_user
  webhook_auth_basic_auth_password = var.webhook_password
}
```

### API Key

```hcl
resource "ory_action" "api_key_webhook" {
  flow        = "login"
  timing      = "after"
  auth_method = "password"
  url         = "https://api.example.com/webhooks/login"
  method      = "POST"

  webhook_auth_type          = "api_key"
  webhook_auth_api_key_name  = "X-API-KEY"
  webhook_auth_api_key_value = var.api_key
  webhook_auth_api_key_in    = "header"
}
```

| Attribute | Description |
|-----------|-------------|
| `webhook_auth_type` | Authentication type: `basic_auth` or `api_key` |
| `webhook_auth_basic_auth_user` | Username for basic auth |
| `webhook_auth_basic_auth_password` | Password for basic auth (sensitive) |
| `webhook_auth_api_key_name` | Header or cookie name for the API key |
| `webhook_auth_api_key_value` | The API key value (sensitive) |
| `webhook_auth_api_key_in` | Where to send the API key: `header` or `cookie` |

## HTTP Method

The `method` attribute specifies the HTTP method used when calling the webhook:

| Value | Description |
|-------|-------------|
| `POST` | HTTP POST request (default) |
| `GET` | HTTP GET request |
| `PUT` | HTTP PUT request |
| `PATCH` | HTTP PATCH request |
| `DELETE` | HTTP DELETE request |

## Updating an Action

Terraform updates an action in place when you change `body`, `method`, `response_ignore`, `response_parse`, `can_interrupt`, or a `webhook_auth_*` attribute. The webhook keeps its position in the hooks array.

When the configuration sets `body`, `terraform plan` also shows a body change made outside Terraform, for example in the Ory Console. When the configuration leaves `body` unset, Terraform does not track the body of the webhook.

A change to `project_id`, `flow`, `timing`, `auth_method`, or `url` replaces the action. By default, Terraform deletes the old webhook before it creates the new one, so the flow runs without the webhook for a short time. The new webhook goes to the end of the hooks array. To create the new webhook before Terraform deletes the old one, set `create_before_destroy`:

```hcl
resource "ory_action" "welcome_email" {
  flow        = "registration"
  timing      = "after"
  auth_method = "password"
  url         = "https://api.example.com/webhooks/welcome"

  lifecycle {
    create_before_destroy = true
  }
}
```

Use `create_before_destroy` only when the old and new webhooks differ in `url` or in the hooks array they use. The hooks array depends on `project_id`, `flow`, and `timing`. For `after` hooks on the `login`, `registration`, and `settings` flows, it also depends on `auth_method`. If the URL and the hooks array stay the same, the create finds the old webhook and fails with `Hook Already Exists`. A change to `auth_method` on a `before` hook is an example.

## Import

Actions are imported with the HTTP method included in the import ID. The
method segment is optional and defaults to `POST` when omitted.

**For "after" timing (post-hooks):**
```shell
terraform import ory_action.example "project_id:flow:after:auth_method:method:url"
```

**For "before" timing (pre-hooks):**
```shell
terraform import ory_action.example "project_id:flow:before:method:url"
```

**For "submit" timing (login submit hooks):**
```shell
terraform import ory_action.example "project_id:login:submit:method:url"
```

**For "failure" timing (login failure hooks):**
```shell
terraform import ory_action.example "project_id:login:failure:method:url"
```

An import also reads the Jsonnet `body` of the webhook, and
`terraform plan -generate-config-out` writes it into the generated
configuration. The Ory Console sets a body on every action it creates. If the
configuration leaves `body` unset, the first plan after the import proposes to
remove that body from the webhook. If the provider cannot download the body,
the import warns and leaves `body` unset.

An import does not read `webhook_auth_basic_auth_password` or
`webhook_auth_api_key_value`, so an import never writes a secret to state. Set
the secret, or its write-only `_wo` variant, in the configuration. The first
apply after the import sends the secret to Ory again.

### Examples

```shell
# Import a POST webhook for post-registration password flow
terraform import ory_action.welcome \
  "550e8400-e29b-41d4-a716-446655440000:registration:after:password:POST:https://api.example.com/webhooks/welcome"

# Import a PATCH webhook for post-login social (OIDC) flow
terraform import ory_action.social_login \
  "550e8400-e29b-41d4-a716-446655440000:login:after:oidc:PATCH:https://api.example.com/webhooks/social"

# Import a POST pre-login validation webhook
terraform import ory_action.validate \
  "550e8400-e29b-41d4-a716-446655440000:login:before:POST:https://api.example.com/webhooks/validate"

# Import a POST login submit webhook
terraform import ory_action.login_risk_check \
  "550e8400-e29b-41d4-a716-446655440000:login:submit:POST:https://api.example.com/webhooks/login-risk"

# Import a POST login failure webhook
terraform import ory_action.failed_login \
  "550e8400-e29b-41d4-a716-446655440000:login:failure:POST:https://api.example.com/webhooks/failed-login"
```

### Finding Import Values from Ory Console

1. **project_id**: Settings → General → Project ID
2. **flow**: The flow type (login, registration, recovery, settings, verification)
3. **timing**: "before", "submit", "after", or "failure". These match the Console's Pre-Hook, Submit-Hook, Post-Hook, and Failure-Hook execution timings.
4. **auth_method**: for `login`/`registration`/`settings` "after" hooks, one of password, oidc, code, profile, webauthn, passkey, totp, lookup_secret, saml (see the availability table above — `profile` is settings-only). For `recovery`/`verification` "after" hooks the value is ignored, but the import ID format still requires this segment — use `password` to match the provider default and avoid a post-import diff (keep `auth_method` omitted from the resource configuration itself).
5. **method**: The HTTP method (POST, GET, PUT, PATCH, DELETE)
6. **url**: The exact webhook URL - must match exactly including protocol and trailing slashes

### Troubleshooting Import Errors

If you see "Cannot import non-existent remote object", the import will show a warning listing webhooks found at that location. This helps you find the correct URL, method, and auth_method.

Common issues:
- **URL mismatch**: URLs must match exactly, including `https://` and any trailing `/`
- **Wrong method**: Check the HTTP method configured for the webhook (POST, PATCH, etc.)
- **Wrong auth_method**: Check which authentication method the webhook is configured for
- **Wrong timing**: Check if the webhook is a pre-hook (before), login submit hook (submit), post-hook (after), or login failure hook (failure)

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `flow` (String) Identity flow to hook into (login, registration, recovery, settings, verification).
- `timing` (String) When to trigger the webhook. `before` runs before the flow starts (pre-hook). `submit` runs on every login submission, before Ory looks up the identifier, checks a credential, sends a code, or redirects to an identity provider. With `can_interrupt = true`, a `submit` webhook can block the submission. `after` runs after the user submits the flow (post-hook). `failure` runs in the background each time Ory rejects a login attempt, for example a wrong password or a rejected social sign-in. `submit` and `failure` are only available on the `login` flow. A `submit` webhook cannot parse the response, and a `failure` webhook can neither parse the response nor interrupt the flow.
- `url` (String) Webhook URL to call.

### Optional

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `auth_method` (String) Authentication method that triggers the webhook. In the Ory Console UI, this is the "Method" selector. Valid values: `password` (default), `oidc` (social login), `code` (magic link/OTP), `profile` (profile/trait update, settings flow only), `webauthn`, `passkey`, `totp`, `lookup_secret`, `saml` (SAML single sign-on). Only applies to `timing = "after"` webhooks on the `login`, `registration`, and `settings` flows; it is ignored for the `recovery` and `verification` flows. Not every method is available on every flow — see the method availability table in the resource description.
- `body` (String) Jsonnet template for the request body.
- `can_interrupt` (Boolean) Allow webhook to interrupt/block the flow (default: false).
- `method` (String) HTTP method (default: POST).
- `project_id` (String) Project ID. If not set, uses provider's project_id.
- `response_ignore` (Boolean) Run webhook async without waiting (default: false).
- `response_parse` (Boolean) Parse response to modify identity (default: false).
- `webhook_auth_api_key_in` (String) Where to send the API key: 'header' or 'cookie'.
- `webhook_auth_api_key_name` (String) Header or cookie name for API key webhook authentication.
- `webhook_auth_api_key_value` (String, Sensitive) API key value for API key webhook authentication. Stored in Terraform state; for an ephemeral alternative that is never persisted, use webhook_auth_api_key_value_wo.
- `webhook_auth_api_key_value_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Write-only equivalent of webhook_auth_api_key_value (Terraform 1.11+ write-only argument): the value is sent to Ory but never stored in Terraform state or plan. Use this to source the API key from an ephemeral resource such as a Vault secret. Because write-only values are not persisted, Terraform cannot detect when the value changes on its own — change webhook_auth_api_key_value_wo_version to rotate it. Mutually exclusive with webhook_auth_api_key_value.
- `webhook_auth_api_key_value_wo_version` (String) Version trigger for webhook_auth_api_key_value_wo. Change this value whenever the write-only API key changes so Terraform sends the new value to Ory (write-only values are not stored in state and cannot be diffed). Has no effect unless webhook_auth_api_key_value_wo is set.
- `webhook_auth_basic_auth_password` (String, Sensitive) Password for basic auth webhook authentication. Stored in Terraform state; for an ephemeral alternative that is never persisted, use webhook_auth_basic_auth_password_wo.
- `webhook_auth_basic_auth_password_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Write-only equivalent of webhook_auth_basic_auth_password (Terraform 1.11+ write-only argument): the value is sent to Ory but never stored in Terraform state or plan. Use this to source the password from an ephemeral resource such as a Vault secret. Because write-only values are not persisted, Terraform cannot detect when the value changes on its own — change webhook_auth_basic_auth_password_wo_version to rotate it. Mutually exclusive with webhook_auth_basic_auth_password.
- `webhook_auth_basic_auth_password_wo_version` (String) Version trigger for webhook_auth_basic_auth_password_wo. Change this value whenever the write-only password changes so Terraform sends the new value to Ory (write-only values are not stored in state and cannot be diffed). Has no effect unless webhook_auth_basic_auth_password_wo is set.
- `webhook_auth_basic_auth_user` (String) Username for basic auth webhook authentication.
- `webhook_auth_type` (String) Webhook authentication type: 'basic_auth' or 'api_key'.

### Read-Only

- `id` (String) Resource ID.
