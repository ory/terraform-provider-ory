---
page_title: "ory_identity_schema Resource - ory"
subcategory: ""
description: |-
  Manages an Ory Network identity schema.
---

# ory_identity_schema (Resource)

Manages an Ory Network identity schema.

Identity schemas define the structure of user profiles (traits) using [JSON Schema](https://json-schema.org/). Ory extends standard JSON Schema with `ory.sh/kratos` annotations for configuring credentials, verification, and recovery.

-> **Plan:** Available on all Ory Network plans.

## Important Notes

- **Schemas are immutable**: Identity schemas cannot be modified after creation. Any changes to the schema content or `schema_id` will require Terraform to destroy and recreate the resource.
- **Schemas cannot be deleted**: When this resource is destroyed, the schema remains in Ory but is no longer managed by Terraform. A warning is emitted.
- **Automatic deduplication**: If a schema with identical content already exists in the project, the provider reuses it instead of creating a duplicate. This prevents schema accumulation when running `terraform destroy` followed by `terraform apply`. Deduplication is based on **schema content only**, not the `schema_id`:
  - Two schemas with the **same content** but different `schema_id` values are treated as duplicates (the existing one is reused).
  - Two schemas with **different content** but the same `schema_id` are not duplicates (a new schema is created, since schemas are immutable).
- **Import is not supported**: Existing schemas created via the Ory Console or API cannot be imported into Terraform. To manage an existing schema, recreate it in your Terraform configuration using the same content.
- **Eventual consistency**: After creation, there may be a brief delay before the schema is available for use. The provider handles this with automatic retries.

## Understanding IDs

This resource has two ID-related attributes:

| Attribute | Description |
|-----------|-------------|
| `id` | The API-assigned identifier (may be a hash like `abc123def456...`). Read-only. |
| `schema_id` | Your chosen identifier (e.g., `customer`, `employee_v2`). You define this. |

When you create a schema with `schema_id = "customer"`, Ory may internally store it with a different ID (hash).
The `id` attribute tracks the API's internal ID, while `schema_id` tracks your chosen name.

## Slugs

A slug is a readable, public name for one schema version, such as `customer_v2`. Ory returns it with the schema, for example in `GET /schemas`, and the `ory_identity_schema` and `ory_identity_schemas` data sources return it as `slug`.

```hcl
resource "ory_identity_schema" "customer" {
  schema_id = "customer"
  slug      = "customer_v1"
  schema    = file("${path.module}/schemas/customer.json")
}
```

Ory enforces these rules:

- A slug starts with a lowercase letter, followed by up to 63 lowercase letters, digits, or underscores.
- Once set, a slug can't be changed or removed, and no other identity schema of the project can use it. Changing `slug` on a schema that has one fails with an error from the API. To use a new slug, change the schema content as well, which creates a new schema version, and give that version the new slug.
- A schema without a slug can get one later. The provider adds it in place.

Removing `slug` from the configuration stops managing it, and Ory keeps the slug. A slug set outside Terraform doesn't appear in the plan of a configuration without `slug`.

## Built-in Preset Schemas

New Ory projects come with preset schemas. These cannot be managed by Terraform but can be referenced in `ory_identity` resources:

| Preset | Schema ID | Description |
|--------|-----------|-------------|
| Email | `preset://email` | Email-based login with password, code, webauthn, passkey, and TOTP support |
| Username | `preset://username` | Username-based login (no email recovery) |

## Ory Schema Extensions

Identity schemas use the `ory.sh/kratos` JSON Schema extension to configure authentication behavior:

```json
{
  "ory.sh/kratos": {
    "credentials": {
      "password": { "identifier": true },
      "code": { "identifier": true, "via": "email" },
      "webauthn": { "identifier": true },
      "totp": { "account_name": true },
      "passkey": { "display_name": true }
    },
    "verification": { "via": "email" },
    "recovery": { "via": "email" }
  }
}
```

## Example Usage

```terraform
# Customer identity schema with email and name
resource "ory_identity_schema" "customer" {
  schema_id   = "customer_v1"
  slug        = "customer_v1" # Permanent once set. A new schema version needs a new slug.
  set_default = true
  schema = jsonencode({
    "$id"     = "https://example.com/customer.schema.json"
    "$schema" = "http://json-schema.org/draft-07/schema#"
    title     = "Customer"
    type      = "object"
    properties = {
      traits = {
        type = "object"
        properties = {
          email = {
            type   = "string"
            format = "email"
            title  = "Email Address"
            "ory.sh/kratos" = {
              credentials = {
                password = { identifier = true }
                code     = { identifier = true, via = "email" }
              }
              verification = { via = "email" }
              recovery     = { via = "email" }
            }
          }
          name = {
            type = "object"
            properties = {
              first = {
                type  = "string"
                title = "First Name"
              }
              last = {
                type  = "string"
                title = "Last Name"
              }
            }
          }
          phone = {
            type  = "string"
            title = "Phone Number"
            "ory.sh/kratos" = {
              credentials = {
                code = { identifier = true, via = "sms" }
              }
            }
          }
        }
        required             = ["email"]
        additionalProperties = false
      }
    }
  })
}

output "schema_id" {
  value = ory_identity_schema.customer.id
}
```

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `schema` (String) JSON Schema definition for the identity traits (JSON string).
- `schema_id` (String) Unique identifier for the schema (e.g., 'user', 'employee').

### Optional

- `project_id` (String) Project ID. If not set, uses provider's project_id.
- `set_default` (Boolean) Set this schema as the project's default schema.
- `slug` (String) Readable, public name for this schema version, such as `customer_v2`. It starts with a lowercase letter, followed by up to 63 lowercase letters, digits, or underscores. Once set, the slug can't be changed or removed, and no other identity schema of the project can use it. To use another slug, change the schema content, which creates a new schema version. Removing the attribute from the configuration stops managing the slug and leaves it in place.

### Read-Only

- `id` (String) Resource ID.
