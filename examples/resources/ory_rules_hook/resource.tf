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
