---
page_title: "ory_saml_provider Resource - ory"
subcategory: ""
description: |-
  Manages an Ory Network SAML identity provider (Ory Polis).
---

# ory_saml_provider (Resource)

Manages an Ory Network SAML identity provider. Ory Network uses [Ory Polis](https://www.ory.sh/polis) as its SAML backend, which lets you connect enterprise SSO identity providers (Okta, Azure AD, OneLogin, JumpCloud, etc.) to your project. A provider can also use the native Ory Kratos SAML engine, which is in preview. See [Native SAML Engine](#native-saml-engine).

SAML providers are configured as part of the project's SAML authentication method. Each provider is identified by a unique `provider_id` that is used in the ACS callback URL.

-> **Plan:** SAML single sign-on requires a plan with B2B or Enterprise features. Check your Ory Network plan before using this resource.

## How SAML sign-in works

When a user initiates a SAML login:

1. The user is redirected to your Ory project's SAML endpoint.
2. Ory (via Polis) redirects the user to the configured IDP (based on `provider_id`).
3. After successful authentication, the IDP returns a signed SAML assertion to Ory's ACS URL.
4. Ory validates the assertion against the certificate in `raw_idp_metadata_xml`, applies the `mapper_url` Jsonnet mapping, and creates or updates the identity.

The IDP metadata you configure here is what Ory uses to validate assertions — it must contain an `<IDPSSODescriptor>` with at least one signing `<KeyDescriptor>`.

## Example Usage

```terraform
# SAML identity provider (Ory Polis)
resource "ory_saml_provider" "corporate" {
  provider_id          = "corporate"
  label                = "Sign in with Corporate SSO"
  raw_idp_metadata_xml = "base64://${base64encode(file("${path.module}/corporate-idp-metadata.xml"))}"
}

# SAML provider with a hosted metadata URL
resource "ory_saml_provider" "hosted" {
  provider_id          = "okta"
  label                = "Okta SSO"
  raw_idp_metadata_xml = "https://example.okta.com/app/metadata"
}

# SAML provider scoped to an organization (B2B)
resource "ory_saml_provider" "acme" {
  provider_id          = "acme"
  label                = "Acme SSO"
  raw_idp_metadata_xml = "base64://${base64encode(var.acme_idp_metadata)}"
  organization_id      = ory_organization.acme.id
}

# SAML provider with a custom mapper and audience override
resource "ory_saml_provider" "custom" {
  provider_id                  = "custom"
  label                        = "Custom Workplace"
  raw_idp_metadata_xml         = "base64://${base64encode(var.custom_idp_metadata)}"
  mapper_url                   = "base64://${base64encode(file("${path.module}/saml-mapper.jsonnet"))}"
  audience_override_base_url   = "https://iam.example.com"
  proxy_saml_audience_override = "https://sp.example.com/saml"
}

# SAML provider with its own SP entity ID and an extra ACS URL of a proxy.
# additional_acs_urls needs a provider on its own ACS URL route.
resource "ory_saml_provider" "proxied" {
  provider_id          = "proxied"
  label                = "Proxied SSO"
  raw_idp_metadata_xml = "base64://${base64encode(var.custom_idp_metadata)}"
  sp_entity_id         = "urn:example:sp"
  additional_acs_urls  = ["https://sso-proxy.example.com/saml/acs"]
}

# SAML provider that accepts IdP-initiated login from the identity provider's app launcher
resource "ory_saml_provider" "launcher" {
  provider_id                 = "launcher"
  label                       = "Workforce SSO"
  raw_idp_metadata_xml        = "https://sso.example.com/metadata"
  idp_initiated_login_enabled = true
}

resource "ory_organization" "acme" {
  label   = "Acme"
  domains = ["acme.example.com"]
}

variable "acme_idp_metadata" {
  description = "SAML IDP metadata XML for the Acme organization"
  type        = string
  sensitive   = false
}

variable "custom_idp_metadata" {
  description = "SAML IDP metadata XML for the Custom workplace"
  type        = string
  sensitive   = false
}
```

## IDP Metadata

The `raw_idp_metadata_xml` attribute accepts the IDP's SAML 2.0 metadata XML. Ory requires one of:

- **`base64://<base64-encoded XML>`** — for inline metadata (typical when the IDP exports a static XML file).
- **`https://...`** or **`http://...`** — for metadata hosted by the IDP (some providers expose a metadata URL).

-> **Security:** Prefer `https://` in production. Plain `http://` is accepted by the API but leaves the metadata (and therefore the signing certificate trust root) vulnerable to tampering — use it only in controlled development or test environments.

The metadata must include at least one signing `<KeyDescriptor>` and one `<SingleSignOnService>` binding, or Ory will reject the configuration with a validation error.

~> **Note:** The API transforms inline metadata to a hosted GCS URL on read. The provider preserves the original `base64://` value in state when you configured it that way, so Terraform won't show spurious drift.

## Mapper URL

The `mapper_url` attribute controls how SAML attributes are mapped to Ory identity traits. It accepts:

- A URL pointing to a hosted Jsonnet file
- A base64-encoded Jsonnet template prefixed with `base64://`

If not set, the provider uses a default mapper that extracts the email claim.

```jsonnet
local claims = std.extVar('claims');
{
  identity: {
    traits: {
      email: claims.email,
    },
  },
}
```

## Organization Scoping (B2B)

Set `organization_id` to associate a SAML provider with a specific organization. This is how Ory routes a user's login based on their email domain to the correct IDP. When combined with an `ory_organization` resource that owns the user's domain, Ory automatically starts a SAML flow against this provider.

```hcl
resource "ory_organization" "acme" {
  label   = "Acme"
  domains = ["acme.example.com"]
}

resource "ory_saml_provider" "acme_sso" {
  provider_id          = "acme"
  label                = "Acme SSO"
  raw_idp_metadata_xml = "base64://${base64encode(var.acme_idp_metadata)}"
  organization_id      = ory_organization.acme.id
}
```

## Audience Overrides

- **`audience_override_base_url`** — Overrides the base URL used when computing the SAML SP audience (EntityID). Use when Ory is reached through a custom domain and you need the EntityID to match that domain instead of the default `*.projects.oryapis.com` hostname.
- **`proxy_saml_audience_override`** — Replaces the SP audience (EntityID) entirely. Use when the IDP trust was established against a pre-existing audience that you cannot change on the IDP side.

## SP Entity ID and Additional ACS URLs

`sp_entity_id` is the SP entity ID of the provider, the audience that its IdP sends. Ory stores the project or organization default when it first saves the provider, so the attribute has a value after every apply. Set it to use your own value, such as a URN:

```hcl
resource "ory_saml_provider" "corporate" {
  provider_id          = "corporate"
  label                = "Sign in with Corporate SSO"
  raw_idp_metadata_xml = "base64://${base64encode(file("${path.module}/corporate-idp-metadata.xml"))}"
  sp_entity_id         = "urn:example:sp"
  additional_acs_urls  = ["https://sso-proxy.example.com/saml/acs"]
}
```

- Removing `sp_entity_id` from the configuration keeps the stored value. To return to the default, set the default value.
- A new or changed `proxy_saml_audience_override` also sets `sp_entity_id`. If you set both, `sp_entity_id` wins. While `sp_entity_id` isn't configured, an update shows it as known after apply, because a change to `proxy_saml_audience_override` can change it.

`additional_acs_urls` lists up to 10 further ACS URLs that the provider's SAML connection accepts as the Recipient, for example URLs of a proxy in front of Ory. They apply only to a provider on its own ACS URL route:

- `polis_route_kind` shows the route of the provider's SAML connection, `own` or `shared`. Ory sets it when it creates the connection.
- A new provider gets its own route while the project's **Per-provider SAML ACS URLs** setting is on. Changing the setting doesn't move existing providers.
- On the shared route, the API rejects a non-empty list.

Set `additional_acs_urls = []` to remove the URLs. Removing the attribute from the configuration keeps the stored list. For details, see [Shared and per-provider ACS URLs](https://www.ory.com/docs/kratos/organizations#shared-and-per-provider-acs-urls) in the Ory documentation.

## IdP-Initiated Login

Set `idp_initiated_login_enabled = true` to let users start a login from the identity provider's app launcher. Ory Polis then validates the unsolicited SAML response and hands the browser to the Ory IdP-initiated login entry point, which starts a regular login flow. The setting also changes the Polis connection's default redirect URL from the SAML callback to that entry point.

```hcl
resource "ory_saml_provider" "corporate" {
  provider_id                 = "corporate"
  label                       = "Sign in with Corporate SSO"
  raw_idp_metadata_xml        = "base64://${base64encode(file("${path.module}/corporate-idp-metadata.xml"))}"
  idp_initiated_login_enabled = true
}
```

The API stores the flag only while it is `true`. A `false` value is accepted and then dropped from the configuration, and the provider keeps `false` in state so the plan stays clean.

## Native SAML Engine

Ory Polis serves a provider by default, which is `engine = "jackson"`. Set `engine = "native"` to serve the provider with the native Ory Kratos SAML engine. The native engine is in preview:

- Set `preview_enable_native_saml_engine = true` in the project's `ory_project_config` first. The API rejects a native provider while the setting is off. The setting needs the `native_saml_engine` feature of your Ory Network plan.
- These attributes work only with the native engine: `binding`, `sign_authn_requests`, `force_authn`, `require_encrypted_assertion`, `polis_compat_ignore_encrypted_name_id`, `allowed_name_id_formats`, `allowed_signature_algorithms`, `allowed_digest_algorithms`, `idp_metadata_url` and `sp_key`. A plan that sets one of them on another engine fails.
- A native provider needs exactly one metadata source, `raw_idp_metadata_xml` or `idp_metadata_url`. Ory Kratos fetches and refreshes `idp_metadata_url`, so the IdP can rotate its signing certificate. Ory checks that the host of the URL resolves when it saves the provider.
- A native provider does not support `additional_acs_urls`.

```hcl
resource "ory_project_config" "main" {
  preview_enable_native_saml_engine = true
}

resource "ory_saml_provider" "corporate" {
  provider_id         = "corporate"
  label               = "Sign in with Corporate SSO"
  engine              = "native"
  idp_metadata_url    = "https://idp.example.com/saml/metadata"
  binding             = "http-redirect"
  sign_authn_requests = true

  depends_on = [ory_project_config.main]
}
```

The native engine uses its own ACS URL and SP metadata on the project's `oryapis.com` domain, so set up the IdP with them. For the URLs, see [Native SAML engine](https://www.ory.com/docs/kratos/organizations#native-saml-engine) in the Ory documentation.

### Moving a provider from Ory Polis

Change `engine` from `jackson` to `native` to move a provider in place. The provider keeps its SP entity ID and its ACS URL, and the move removes its `additional_acs_urls`. If the IdP encrypts assertions or checks request signatures, it still holds the Ory Polis certificate. Keep the provider on the Ory Polis key pair in the same change:

```hcl
resource "ory_saml_provider" "corporate" {
  provider_id                           = "corporate"
  label                                 = "Sign in with Corporate SSO"
  raw_idp_metadata_xml                  = "base64://${base64encode(file("${path.module}/corporate-idp-metadata.xml"))}"
  engine                                = "native"
  sp_key                                = "builtin:polis_compat"
  sign_authn_requests                   = true
  polis_compat_ignore_encrypted_name_id = true
}
```

- `sp_key = "builtin:polis_compat"` signs requests and decrypts assertions with the Ory Polis key pair. All providers that use it share that key pair, so treat it as temporary. Set up the IdP with the project's certificate, then remove `sp_key`.
- `sign_authn_requests = true` keeps signed requests, because Ory Polis signs every request.
- `polis_compat_ignore_encrypted_name_id = true` identifies users the way Ory Polis does when the IdP encrypts the NameID, so that they keep their identities.

## Important Behaviors

- **`provider_id` cannot be changed** after creation. Changing it forces a new resource.
- **`raw_idp_metadata_xml` is required** unless the provider uses the native engine with `idp_metadata_url`. Ory validates it on every update. An invalid cert or missing binding will reject the patch.
- **Every apply sends the whole provider.** Ory resets each engine setting that the provider leaves out. A setting changed in the Ory Console therefore shows up in the next plan, and applying the plan resets it.
- **Deleting the last provider** resets the entire SAML configuration (`enabled = false`, empty providers). This mirrors the behavior of the `ory_social_provider` resource.

## Import

Import using the provider ID:

```shell
terraform import ory_saml_provider.corporate corporate
```

The `provider_id` is the unique identifier you chose when creating the provider. Import downloads the stored `raw_idp_metadata_xml` and `mapper_url` payloads and writes them to state as `base64://` values. A configuration that encodes the same content with `base64encode()` plans no change. If Ory holds the default mapper, `mapper_url` stays unset. If a download fails, state keeps the storage URL, and the first apply uploads the configured value again.

~> **Upgrading with native providers:** Earlier provider versions did not manage the engine, and every apply moved a provider back to Ory Polis without showing it in the plan. If a provider uses the native engine, the first plan after the upgrade shows `engine` changing to `jackson` and its native settings changing to `null`. Copy `engine` and the settings from the plan into your configuration before you apply.

~> **Upgrading and importing:** Earlier provider versions did not read `mapper_url` when the configuration left it unset. If Ory holds a mapper other than the default and your configuration does not set `mapper_url`, the first plan shows `mapper_url` changing to `null`. The current value is a `base64://` payload or a URL. Applying that plan replaces the mapper with the default mapper. Set `mapper_url` to the current value from the plan to keep the mapper.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `provider_id` (String) Unique identifier for the SAML provider (used in ACS callback URLs).

### Optional

- `additional_acs_urls` (List of String) Up to 10 further ACS URLs that the provider's SAML connection accepts as the Recipient, for example URLs of a proxy in front of Ory. They apply only to a provider on its own ACS URL route, where `polis_route_kind` is `own`. Set an empty list to remove the URLs. Removing the attribute from the configuration keeps the stored list.
- `allowed_digest_algorithms` (List of String) Digest algorithms that the provider accepts for signed SAML messages: `http://www.w3.org/2001/04/xmlenc#sha256` or `http://www.w3.org/2000/09/xmldsig#sha1`. Without a value or with an empty list, every supported algorithm is accepted. Native engine only.
- `allowed_name_id_formats` (List of String) NameID formats that the provider accepts from the IdP, such as `urn:oasis:names:tc:SAML:2.0:nameid-format:persistent`. Without a value or with an empty list, the engine defaults apply: persistent, emailAddress and unspecified. Native engine only.
- `allowed_signature_algorithms` (List of String) Signature algorithms that the provider accepts for signed SAML messages: `http://www.w3.org/2001/04/xmldsig-more#rsa-sha256`, `http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha256` or `http://www.w3.org/2000/09/xmldsig#rsa-sha1`. Without a value or with an empty list, every supported algorithm is accepted. Native engine only.
- `audience_override_base_url` (String) Override the base URL used when computing the SAML SP audience (EntityID). Useful when running Ory behind a custom domain.
- `binding` (String) SAML binding that sends authentication requests to the IdP: `http-post` or `http-redirect`. Without a value, the native engine uses HTTP-Redirect when the IdP metadata lists it, and HTTP-POST otherwise. Native engine only.
- `engine` (String) SAML engine that serves the provider: `jackson`, the default, which is Ory Polis, or `native`, the native Ory Kratos SAML engine. The native engine needs `preview_enable_native_saml_engine` set to true in the project's `ory_project_config`. Attributes described as native engine only need `native`.
- `force_authn` (Boolean) Ask the IdP to authenticate the user again, even if the user has a session at the IdP. Applies to logins that Ory starts, not to IdP-initiated logins. Defaults to false. Native engine only.
- `idp_initiated_login_enabled` (Boolean) Enable IdP-initiated login for this provider. When true, users can start a login from the identity provider's app launcher, and the Polis connection's default redirect URL points at the Ory IdP-initiated login entry point instead of the SAML callback. Defaults to false.
- `idp_metadata_url` (String) HTTPS URL of the IdP's SAML metadata. Ory Kratos fetches and refreshes it, so the IdP can rotate its signing certificate without a configuration change. Set it instead of `raw_idp_metadata_xml`. Ory checks that the host resolves when it saves the provider. Native engine only.
- `label` (String) Human-readable label for the provider, displayed on the login button (e.g., "Sign in with Corporate SSO").
- `mapper_url` (String) Jsonnet mapper URL for mapping SAML attributes to identity traits. Accepts a URL (http/https) or a base64-encoded Jsonnet template prefixed with `base64://`. If not set, a default mapper that extracts email from claims will be used.
- `organization_id` (String) Organization ID to associate this SAML provider with (for B2B SSO).
- `polis_compat_ignore_encrypted_name_id` (Boolean) Leave an encrypted NameID unread and identify the user by the `id` attribute, the `nameidentifier` attribute or the email address, as Ory Polis does. Set it for a provider moved from Ory Polis whose IdP encrypts the NameID, so that its users keep their identities. Defaults to false. Native engine only.
- `project_id` (String) Project ID. If not set, uses provider's project_id.
- `proxy_saml_audience_override` (String) Customer-controlled override of the SAML Audience (EntityID) sent to the identity provider.
- `raw_idp_metadata_xml` (String) SAML IDP metadata XML. Accepts a URL (http/https) or a base64-encoded XML prefixed with `base64://`. The provider needs it to establish trust with the identity provider. Required unless `engine` is `native` and `idp_metadata_url` is set.
- `require_encrypted_assertion` (Boolean) Reject SAML responses whose assertion is not encrypted. Defaults to false. Native engine only.
- `sign_authn_requests` (Boolean) Sign the SAML authentication requests sent to the IdP. Defaults to false. Native engine only.
- `sp_entity_id` (String) SP entity ID of the provider, the audience that its IdP sends. Ory stores the project or organization default when it first saves the provider, and you can set your own value, such as a URN. Removing the attribute from the configuration keeps the stored value. A new or changed `proxy_saml_audience_override` also sets this value.
- `sp_key` (String) Key pair that the provider signs authentication requests with and decrypts assertions with. Without a value, the provider uses the project's key pair. `builtin:polis_compat` selects the Ory Polis key pair, for an IdP that is set up with the Ory Polis certificate, such as a provider moved from Ory Polis. Native engine only.

### Read-Only

- `id` (String) Resource ID (same as provider_id).
- `polis_route_kind` (String) ACS URL route of the provider's SAML connection: `own` for the provider's own route, `/saml/api/oauth/saml/<provider_id>`, or `shared` for the route that the project's providers share. Ory sets it when it creates the connection. A new provider gets its own route while the project's Per-provider SAML ACS URLs setting is on. Null while Ory has stored no route.
