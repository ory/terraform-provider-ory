---
page_title: "ory_rules_hook Resource - ory"
subcategory: ""
description: |-
  Manages the rules hook of one hook list in an Ory Network project.
---

# ory_rules_hook (Resource)

Manages the rules hook of one hook list in an Ory Network project. A rule is a condition written in the [Common Expression Language (CEL)](https://cel.dev) and an action. When a rule matches, Ory blocks the self-service flow or, at login, requires a second factor. Ory evaluates the rules inside the flow, so you do not need a webhook whose only job is to allow or deny the request.

-> **Plan:** The rules hook needs an Ory Network Enterprise plan. On other plans, the API rejects a new or changed rule with HTTP 403. A project that loses the plan keeps its rules hooks, and Terraform can still delete them.

For the variables that a condition can read and for complete examples, see [Block flows and require a second factor with rules](https://www.ory.com/docs/network/kratos/rules-hook) in the Ory documentation.

## Example Usage

```terraform
# Block registrations from some countries before the flow starts.
resource "ory_rules_hook" "registration_geo" {
  flow   = "registration"
  timing = "before"

  rules = [
    {
      id        = "geo"
      condition = "request.location.country in ['AQ', 'BV']"
      action    = "block"
      reason    = "'Registrations from ' + request.location.country + ' are not possible.'"
    },
  ]
}

# Require a second factor for logins from anonymizing networks. A rules hook
# at login after runs only for its method, so add one for every method.
resource "ory_rules_hook" "login_step_up" {
  for_each = toset(["password", "code", "oidc", "passkey"])

  flow        = "login"
  timing      = "after"
  auth_method = each.key

  rules = [
    {
      id        = "anonymizer-step-up"
      condition = "size(request.ip_labels) > 0"
      action    = "require_aal2"
    },
  ]
}
```

## Positions

Each `ory_rules_hook` manages the rules hook of one hook list. A hook list holds at most one rules hook, and a rules hook holds 1 to 5 rules. The position decides which variables the rules can read and which actions they can take.

| `flow` | `timing` | `auth_method` | Rules can read | Actions |
|---|---|---|---|---|
| `login` | `before` | not set | `request` | `block` |
| `login` | `submit` | not set | `request`, `submission` | `block` |
| `login` | `after` | required | `request`, `identity`, `session` | `block`, `require_aal2` |
| `registration` | `before` | not set | `request` | `block` |
| `registration` | `after` | required | `request`, `identity` | `block` |
| `settings` | `after` | required | `request`, `identity`, `session` | `block` |
| `recovery` | `before` | not set | `request` | `block` |
| `recovery` | `after` | not set | `request`, `identity` | `block` |
| `verification` | `before` | not set | `request` | `block` |

Ory does not run a rules hook at login `failure`, settings `before` or verification `after`, and the plan rejects these positions.

At timing `after` on the login, registration and settings flows, a rules hook runs only in the hook list of its method. A rules hook for `password` does not check a login with a passkey. Add a rules hook for every method that your users can use, for example with `for_each` as in the example above.

Put location and IP rules at login `before` or `submit`. A rule at login `after` runs only after the user entered a correct password, so a block there tells the user that the password was right.

## Rules

Ory evaluates the rules of a hook in order. The first rule that matches with action `block` stops the flow, and the rules after it do not run. If no rule blocks and a `require_aal2` rule matches, the login must reach AAL2.

The plan checks the rule IDs, the actions and the positions. Ory checks the CEL expressions when it saves the hook: the condition must compile and evaluate to a bool, and the reason must evaluate to a string. A failed check shows as an API error that names the hook list and the rule, for example:

```
kratos_selfservice_flows_login_before: rules[0] (step-up): the action "require_aal2" is not allowed at login.before
```

A rule fails when Ory cannot evaluate its condition at runtime, for example for a trait that an identity does not have. Rules fail closed: if a rule fails and no rule blocks, the flow fails with HTTP 500. Check that a field exists with `has()` before you read it.

## Hook Order

The provider adds a new rules hook to the start of its hook list, as the Ory Console does. The hooks before a rules hook have already run when a rule blocks the flow, and the block does not undo them. A rules hook keeps its place when you change its rules.

- At login `after`, Ory runs the global `selfservice.flows.login.after.hooks` only for a method whose own hook list is empty. A rules hook in the list of a method therefore stops the global hooks for that method. Copy the global hooks into the method's list if you use them.
- At settings `after`, the rules hook must come before `verify_new_address`. `ory_project_config` adds `verify_new_address` to the start of the profile hook list when `selfservice_flows_settings_after_profile_hook_verify_new_address` changes to `true`. If you turn it on while a rules hook exists, run `terraform apply -replace` on the `ory_rules_hook` to move the rules hook back to the start.
- At recovery `after`, the rules hook must come before `revoke_active_sessions`, or a blocked recovery still revokes the other sessions of the user. `ory_project_config` adds `revoke_active_sessions` to the start of the recovery hook list when `selfservice_flows_recovery_after_hook_revoke_active_sessions` changes to `true`. If you turn it on while a rules hook exists, run `terraform apply -replace` on the `ory_rules_hook` to move the rules hook back to the start.

## Import

Import a rules hook with `project_id:flow:timing`, or with `project_id:flow:after:auth_method` for timing `after` on the login, registration and settings flows:

```shell
terraform import ory_rules_hook.registration_geo <project-id>:registration:before
terraform import 'ory_rules_hook.login_step_up["password"]' <project-id>:login:after:password
```

Create fails with `Rules Hook Already Exists` when the hook list already has a rules hook, for example one created in the Ory Console. Import that hook instead.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `flow` (String) Self-service flow: `login`, `registration`, `settings`, `recovery` or `verification`.
- `rules` (Attributes List) Rules that Ory evaluates in order, 1 to 5. The first rule that matches with action `block` stops the flow, and the rules after it do not run. (see [below for nested schema](#nestedatt--rules))
- `timing` (String) When the rules run: `before`, `submit` or `after`. The flows support these timings: login `before`, `submit` and `after`; registration `before` and `after`; settings `after`; recovery `before` and `after`; verification `before`.

### Optional

- `auth_method` (String) Method whose hook list holds the rules hook, such as `password` or `passkey`. Required for timing `after` on the login, registration and settings flows, where the rules run only in the hook list of a method. Not allowed anywhere else. The rules check only logins, registrations or settings changes with this method, so add a rules hook for every method your users can use.
- `project_id` (String) Project ID. If not set, uses the provider's project_id.

### Read-Only

- `id` (String) Resource ID: project_id:flow:timing, followed by :auth_method for a method's hook list.

<a id="nestedatt--rules"></a>
### Nested Schema for `rules`

Required:

- `action` (String) What a match does: `block` stops the flow, and `require_aal2` makes the login session reach AAL2. `require_aal2` is allowed only at login `after`.
- `condition` (String) CEL expression that evaluates to a bool, up to 512 characters. The rule matches when it is true. Ory checks that the expression compiles when it saves the hook.
- `id` (String) Rule ID, unique in the hook. Up to 64 lowercase letters, digits, `-` and `_`, starting with a letter or a digit. Logs, events and error messages name the rule by it.

Optional:

- `reason` (String) CEL expression that evaluates to the message the user sees when the rule blocks the flow, up to 512 characters. Only allowed with action `block`. Without it, the user sees `This request was blocked.`
