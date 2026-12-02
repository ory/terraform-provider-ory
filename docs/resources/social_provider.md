---
page_title: "ory_social_provider Resource - ory"
subcategory: ""
description: |-
  Manages an Ory Network social sign-in provider (Google, GitHub, etc.).
---

# ory_social_provider (Resource)

Manages an Ory Network social sign-in provider (Google, GitHub, etc.).

Social providers are configured as part of the project's OIDC authentication method. Each provider is identified by a unique `provider_id` that is used in callback URLs.

-> **Plan:** Available on all Ory Network plans.

## Provider Types

The `provider_type` attribute determines which OAuth2/OIDC integration to use:

| Value | Description |
|-------|-------------|
| `google` | Google Sign-In |
| `github` | GitHub |
| `microsoft` | Microsoft / Azure AD (use `tenant` attribute) |
| `apple` | Apple Sign-In |
| `discord` | Discord |
| `facebook` | Facebook |
| `gitlab` | GitLab |
| `netid` | NetID (supports FedCM, see below) |
| `slack` | Slack |
| `spotify` | Spotify |
| `generic` | Generic OIDC provider (requires `issuer_url`) |

A provider that has no type of its own, such as Twitch, uses `generic`. See [Twitch](#twitch).

~> **Note:** When using `provider_type = "generic"`, you **must** set `issuer_url` to the OIDC issuer URL. The provider uses OIDC discovery to find authorization and token endpoints automatically.

## Apple Sign-In

Apple uses a non-standard authentication flow. Instead of a static `client_secret`, Apple requires:

- **`apple_team_id`** — Your Apple Developer Team ID (e.g., `KP76DQS54M`)
- **`apple_private_key_id`** — The key ID from the Apple Developer portal (e.g., `UX56C66723`)
- **`apple_private_key`** — The private key in PEM format (the contents of your `.p8` file)

Ory uses these to automatically generate the JWT `client_secret` required by Apple's OAuth2 flow. You do **not** need to set `client_secret` when using Apple-specific fields.

Alternatively, you may provide a pre-generated `client_secret` directly if you prefer to manage the JWT yourself.

## Twitch

Twitch has no provider type of its own. Use `provider_type = "generic"` with the Twitch issuer URL, `https://id.twitch.tv/oauth2`.

Twitch adds the `email` and `email_verified` claims to the ID token only when the authorization request asks for them. Request them with `requested_claims`. Twitch also requires the `user:read:email` scope for these claims. The Ory [Twitch guide](https://www.ory.com/docs/kratos/social-signin/twitch) explains how to register the app at Twitch.

```hcl
resource "ory_social_provider" "twitch" {
  provider_id   = "twitch"
  provider_type = "generic"
  issuer_url    = "https://id.twitch.tv/oauth2"
  client_id     = var.twitch_client_id
  client_secret = var.twitch_client_secret
  scope         = ["openid", "user:read:email"]

  requested_claims = jsonencode({
    id_token = {
      email          = { essential = true }
      email_verified = { essential = true }
    }
  })
}
```

## Ephemeral (Write-Only) Credentials

In addition to `client_id`, `client_secret`, and `apple_private_key`, this resource
exposes **write-only** equivalents that are never written to Terraform state or
plan (Terraform 1.11+ [write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral/write-only)):

| Write-only attribute | Replaces | Version trigger |
|----------------------|----------|-----------------|
| `client_id_wo` | `client_id` | `client_id_wo_version` |
| `client_secret_wo` | `client_secret` | `client_secret_wo_version` |
| `apple_private_key_wo` | `apple_private_key` | `apple_private_key_wo_version` |

Each write-only attribute is mutually exclusive with its stateful counterpart. Use
them to feed credentials from an ephemeral source such as a Vault secret without
persisting them in state. Because write-only values are never stored, Terraform
cannot detect when the value changes on its own — change the matching
`*_wo_version` whenever the secret rotates so Terraform sends the new value to Ory.

```hcl
ephemeral "vault_kv_secret_v2" "google_oauth" {
  mount = "secret"
  name  = "ory/google-oauth"
}

resource "ory_social_provider" "google" {
  provider_id   = "google"
  provider_type = "google"

  client_id_wo             = ephemeral.vault_kv_secret_v2.google_oauth.data["client_id"]
  client_id_wo_version     = "1"
  client_secret_wo         = ephemeral.vault_kv_secret_v2.google_oauth.data["client_secret"]
  client_secret_wo_version = "1"

  scope = ["email", "profile"]
}
```

## Example Usage

```terraform
# Google Sign-In
resource "ory_social_provider" "google" {
  provider_id   = "google"
  provider_type = "google"
  client_id     = var.google_client_id
  client_secret = var.google_client_secret
  scope         = ["email", "profile"]
}

# Google Sign-In with write-only (ephemeral) credentials sourced from Vault.
# Write-only arguments (Terraform 1.11+) send the value to Ory without ever
# storing it in state or plan — ideal for secrets read from an ephemeral
# resource such as Vault. Bump the matching *_wo_version whenever a secret
# changes so Terraform re-sends it (write-only values cannot be diffed).
ephemeral "vault_kv_secret_v2" "google_oauth" {
  mount = "secret"
  name  = "ory/google-oauth"
}

resource "ory_social_provider" "google_write_only" {
  provider_id   = "google-wo"
  provider_type = "google"

  client_id_wo             = ephemeral.vault_kv_secret_v2.google_oauth.data["client_id"]
  client_id_wo_version     = "1"
  client_secret_wo         = ephemeral.vault_kv_secret_v2.google_oauth.data["client_secret"]
  client_secret_wo_version = "1"

  scope = ["email", "profile"]
}

# Google Sign-In with automatic account linking
resource "ory_social_provider" "google_auto_link" {
  provider_id   = "google-auto-link"
  provider_type = "google"
  client_id     = var.google_client_id
  client_secret = var.google_client_secret
  scope         = ["email", "profile"]
  auto_link     = true # Requires selfservice_methods_oidc_enable_auto_link_policy = true in ory_project_config
}

# Google Sign-In with custom label and account linking
resource "ory_social_provider" "google_labeled" {
  provider_id          = "google-labeled"
  provider_type        = "google"
  client_id            = var.google_client_id
  client_secret        = var.google_client_secret
  scope                = ["email", "profile"]
  label                = "Sign in with Corporate Google"
  account_linking_mode = "automatic"
}

# Google Sign-In with FedCM (browser Federated Credential Management)
resource "ory_social_provider" "google_fedcm" {
  provider_id      = "google-fedcm"
  provider_type    = "google"
  client_id        = var.google_client_id
  client_secret    = var.google_client_secret
  scope            = ["email", "profile"]
  fedcm_config_url = "https://accounts.google.com/gsi/fedcm.json"
}

# NetID Sign-In with FedCM. NetID needs the origin header Ory sends when it
# exchanges the FedCM token for an ID token. The value must be one of the
# `origin_uris` registered on the NetID client.
resource "ory_social_provider" "netid_fedcm" {
  provider_id   = "netid"
  provider_type = "netid"
  client_id     = var.netid_client_id
  client_secret = var.netid_client_secret
  scope         = ["openid", "email"]

  fedcm_config_url           = "https://broker.netid.de/fedcm.json"
  net_id_token_origin_header = "https://www.example.com"
}

# Google Sign-In that refreshes identity traits from OIDC claims on every login
resource "ory_social_provider" "google_sync_on_login" {
  provider_id   = "google-sync"
  provider_type = "google"
  client_id     = var.google_client_id
  client_secret = var.google_client_secret
  scope         = ["email", "profile"]

  # "automatic" re-runs the claims mapper on each login and updates the identity.
  # Omit or set "never" (the default) to keep the identity unchanged after sign-up.
  update_identity_on_login = "automatic"

  # "automatic" stores the upstream access and ID tokens of every login.
  # Omit or set "never" (the default) to keep the tokens from account linking.
  update_tokens_on_login = "automatic"
}

# Generic OIDC provider with OpenID Connect Front-Channel Logout
resource "ory_social_provider" "corporate_front_channel_logout" {
  provider_id   = "corporate-fcl"
  provider_type = "generic"
  client_id     = var.sso_client_id
  client_secret = var.sso_client_secret
  issuer_url    = "https://sso.example.com"
  scope         = ["openid", "email", "profile"]

  # Lets the identity provider end the Ory session from its own sign-out page.
  # The provider must implement OpenID Connect Front-Channel Logout and return
  # the sid claim in its ID tokens (Ory Hydra, Keycloak, Okta, Auth0). Google
  # does not issue sid, so the flag has no effect on a google provider.
  front_channel_logout = true
}

# Generic OIDC provider that reads claims from the userinfo endpoint and
# requests individual claims with the OpenID Connect claims parameter
resource "ory_social_provider" "corporate_userinfo_claims" {
  provider_id   = "corporate-claims"
  provider_type = "generic"
  client_id     = var.sso_client_id
  client_secret = var.sso_client_secret
  issuer_url    = "https://sso.example.com"
  scope         = ["openid", "email", "profile"]

  claims_source = "userinfo"
  requested_claims = jsonencode({
    userinfo = {
      email          = { essential = true }
      email_verified = { essential = true }
    }
  })
}

# GitHub
resource "ory_social_provider" "github" {
  provider_id   = "github"
  provider_type = "github"
  client_id     = var.github_client_id
  client_secret = var.github_client_secret
  scope         = ["user:email", "read:user"]
}

# Microsoft Azure AD
resource "ory_social_provider" "microsoft" {
  provider_id   = "microsoft"
  provider_type = "microsoft"
  client_id     = var.azure_client_id
  client_secret = var.azure_client_secret
  tenant        = var.azure_tenant_id # or "common" for multi-tenant
  scope         = ["openid", "profile", "email"]
}

# Microsoft with the subject taken from the Microsoft Graph /me endpoint
resource "ory_social_provider" "microsoft_graph_subject" {
  provider_id   = "microsoft-graph"
  provider_type = "microsoft"
  client_id     = var.azure_client_id
  client_secret = var.azure_client_secret
  tenant        = "common"
  scope         = ["openid", "email", "profile", "https://graph.microsoft.com/User.Read"]

  subject_source = "me"
}

# Apple Sign-In (using Apple-specific credentials)
resource "ory_social_provider" "apple" {
  provider_id          = "apple"
  provider_type        = "apple"
  client_id            = var.apple_service_id
  apple_team_id        = var.apple_team_id
  apple_private_key_id = var.apple_private_key_id
  apple_private_key    = var.apple_private_key
  scope                = ["email", "name"]
}

# Enterprise SSO that elevates the Ory session to AAL2 when the upstream
# provider asserts MFA via the `acr` or `amr` claims (works with Auth0, Okta,
# Keycloak, PingFederate, Entra ID v1, and other OIDC providers).
resource "ory_social_provider" "enterprise_sso" {
  provider_id   = "enterprise-sso"
  provider_type = "generic"
  client_id     = var.sso_client_id
  client_secret = var.sso_client_secret
  issuer_url    = "https://sso.example.com"
  scope         = ["openid", "profile", "email"]

  # Mark the Ory session as AAL2 when the ID token's `acr` claim matches any of these.
  aal2_acr_values = [
    "urn:mace:incommon:iap:silver",
    "https://refeds.org/profile/mfa",
  ]

  # Mark the Ory session as AAL2 when any of these values appear in the `amr` array (per RFC 8176).
  aal2_amr_values = ["mfa", "otp", "hwk"]
}

# OIDC provider scoped to an organization (B2B SSO). Ory offers this provider
# only to users of the organization, and routes users to it by the domain of the
# email address they enter on the login screen.
resource "ory_organization" "acme" {
  label   = "Acme"
  domains = ["acme.example.com"]
}

resource "ory_social_provider" "acme_sso" {
  provider_id     = "acme-sso"
  provider_type   = "generic"
  client_id       = var.acme_client_id
  client_secret   = var.acme_client_secret
  issuer_url      = "https://sso.acme.example.com"
  scope           = ["openid", "profile", "email"]
  label           = "Acme SSO"
  organization_id = ory_organization.acme.id
}

# Generic OIDC Provider with custom claims mapping
resource "ory_social_provider" "corporate_sso" {
  provider_id   = "corporate-sso"
  provider_type = "generic"
  client_id     = var.sso_client_id
  client_secret = var.sso_client_secret
  issuer_url    = "https://sso.example.com"
  scope         = ["openid", "profile", "email"]

  # Jsonnet mapper for custom claims mapping (base64-encoded)
  mapper_url = "base64://bG9jYWwgY2xhaW1zID0gc3RkLmV4dFZhcignY2xhaW1zJyk7CnsKICBpZGVudGl0eTogewogICAgdHJhaXRzOiB7CiAgICAgIGVtYWlsOiBjbGFpbXMuZW1haWwsCiAgICB9LAogIH0sCn0="
}

# Generic OIDC with custom authorization and token URLs
resource "ory_social_provider" "custom_provider" {
  provider_id   = "custom-idp"
  provider_type = "generic"
  client_id     = var.custom_client_id
  client_secret = var.custom_client_secret
  issuer_url    = "https://idp.example.com"
  auth_url      = "https://idp.example.com/custom/authorize"
  token_url     = "https://idp.example.com/custom/token"
  scope         = ["openid", "email"]
}

variable "google_client_id" {
  type = string
}

variable "google_client_secret" {
  type      = string
  sensitive = true
}

variable "netid_client_id" {
  type = string
}

variable "netid_client_secret" {
  type      = string
  sensitive = true
}

variable "github_client_id" {
  type = string
}

variable "github_client_secret" {
  type      = string
  sensitive = true
}

variable "azure_client_id" {
  type = string
}

variable "azure_client_secret" {
  type      = string
  sensitive = true
}

variable "azure_tenant_id" {
  type = string
}

variable "apple_service_id" {
  description = "Apple Service ID (e.g., com.example.auth)"
  type        = string
}

variable "apple_team_id" {
  description = "Apple Developer Team ID"
  type        = string
}

variable "apple_private_key_id" {
  description = "Apple private key ID from the Developer portal"
  type        = string
}

variable "apple_private_key" {
  description = "Apple private key in PEM format (.p8 file contents)"
  type        = string
  sensitive   = true
}

variable "acme_client_id" {
  type = string
}

variable "acme_client_secret" {
  type      = string
  sensitive = true
}

variable "sso_client_id" {
  type = string
}

variable "sso_client_secret" {
  type      = string
  sensitive = true
}

variable "custom_client_id" {
  type = string
}

variable "custom_client_secret" {
  type      = string
  sensitive = true
}
```

## Mapper URL

The `mapper_url` attribute controls how OIDC claims are mapped to Ory identity traits. It accepts:

- A URL pointing to a hosted Jsonnet file
- A base64-encoded Jsonnet template prefixed with `base64://`

If not set, the provider uses a default mapper that extracts the email claim.

~> **Note:** Ory rewrites the `mapper_url` you configure into an opaque, content-addressed URL (for example `https://storage.googleapis.com/.../<hash>.jsonnet`). The provider preserves the value exactly as you wrote it in your configuration and does **not** read the transformed value back into state, so a configured `mapper_url` no longer produces a perpetual diff. Because the transformed URL cannot be reversed, `mapper_url` is not populated on `terraform import`; add it back to your configuration after importing.

## Label

The `label` attribute sets a human-readable label for the provider. This is displayed on the login button in the default UI (e.g., "Sign in with Corporate SSO"). If not set, the default label for the provider type is used.

## Organization Scoping (B2B SSO)

Set `organization_id` to associate an OIDC provider with a specific organization. Ory then offers the provider only to users of that organization instead of to everyone on the login screen, and the callback URL gains an `/organization/<organization_id>` segment. This is the OIDC counterpart of the same attribute on `ory_saml_provider`, and it is what the Ory Console shows as "via `<organization>` SSO" in the Social Sign-In (OIDC) tab.

```hcl
resource "ory_organization" "acme" {
  label   = "Acme"
  domains = ["acme.example.com"]
}

resource "ory_social_provider" "acme_sso" {
  provider_id     = "acme-sso"
  provider_type   = "generic"
  client_id       = var.acme_client_id
  client_secret   = var.acme_client_secret
  issuer_url      = "https://sso.acme.example.com"
  scope           = ["openid", "email", "profile"]
  label           = "Acme SSO"
  organization_id = ory_organization.acme.id
}
```

Give the organization one or more `domains` to let Ory route a user to this provider by the domain of the email address they enter.

~> **Note:** `organization_id` must be the ID of an organization that exists in the same project. The API rejects a value that is not a UUID with `HTTP 400`, and a UUID that matches no organization with `HTTP 500` and a foreign key error. Reference an `ory_organization` resource so Terraform creates the organization first.

Removing `organization_id` from your configuration clears the link and turns the resource back into a normal social sign-in provider that every user can use.

-> **Plan:** B2B SSO requires a plan with B2B or Enterprise features. Check your Ory Network plan before using this attribute.

## Account Linking Mode

The `account_linking_mode` attribute controls how accounts are linked when a user signs in with this provider and a matching identity already exists:

| Value | Description |
|-------|-------------|
| `automatic` | Automatically links the social sign-in to the existing identity without user interaction. |
| `confirm_with_existing_credential` | Requires the user to verify ownership of the existing account before linking (default behavior). |

```hcl
resource "ory_social_provider" "google" {
  provider_id          = "google"
  provider_type        = "google"
  client_id            = var.google_client_id
  client_secret        = var.google_client_secret
  scope                = ["email", "profile"]
  label                = "Sign in with Corporate Google"
  account_linking_mode = "automatic"
}
```

~> **Note:** `account_linking_mode = "automatic"` is different from `auto_link = true`. The `account_linking_mode` is returned by the API and can be used independently, while `auto_link` is write-only and requires `selfservice_methods_oidc_enable_auto_link_policy` to be enabled at the project level.

## Auto-Link

The `auto_link` attribute enables automatic account linking for a specific social provider. When set to `true`, if an identity with the same identifier (e.g., email) already exists, the social sign-in will automatically link to that existing identity instead of failing with a duplicate error.

~> **Write-only attribute:** `auto_link` is accepted by the API on create/update but is **not returned** on read. Terraform preserves the value from state. This means drift cannot be detected from the API, and `terraform import` will not populate this field. Removing `auto_link` from your configuration will automatically disable auto-linking server-side.

To use auto-linking, you must also enable the auto-link policy at the project level using `selfservice_methods_oidc_enable_auto_link_policy = true` in the `ory_project_config` resource:

```hcl
resource "ory_project_config" "main" {
  selfservice_methods_oidc_enabled                 = true
  selfservice_methods_oidc_enable_auto_link_policy = true
}

resource "ory_social_provider" "google" {
  provider_id   = "google"
  provider_type = "google"
  client_id     = var.google_client_id
  client_secret = var.google_client_secret
  scope         = ["email", "profile"]
  auto_link     = true
}
```

~> **Security:** Auto-linking trusts that the social provider has verified the user's email. Only enable this for providers you trust to verify email addresses.

## Upstream MFA (AAL2 Elevation)

When an upstream OpenID Connect provider performs multi-factor authentication, the resulting Ory session can be marked as AAL2 (Authentication Assurance Level 2) so the user is not prompted for a second factor again. Use `aal2_acr_values` and/or `aal2_amr_values` to opt in:

- **`aal2_acr_values`** — A list of `acr` claim values. If the ID token returned by the upstream provider contains an `acr` claim matching any value in the list, Ory marks the session as AAL2. Works with providers that return the `acr` claim (Auth0, Okta, Keycloak, PingFederate, Entra ID v1, generic enterprise IdPs).
- **`aal2_amr_values`** — A list of `amr` values (per [RFC 8176](https://datatracker.ietf.org/doc/html/rfc8176), for example `mfa`, `otp`, `hwk`, `fpt`). If the upstream `amr` array contains any value in the list, Ory marks the session as AAL2.

Both attributes are optional and can be used together. Leave them unset to always issue AAL1 sessions through the provider.

```hcl
resource "ory_social_provider" "enterprise_sso" {
  provider_id   = "enterprise-sso"
  provider_type = "generic"
  client_id     = var.sso_client_id
  client_secret = var.sso_client_secret
  issuer_url    = "https://sso.example.com"
  scope         = ["openid", "profile", "email"]

  aal2_acr_values = ["urn:mace:incommon:iap:silver", "https://refeds.org/profile/mfa"]
  aal2_amr_values = ["mfa", "otp", "hwk"]
}
```

## PKCE

The `pkce` attribute controls whether the OAuth2 authorization code flow uses [Proof Key for Code Exchange (RFC 7636)](https://datatracker.ietf.org/doc/html/rfc7636) when redirecting users to the upstream provider:

| Value | Description |
|-------|-------------|
| `auto` (default) | Enable PKCE only when the upstream provider advertises support via OIDC discovery. |
| `force` | Always send the PKCE challenge. Use only with providers known to support it — providers that do not understand PKCE may reject the authorization request. |
| `never` | Disable PKCE for this provider. |

```hcl
resource "ory_social_provider" "google" {
  provider_id   = "google"
  provider_type = "google"
  client_id     = var.google_client_id
  client_secret = var.google_client_secret
  scope         = ["email", "profile"]
  pkce          = "force"
}
```

## FedCM (Federated Credential Management)

The `fedcm_config_url` attribute enables sign-in with this provider through the browser's [FedCM API](https://developer.mozilla.org/en-US/docs/Web/API/FedCM_API) instead of a full-page OAuth2 redirect. Set it to the URL of the provider's FedCM configuration file. For Google, this is `https://accounts.google.com/gsi/fedcm.json`.

```hcl
resource "ory_social_provider" "google" {
  provider_id      = "google"
  provider_type    = "google"
  client_id        = var.google_client_id
  client_secret    = var.google_client_secret
  scope            = ["email", "profile"]
  fedcm_config_url = "https://accounts.google.com/gsi/fedcm.json"
}
```

Leave the attribute unset to disable FedCM for the provider. Removing it from your configuration clears the value server-side.

FedCM is supported for Google and NetID. A NetID provider needs one more attribute: `net_id_token_origin_header`. Ory sends it as the `Origin` header when it exchanges the NetID FedCM token for an ID token, so the value must be one of the `origin_uris` registered on the NetID client. Without it, FedCM sign-in through NetID fails.

```hcl
resource "ory_social_provider" "netid" {
  provider_id   = "netid"
  provider_type = "netid"
  client_id     = var.netid_client_id
  client_secret = var.netid_client_secret
  scope         = ["openid", "email"]

  fedcm_config_url           = "https://broker.netid.de/fedcm.json"
  net_id_token_origin_header = "https://www.example.com"
}
```

Leave `net_id_token_origin_header` unset for every provider other than NetID. Removing it from your configuration clears the value server-side.

## Update Identity on Login

The `update_identity_on_login` attribute controls whether an identity's traits and metadata are refreshed from the upstream OIDC claims every time the user signs in:

| Value | Description |
|-------|-------------|
| `never` (default) | The identity is populated from the claims mapper on first sign-up and left unchanged on subsequent logins. |
| `automatic` | Ory re-runs the Jsonnet claims mapper on every login and updates the identity's traits and metadata to match the latest upstream claims. |

```hcl
resource "ory_social_provider" "google" {
  provider_id   = "google"
  provider_type = "google"
  client_id     = var.google_client_id
  client_secret = var.google_client_secret
  scope         = ["email", "profile"]

  update_identity_on_login = "automatic"
}
```

Leave the attribute unset to use the Ory default (`never`). The API accepts only the values `never` and `automatic`.

## Update Tokens on Login

The `update_tokens_on_login` attribute controls whether Ory stores the upstream OAuth2 tokens of every login:

| Value | Description |
|-------|-------------|
| `never` (default) | Ory keeps the tokens it stored when the identity linked the provider. |
| `automatic` | Ory stores the access token, the ID token, and the access token expiry of every login in the identity's OIDC credential. The initial tokens stay unchanged. |

```hcl
resource "ory_social_provider" "google" {
  provider_id   = "google"
  provider_type = "google"
  client_id     = var.google_client_id
  client_secret = var.google_client_secret
  scope         = ["email", "profile"]

  update_tokens_on_login = "automatic"
}
```

Leave the attribute unset to use the Ory default (`never`). The API accepts only the values `never` and `automatic`. Removing the attribute from the configuration sets the provider back to `never`. To read the stored tokens, see [Get the tokens of the latest sign-in](https://www.ory.com/docs/kratos/social-signin/get-tokens#get-the-tokens-of-the-latest-sign-in) in the Ory documentation.

## Front-Channel Logout

Set `front_channel_logout = true` to enable OpenID Connect Front-Channel Logout for a provider. A login then issues a companion cookie that lets the provider end the resulting Ory session from its own sign-out page.

The identity provider must implement [OpenID Connect Front-Channel Logout](https://openid.net/specs/openid-connect-frontchannel-1_0.html) and return the `sid` claim in its ID tokens. Enterprise and self-hosted providers such as Ory Hydra, Keycloak, Okta, and Auth0 do. Google does not issue a `sid` claim, so the flag has no effect on a `google` provider.

```hcl
resource "ory_social_provider" "corporate_sso" {
  provider_id   = "corporate"
  provider_type = "generic"
  client_id     = var.sso_client_id
  client_secret = var.sso_client_secret
  issuer_url    = "https://sso.example.com"
  scope         = ["openid", "email", "profile"]

  front_channel_logout = true
}
```

The API stores `true` and `false` alike and returns the value on read. Leave the attribute unset to keep the Ory default, which is disabled; removing it from the configuration clears the setting.

## Subject Source

A Microsoft provider can take the subject identifier from three places. Set `subject_source` to choose one:

- `userinfo` (the API default): the `sub` claim of the ID token.
- `me`: the `id` field of `https://graph.microsoft.com/v1.0/me`.
- `oid`: the Object ID (`oid`), which identifies the user across services.

Only the Microsoft provider reads `subject_source`. Ory stores the value on other provider types but ignores it at login, so leave it unset there.

The `me` source calls Microsoft Graph, so add the `https://graph.microsoft.com/User.Read` scope.

The `oid` source needs the `profile` scope. Microsoft adds the `oid` claim to the ID token only when `profile` is requested, and without the claim the login fails.

```hcl
resource "ory_social_provider" "microsoft" {
  provider_id   = "microsoft"
  provider_type = "microsoft"
  client_id     = var.azure_client_id
  client_secret = var.azure_client_secret
  tenant        = "common"
  scope         = ["openid", "email", "profile", "https://graph.microsoft.com/User.Read"]

  subject_source = "me"
}
```

Ory links an identity to the provider by the subject. If you change `subject_source` on a provider that already has identities, those users no longer match their identity.

~> **Upgrading and importing:** If Ory holds a `subject_source` that your configuration does not declare, the first plan after an upgrade or an import shows `subject_source = "<value>" -> null`. Declare the value shown to keep the provider unchanged. A Microsoft provider saved in the Ory Console always holds a value, `userinfo` by default, and applying `"userinfo" -> null` changes nothing at login. Applying `"me" -> null` or `"oid" -> null` stops existing users from matching their identities. A create for a `provider_id` that already exists in Ory shows no such line and still clears the value, so import the provider first or declare its value.

## Claims Source and Requested Claims

`claims_source` selects where Ory reads the user's claims:

| Value | Description |
|-------|-------------|
| `id_token` (default) | Ory reads the claims from the ID token. |
| `userinfo` | Ory calls the provider's userinfo endpoint and reads the claims from the response. |

Ory reads `claims_source` for the `generic` provider type and for built-in types that use the generic OpenID Connect flow, such as `google` and `line`. Do not set `userinfo` on an `apple` provider, because Apple has no userinfo endpoint and browser sign-in fails. A `linkedin_v2` provider always uses `userinfo`. Other provider types, such as `github` and `microsoft`, ignore the value.

With `userinfo`, the mapper receives only the claims of the userinfo response. A claim that the provider puts only in the ID token is no longer available. Ory also reads `acr` and `amr` from the userinfo response, so `aal2_acr_values` and `aal2_amr_values` match only when the provider returns those claims there. Otherwise the session stays at AAL1.

`requested_claims` is a JSON object that Ory sends to the provider as the OpenID Connect [`claims` request parameter](https://openid.net/specs/openid-connect-core-1_0.html#ClaimsParameter). Use it to request individual claims for the ID token or the userinfo response. Set it with `jsonencode()`. Terraform rejects a value that is not a JSON object at plan time, and the API rejects an entry that the parameter does not allow, such as `{ id_token = "email" }`.

```hcl
resource "ory_social_provider" "corporate_sso" {
  provider_id   = "corporate"
  provider_type = "generic"
  client_id     = var.sso_client_id
  client_secret = var.sso_client_secret
  issuer_url    = "https://sso.example.com"
  scope         = ["openid", "email", "profile"]

  claims_source = "userinfo"
  requested_claims = jsonencode({
    userinfo = {
      email          = { essential = true }
      email_verified = { essential = true }
      groups         = null
    }
  })
}
```

Leave either attribute unset to use the Ory default: claims from the ID token and no `claims` parameter. Removing an attribute from the configuration clears it.

~> **Upgrading and importing:** Earlier provider versions did not manage these attributes, and every update cleared values set outside Terraform. If Ory holds a value that your configuration does not declare, the first plan after an upgrade or an import shows the value changing to `null`. Declare the value to keep it. A create for a `provider_id` that already exists in Ory shows no such line and still clears both values, so import the provider first or declare its values.

## Important Behaviors

- **`provider_id` and `provider_type` cannot be changed** after creation. Changing either forces a new resource.
- **`client_secret` is not returned on read.** The API does not return secrets, so Terraform cannot detect external changes to the secret. (For a value that is never stored in state at all, use the write-only `client_secret_wo` — see [Ephemeral (Write-Only) Credentials](#ephemeral-write-only-credentials).)
- **`tenant` maps to `microsoft_tenant`** in the Ory API. This is only used with `provider_type = "microsoft"`.
- **Apple-specific fields** (`apple_team_id`, `apple_private_key_id`, `apple_private_key`) are only valid with `provider_type = "apple"`. The `apple_private_key` is not returned by the API on read.
- **Deleting the last provider** resets the entire OIDC configuration to a disabled state with an empty providers array.

## Import

Import using the provider ID:

```shell
terraform import ory_social_provider.google google
```

The `provider_id` is the unique identifier you chose when creating the provider. After import, you must provide the secret credentials in your configuration since they cannot be read from the API (either the stateful attributes below or their `_wo` write-only equivalents):

- **Non-Apple providers:** Set `client_secret` (or `client_secret_wo`).
- **Apple providers:** Set either `client_secret` (pre-generated JWT) or all three Apple-specific fields (`apple_team_id`, `apple_private_key_id`, and `apple_private_key` / `apple_private_key_wo`).

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `provider_id` (String) Unique identifier for the provider (used in callback URLs).
- `provider_type` (String) Provider type (google, github, microsoft, apple, generic, etc.).

### Optional

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `aal2_acr_values` (List of String) Upstream OpenID Connect `acr` claim values that elevate the resulting Ory session to AAL2. If the ID token returned by the upstream provider contains an `acr` claim matching any of these values, the user is not prompted for a second factor. Leave unset to always issue AAL1 sessions through this provider. Works with providers that return the `acr` claim (Auth0, Okta, Keycloak, PingFederate, Entra ID v1, generic enterprise IdPs).
- `aal2_amr_values` (List of String) Upstream OpenID Connect `amr` values (per RFC 8176, for example `mfa`, `otp`, `hwk`) that mark the session AAL2 when they appear in the upstream `amr` array. Leave unset to ignore the `amr` claim.
- `account_linking_mode` (String) Controls how accounts are linked when a user signs in with this provider and a matching identity already exists. "automatic" links without user interaction; "confirm_with_existing_credential" requires the user to verify ownership of the existing account first.
- `additional_id_token_audiences` (List of String) Additional audiences allowed in the ID Token. Only relevant in OIDC flows that submit an ID Token directly instead of using the callback from the OIDC provider (e.g., native mobile apps signing in with Google or Apple where the app and the OIDC client are registered with different audiences).
- `apple_private_key` (String, Sensitive) Apple private key in PEM format (contents of the .p8 file). Required when provider_type is "apple" and client_secret is not set. Ory uses this to generate the JWT client secret automatically. Exactly one of apple_private_key or apple_private_key_wo may be set.
- `apple_private_key_id` (String) Apple private key ID from the Apple Developer portal (e.g., "UX56C66723"). Required when provider_type is "apple" and client_secret is not set.
- `apple_private_key_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Write-only equivalent of apple_private_key (Terraform 1.11+ write-only argument): the value is sent to Ory but never stored in Terraform state or plan. Use this to source the Apple private key from an ephemeral resource such as a Vault secret. Because write-only values are not persisted, Terraform cannot detect when the value changes on its own — change apple_private_key_wo_version to rotate it. Mutually exclusive with apple_private_key.
- `apple_private_key_wo_version` (String) Version trigger for apple_private_key_wo. Change this value whenever the write-only apple_private_key_wo changes so Terraform sends the new key to Ory (write-only values are not stored in state and cannot be diffed). Has no effect unless apple_private_key_wo is set.
- `apple_team_id` (String) Apple Developer Team ID (e.g., "KP76DQS54M"). Required when provider_type is "apple" and client_secret is not set.
- `auth_url` (String) Custom authorization URL (for non-standard providers).
- `auto_link` (Boolean) Enable automatic account linking for this provider. When true, if an identity with the same identifier (e.g., email) already exists, the social sign-in will automatically link to that identity instead of failing. Requires selfservice_methods_oidc_enable_auto_link_policy to be true in the project config (ory_project_config). This attribute is write-only — the API accepts it on create/update but does not return it on read, so Terraform preserves the value from state. On import, the value will not be populated. Removing this attribute from your configuration will automatically disable auto-linking server-side.
- `claims_source` (String) Source of the claims for the "generic" provider type and for built-in types that use the generic OpenID Connect flow, such as "google" and "line". "id_token" (the Ory default) takes the claims from the ID token. "userinfo" calls the userinfo endpoint of the provider and takes the claims from the response. Do not set "userinfo" on an "apple" provider, because Apple has no userinfo endpoint and browser sign-in fails. Leave unset to use the Ory default ("id_token").
- `client_id` (String) OAuth2 client ID from the provider. Exactly one of client_id or client_id_wo must be set.
- `client_id_wo` (String, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Write-only equivalent of client_id (Terraform 1.11+ write-only argument): the value is sent to Ory but never stored in Terraform state or plan. Use this to source the client ID from an ephemeral resource such as a Vault secret. Because write-only values are not persisted, Terraform cannot detect when the value changes on its own — change client_id_wo_version to force the new value to be sent. Mutually exclusive with client_id.
- `client_id_wo_version` (String) Version trigger for client_id_wo. Change this value whenever the write-only client_id_wo changes so Terraform sends the new value to Ory (write-only values are not stored in state and cannot be diffed). Has no effect unless client_id_wo is set.
- `client_secret` (String, Sensitive) OAuth2 client secret from the provider. Required for all providers except Apple (where Ory generates the secret from apple_team_id, apple_private_key_id, and apple_private_key). Exactly one of client_secret or client_secret_wo may be set.
- `client_secret_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Write-only equivalent of client_secret (Terraform 1.11+ write-only argument): the value is sent to Ory but never stored in Terraform state or plan. Use this to source the client secret from an ephemeral resource such as a Vault secret. Because write-only values are not persisted, Terraform cannot detect when the value changes on its own — change client_secret_wo_version to rotate it. Mutually exclusive with client_secret.
- `client_secret_wo_version` (String) Version trigger for client_secret_wo. Change this value whenever the write-only client_secret_wo changes so Terraform sends the new secret to Ory (write-only values are not stored in state and cannot be diffed). Has no effect unless client_secret_wo is set.
- `fedcm_config_url` (String) URL of the provider's FedCM (Federated Credential Management) configuration file. When set, Ory can use the browser's FedCM API for sign-in with this provider instead of a full-page redirect. For example, Google's FedCM configuration is served at "https://accounts.google.com/gsi/fedcm.json". Leave unset to disable FedCM for this provider.
- `front_channel_logout` (Boolean) Enable OpenID Connect Front-Channel Logout for this provider. When true, a login issues a companion cookie that lets the provider end the resulting Ory session from its own sign-out page. Requires the provider to return the sid claim in the ID token. Leave unset to keep the Ory default (disabled).
- `issuer_url` (String) OIDC issuer URL (required for generic providers).
- `label` (String) Human-readable label for the provider, displayed on the login button (e.g., "Sign in with Corporate SSO").
- `mapper_url` (String) Jsonnet mapper URL for claims mapping. Can be a URL or base64-encoded Jsonnet (base64://...). If not set, a default mapper that extracts email from claims will be used.
- `net_id_token_origin_header` (String) Origin header Ory sends when it exchanges a NetID FedCM token for an ID token. The value must be one of the `origin_uris` registered on the NetID client, for example "https://www.example.com". Set it together with fedcm_config_url on a NetID provider. Leave it unset for every other provider.
- `organization_id` (String) Organization ID to associate this OIDC provider with (for B2B SSO). Set it to the ID of an existing `ory_organization`. The provider is then only offered to users of that organization, and the callback URL gains an `/organization/<organization_id>` segment. Leave it unset for a normal social sign-in provider that every user can use. Requires a B2B plan.
- `pkce` (String) PKCE (Proof Key for Code Exchange) behavior for the OAuth2 authorization code flow. "auto" (default) enables PKCE when the upstream provider advertises support via OIDC discovery; "force" always sends PKCE (use only with providers known to support it); "never" disables PKCE.
- `project_id` (String) Project ID. If not set, uses provider's project_id.
- `requested_claims` (String) JSON object that Ory sends to the provider as the OpenID Connect "claims" request parameter, for example jsonencode({ id_token = { email = null } }). It requests individual claims for the ID token or the userinfo response. Leave unset to send no claims parameter.
- `scope` (List of String) OAuth2 scopes to request.
- `subject_source` (String) Source of the subject identifier for a Microsoft provider. "userinfo" (the API default) takes the subject from the "sub" claim of the ID token. "me" takes it from the "id" field of https://graph.microsoft.com/v1.0/me. "oid" takes the Object ID. Changing this value on a provider that already has identities stops those users from matching their existing identity. Leave unset to use the Ory default ("userinfo").
- `tenant` (String) Tenant ID (for Microsoft/Azure providers).
- `token_url` (String) Custom token URL (for non-standard providers).
- `update_identity_on_login` (String) Controls whether the identity's traits and metadata are refreshed from the upstream OIDC claims on every login. "never" (the API default) keeps the identity as-is after the initial sign-up. "automatic" re-runs the Jsonnet claims mapper on each login and updates the identity accordingly. Leave unset to use the Ory default ("never").
- `update_tokens_on_login` (String) Controls whether Ory stores the upstream OAuth2 tokens of every login. "never" (the API default) keeps the tokens stored when the identity linked the provider. "automatic" stores the access token, the ID token, and the access token expiry of every login in the identity's OIDC credential, next to the unchanged initial tokens. Leave unset to use the Ory default ("never").

### Read-Only

- `id` (String) Resource ID (same as provider_id).
