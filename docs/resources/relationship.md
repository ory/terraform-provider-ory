---
page_title: "ory_relationship Resource - ory"
subcategory: ""
description: |-
  Manages an Ory Keto relationship tuple for fine-grained authorization.
---

# ory_relationship (Resource)

Manages an Ory Keto relationship tuple for fine-grained authorization.

Relationships are the foundation of Ory Permissions (Keto), which implements [Google's Zanzibar](https://research.google/pubs/pub48190/) authorization model. They define who (subject) has what relation to which resource (object) in a namespace.

-> **Plan:** Available on all Ory Network plans. Requires Ory Permissions (Keto) namespaces to be configured.

## Prerequisites

~> **Important:** You must configure Keto namespaces via `ory_project_config` **before** creating relationships. If a namespace is not configured, the API returns HTTP 404 with the reason `Unknown namespace with name "<namespace>".`

```terraform
resource "ory_project_config" "main" {
  keto_namespaces = ["documents", "folders", "groups", "users"]
}

resource "ory_relationship" "example" {
  namespace             = "documents"
  object                = "doc-123"
  relation              = "viewer"
  subject_set_namespace = "users"
  subject_set_object    = "user-456"
  subject_set_relation  = ""

  depends_on = [ory_project_config.main]
}
```

## Relationship Tuple Structure

A relationship tuple consists of:
- **namespace**: The type of resource (e.g., `documents`, `folders`) — must be configured in `keto_namespaces`
- **object**: The specific resource ID
- **relation**: The type of relationship (e.g., `viewer`, `editor`, `owner`)
- **subject**: Either another relationship tuple (`subject_set_*`) or a subject ID (`subject_id`)

~> **Note:** `subject_id` and `subject_set_*` attributes are mutually exclusive. You must set either `subject_id` or all three `subject_set_*` attributes, but not both.

## Subjects and Keto Strict Mode

Write a user as a subject set with an empty relation, as in the Prerequisites example. Keto prints this subject as `users:user-456`. This form works on every project.

`subject_id` works only on a project with Keto strict mode off. New projects have strict mode on, and it cannot be turned off. See `keto_feature_flags_strict_mode` in `ory_project_config`. On a project with strict mode on, the API rejects `subject_id` with HTTP 400 `subject_id is not supported; please migrate to subject sets`.

On a project with strict mode off, a subject ID can be any string:

```terraform
resource "ory_relationship" "subject_id" {
  namespace  = "documents"
  object     = "doc-123"
  relation   = "viewer"
  subject_id = "user-456"
}
```

## Example Usage

```terraform
# Prerequisite: configure Keto namespaces first
resource "ory_project_config" "main" {
  keto_namespaces = ["documents", "folders", "groups", "projects", "users"]
}

# Direct user permission: user-123 can view doc-456.
# A user is a subject set with an empty relation.
resource "ory_relationship" "user_view_doc" {
  namespace             = "documents"
  object                = "doc-456"
  relation              = "viewer"
  subject_set_namespace = "users"
  subject_set_object    = "user-123"
  subject_set_relation  = ""

  depends_on = [ory_project_config.main]
}

# User is member of a group
resource "ory_relationship" "user_in_group" {
  namespace             = "groups"
  object                = "engineering"
  relation              = "member"
  subject_set_namespace = "users"
  subject_set_object    = "user-123"
  subject_set_relation  = ""
}

# Group members can edit project (subject set)
resource "ory_relationship" "group_edit_project" {
  namespace             = "projects"
  object                = "project-abc"
  relation              = "editor"
  subject_set_namespace = "groups"
  subject_set_object    = "engineering"
  subject_set_relation  = "member"
}

# Hierarchical permissions: folder viewers can view documents in folder
resource "ory_relationship" "folder_viewer_inheritance" {
  namespace             = "documents"
  object                = "doc-789"
  relation              = "viewer"
  subject_set_namespace = "folders"
  subject_set_object    = "folder-123"
  subject_set_relation  = "viewer"
}

# Complete RBAC example
locals {
  users = {
    alice = "user-alice"
    bob   = "user-bob"
  }

  docs = {
    public  = "public-doc"
    private = "private-doc"
  }
}

# Alice owns the private doc
resource "ory_relationship" "alice_owns_private" {
  namespace             = "documents"
  object                = local.docs.private
  relation              = "owner"
  subject_set_namespace = "users"
  subject_set_object    = local.users.alice
  subject_set_relation  = ""
}

# Bob can view the public doc
resource "ory_relationship" "bob_views_public" {
  namespace             = "documents"
  object                = local.docs.public
  relation              = "viewer"
  subject_set_namespace = "users"
  subject_set_object    = local.users.bob
  subject_set_relation  = ""
}
```

## Important Behaviors

- **Relationships are immutable.** A change to `namespace`, `object`, `relation`, `subject_id`, or a `subject_set_*` attribute forces a new resource. Terraform destroys the relationship and creates the new one.
- **A change to `project_slug` or `project_api_key` alone is an in-place update.** These attributes select the credentials, not the relationship. The provider writes the new values to state and does not call the API. Use this to rotate a project API key, or to move the credentials between the resource and the provider.
- **All three `subject_set_*` fields must be set together.** Setting only `subject_set_namespace` without `subject_set_object` and `subject_set_relation` will produce an error.

## Resource-Level Credentials

When creating relationships in the same `terraform apply` as the project they belong to, use `project_slug` and `project_api_key` to pass credentials directly to the resource:

```hcl
resource "ory_relationship" "user_can_view" {
  project_slug    = ory_project.main.slug
  project_api_key = ory_project_api_key.main.value

  namespace             = "documents"
  object                = "doc-123"
  relation              = "viewer"
  subject_set_namespace = "users"
  subject_set_object    = "user-456"
  subject_set_relation  = ""
}
```

This also enables `for_each` across multiple projects without provider aliases.

## Import

Import using Zanzibar-style tuple notation. The import ID has the same format as the `id` attribute:

```shell
# Subject set (inherited permission)
terraform import ory_relationship.example "namespace:object#relation@subject_namespace:subject_object#subject_relation"

# Subject ID
terraform import ory_relationship.example "namespace:object#relation@subject_id"
```

The provider reads the import ID with these rules:

- The relation ends at the first `@` after the first `#`. The rest of the ID is the subject, so a subject ID can contain `@`, for example an email address.
- A subject is a subject set when its first `#` follows its first `:`. Every other subject is a subject ID, so a subject ID can contain `:`.
- The ID of a subject set with an empty relation ends in `#`, for example `users:user-456#`. Keto prints this subject as `users:user-456`. Add the `#`, because the provider reads `users:user-456` as a subject ID.

### Examples

```shell
# The user user-456, a subject set with an empty relation, is a viewer of doc-123
terraform import ory_relationship.example "documents:doc-123#viewer@users:user-456#"

# editors of folder-789 are viewers of doc-123
terraform import ory_relationship.editors_can_view "documents:doc-123#viewer@folders:folder-789#editor"

# The subject ID alice@example.com is a viewer of doc-123
terraform import ory_relationship.subject_id "documents:doc-123#viewer@alice@example.com"
```

## API Details

This resource manages Keto relationship tuples via the `/admin/relation-tuples` API endpoint. Authentication requires a **Project API Key** (`ory_pat_...`).

For debugging, you can interact with the API directly:

```shell
# List relationships in a namespace
curl -s -H "Authorization: Bearer $ORY_PROJECT_API_KEY" \
  "https://${ORY_PROJECT_SLUG}.projects.oryapis.com/admin/relation-tuples?namespace=${NAMESPACE}"

# Check a specific permission of a user, a subject set with an empty relation
curl -s -H "Authorization: Bearer $ORY_PROJECT_API_KEY" \
  "https://${ORY_PROJECT_SLUG}.projects.oryapis.com/relation-tuples/check?namespace=${NAMESPACE}&object=${OBJECT}&relation=${RELATION}&subject_set.namespace=users&subject_set.object=${USER_ID}&subject_set.relation="
```

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `namespace` (String) The namespace of the relationship (e.g., 'documents', 'folders').
- `object` (String) The object ID in the namespace.
- `relation` (String) The relation type (e.g., 'viewer', 'editor', 'owner').

### Optional

- `project_api_key` (String, Sensitive) Project API key for API access. Use this to pass credentials at the resource level when the provider is configured before the project exists (e.g., creating a project and relationship in the same apply). Overrides the provider-level project_api_key.
- `project_slug` (String) Project slug for API access. Use this to pass credentials at the resource level when the provider is configured before the project exists (e.g., creating a project and relationship in the same apply). Overrides the provider-level project_slug.
- `subject_id` (String) The subject ID, for example a user ID. Mutually exclusive with subject_set_* attributes. A project with Keto strict mode on rejects subject_id, and new projects have strict mode on. On such a project, write a user as a subject set with an empty subject_set_relation.
- `subject_set_namespace` (String) The namespace for a subject set. Use with subject_set_object and subject_set_relation.
- `subject_set_object` (String) The object ID for a subject set.
- `subject_set_relation` (String) The relation for a subject set. An empty string makes the subject the object itself, for example the user alice in the users namespace.

### Read-Only

- `id` (String) Internal Terraform ID (composite of namespace:object#relation@subject).
