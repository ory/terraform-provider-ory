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
