//go:build acceptance

package projectconfig_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	ory "github.com/ory/client-go"
	"github.com/stretchr/testify/require"

	"github.com/ory/terraform-provider-ory/internal/acctest"
	"github.com/ory/terraform-provider-ory/internal/testutil"
)

// TestAccProjectConfigResource_smtpConnectionURIWriteOnlyArgument verifies the
// native write-only argument smtp_connection_uri_wo: the value is sent to the API
// but never written to Terraform state, and bumping smtp_connection_uri_wo_version
// rotates it. This is distinct from smtp_connection_uri, which is not read back
// but is still stored in state. Write-only arguments require Terraform 1.11+.
func TestAccProjectConfigResource_smtpConnectionURIWriteOnlyArgument(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck: func() { acctest.AccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/smtp_connection_uri_wo.tf.tmpl", map[string]string{
					"SMTPURI": "smtp://tf-acc-wo:not-a-real-secret@smtp.example.com:587",
					"Version": "1",
				}),
				Check: resource.TestCheckResourceAttr("ory_project_config.test", "smtp_connection_uri_wo_version", "1"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("ory_project_config.test", tfjsonpath.New("smtp_connection_uri_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue("ory_project_config.test", tfjsonpath.New("smtp_connection_uri"), knownvalue.Null()),
				},
			},
			// Rotate the secret via the version trigger.
			{
				Config: acctest.LoadTestConfig(t, "testdata/smtp_connection_uri_wo.tf.tmpl", map[string]string{
					"SMTPURI": "smtps://tf-acc-wo:also-not-real@smtp.example.com:465",
					"Version": "2",
				}),
				Check: resource.TestCheckResourceAttr("ory_project_config.test", "smtp_connection_uri_wo_version", "2"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("ory_project_config.test", tfjsonpath.New("smtp_connection_uri_wo"), knownvalue.Null()),
				},
			},
			// Idempotency.
			{
				Config: acctest.LoadTestConfig(t, "testdata/smtp_connection_uri_wo.tf.tmpl", map[string]string{
					"SMTPURI": "smtps://tf-acc-wo:also-not-real@smtp.example.com:465",
					"Version": "2",
				}),
				PlanOnly: true,
			},
		},
	})
}

// minPasswordLengthPath is where ory_project_config writes
// selfservice_methods_password_config_min_password_length, which
// testdata/basic.tf.tmpl sets to 10.
const minPasswordLengthPath = "/services/identity/config/selfservice/methods/password/config/min_password_length"

// checkConfigSurvivesDestroy asserts the value this test wrote is still stored
// after destroy. ory_project_config has an intentional no-op Delete: a project's
// configuration cannot be deleted, only changed. Pinning that means a change that
// starts really deleting, or that starts resetting the config to defaults, fails
// here instead of silently reverting a user's project on `terraform destroy`.
//
// The assertion is on the value this test set rather than on a parent node
// existing, because the parent nodes are populated by defaults on every project
// and would survive a reset that wiped everything this test configured.
// See issue #333.
func checkConfigSurvivesDestroy(t *testing.T, wantMinPasswordLength float64) resource.TestCheckFunc {
	return func(*terraform.State) error {
		return acctest.Eventually(func() error {
			projectID := acctest.GetTestProject(t).ID
			value, ok, err := acctest.ProjectConfigValue(t, projectID, minPasswordLengthPath)
			if err != nil {
				return fmt.Errorf("could not read project %s after destroy: %w", projectID, err)
			}
			if !ok {
				return fmt.Errorf("destroy removed %s from project %s", minPasswordLengthPath, projectID)
			}
			// JSON numbers decode to float64.
			if got, _ := value.(float64); got != wantMinPasswordLength {
				return fmt.Errorf("%s is %v after destroy, want %v",
					minPasswordLengthPath, value, wantMinPasswordLength)
			}
			return nil
		})
	}
}

func TestAccProjectConfigResource_basic(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		CheckDestroy:             checkConfigSurvivesDestroy(t, 10),
		Steps: []resource.TestStep{
			// Create and Read
			{
				Config: acctest.LoadTestConfig(t, "testdata/basic.tf.tmpl", map[string]string{"AppURL": testutil.ExampleAppURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "cors_enabled", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_password_config_min_password_length", "10"),
				),
			},
			// ImportState - after import, Read only refreshes fields that are
			// non-null in state. Since import only sets id/project_id, config
			// fields won't be populated until the user runs terraform apply.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"cors_enabled", "cors_origins", "selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
			// Selected-field import must recover the configured scalars and
			// the origins list.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: selectedImportID("cors_enabled,cors_origins,selfservice_methods_password_config_min_password_length"),
				// smtp_connection_uri is write-only.
				ImportStateVerifyIgnore: []string{"smtp_connection_uri"},
			},
		},
	})
}

// selectedImportID builds the "<project-id>:field,field" import ID for the
// project config under test.
func selectedImportID(fields string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources["ory_project_config.test"]
		if !ok {
			return "", fmt.Errorf("ory_project_config.test not in state")
		}
		return rs.Primary.ID + ":" + fields, nil
	}
}

// TestAccProjectConfigResource_smtpConnectionURIWriteOnly verifies that
// smtp_connection_uri can be created and updated, and that it never produces a
// perpetual diff even though the Ory API does not return it in project-config
// responses (it is a write-only secret). The terraform-plugin-testing framework
// runs a plan after each apply and fails the step on a non-empty plan, so each
// step also asserts idempotency — the read path must not clobber the configured
// value with an empty or masked value returned by the API.
func TestAccProjectConfigResource_smtpConnectionURIWriteOnly(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create with the connection URI set (STARTTLS on 587).
			{
				Config: acctest.LoadTestConfig(t, "testdata/smtp_write_only.tf.tmpl", map[string]string{
					"SMTPURI": "smtp://tf-acc-test:not-a-real-secret@smtp.example.com:587",
				}),
				Check: resource.TestCheckResourceAttr("ory_project_config.test", "smtp_connection_uri",
					"smtp://tf-acc-test:not-a-real-secret@smtp.example.com:587"),
			},
			// Update the secret (implicit TLS on 465). A successful no-diff plan after
			// this apply confirms the update was applied and not re-read as a diff.
			{
				Config: acctest.LoadTestConfig(t, "testdata/smtp_write_only.tf.tmpl", map[string]string{
					"SMTPURI": "smtps://tf-acc-test:also-not-real@smtp.example.com:465",
				}),
				Check: resource.TestCheckResourceAttr("ory_project_config.test", "smtp_connection_uri",
					"smtps://tf-acc-test:also-not-real@smtp.example.com:465"),
			},
		},
	})
}

func TestAccProjectConfigResource_hydraConfig(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/hydra_config.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_ttl_access_token", "1h0m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_ttl_refresh_token", "720h0m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_ttl_auth_code", "30m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_ttl_id_token", "1h0m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_ttl_login_consent_request", "30m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_strategies_access_token", "jwt"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_strategies_jwt_scope_claim", "list"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_strategies_scope", "wildcard"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_pkce_enforced", "false"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_pkce_enforced_for_public_clients", "false"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_allowed_top_level_claims.#", "2"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_mirror_top_level_claims", "false"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_urls_login", "https://example.com/login"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_urls_consent", "https://example.com/consent"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_urls_logout", "https://example.com/logout"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_urls_error", "https://example.com/error"),
				),
			},
		},
	})
}

func TestAccProjectConfigResource_oauth2Cookies(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create with Strict mode
			{
				Config: acctest.LoadTestConfig(t, "testdata/oauth2_cookies.tf.tmpl", map[string]string{
					"SameSiteMode":     "Strict",
					"LegacyWorkaround": "false",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_serve_cookies_same_site_mode", "Strict"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_serve_cookies_same_site_legacy_workaround", "false"),
				),
			},
			// Update to Lax with legacy workaround
			{
				Config: acctest.LoadTestConfig(t, "testdata/oauth2_cookies.tf.tmpl", map[string]string{
					"SameSiteMode":     "Lax",
					"LegacyWorkaround": "true",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_serve_cookies_same_site_mode", "Lax"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_serve_cookies_same_site_legacy_workaround", "true"),
				),
			},
			// Verify no perpetual diff
			{
				Config: acctest.LoadTestConfig(t, "testdata/oauth2_cookies.tf.tmpl", map[string]string{
					"SameSiteMode":     "Lax",
					"LegacyWorkaround": "true",
				}),
				PlanOnly: true,
			},
		},
	})
}

func TestAccProjectConfigResource_oauth2IssuerURL(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/oauth2_issuer.tf.tmpl", map[string]string{
					"IssuerURL": "https://auth.example.com",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_urls_self_issuer", "https://auth.example.com"),
				),
			},
			// ImportState
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"oauth2_urls_self_issuer",
					"cors_enabled", "selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
		},
	})
}

func TestAccProjectConfigResource_sessionEarliestPossibleExtend(t *testing.T) {
	createData := map[string]string{
		"Lifespan":               "720h0m0s",
		"EarliestPossibleExtend": "24h",
	}
	updateData := map[string]string{
		"Lifespan":               "720h0m0s",
		"EarliestPossibleExtend": "1h",
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create
			{
				Config: acctest.LoadTestConfig(t, "testdata/session_extend.tf.tmpl", createData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "session_lifespan", "720h0m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "session_earliest_possible_extend", "24h"),
				),
			},
			// ImportState — import only sets id/project_id; Read only refreshes
			// fields that are non-null in state, so config attributes won't be
			// populated until apply.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"session_lifespan", "session_earliest_possible_extend",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
			// Update
			{
				Config: acctest.LoadTestConfig(t, "testdata/session_extend.tf.tmpl", updateData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "session_earliest_possible_extend", "1h"),
				),
			},
			// Verify no perpetual diff
			{
				Config:   acctest.LoadTestConfig(t, "testdata/session_extend.tf.tmpl", updateData),
				PlanOnly: true,
			},
		},
	})
}

func TestAccProjectConfigResource_mfaPolicy(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/mfa.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_totp_enabled", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_totp_config_issuer", "TerraformTest"),
				),
			},
		},
	})
}

func TestAccProjectConfigResource_codeMFA(t *testing.T) {
	// max_submissions is here to cover the corrected patch path. The spec's
	// governs description points at selfservice.methods.code.max_submissions,
	// which the API accepts and discards; the value only sticks under
	// selfservice.methods.code.config.max_submissions. The PlanOnly steps are
	// what prove it, since a discarded value would refresh to null and show a
	// diff forever.
	//
	// The code length and alphabet are created with non-default values and
	// updated to the Kratos defaults, 6 and "digits". Destroy leaves the config
	// in place, so this keeps the default code format on the shared project.
	createData := map[string]string{"CodeMFAEnabled": "true", "MaxSubmissions": "5", "CodeLength": "12", "CodeAlphabet": "alphanumeric"}
	updateData := map[string]string{"CodeMFAEnabled": "false", "MaxSubmissions": "3", "CodeLength": "6", "CodeAlphabet": "digits"}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create with code MFA enabled
			{
				Config: acctest.LoadTestConfig(t, "testdata/code_mfa.tf.tmpl", createData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_enabled", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_mfa_enabled", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_config_max_submissions", "5"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_config_length", "12"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_config_alphabet", "alphanumeric"),
				),
			},
			// Verify no perpetual diff on create
			{
				Config:             acctest.LoadTestConfig(t, "testdata/code_mfa.tf.tmpl", createData),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			// ImportState — config fields are ignored because import only sets
			// id/project_id; Read only refreshes fields that are non-null in
			// state, so config attributes won't be populated until apply.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"selfservice_methods_code_enabled", "selfservice_methods_code_mfa_enabled",
					"selfservice_methods_code_config_max_submissions",
					"selfservice_methods_code_config_length", "selfservice_methods_code_config_alphabet",
					"cors_enabled", "selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
			// The selected-field import must recover the values the API
			// stores, including the code length and alphabet.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: selectedImportID("selfservice_methods_code_enabled,selfservice_methods_code_mfa_enabled," +
					"selfservice_methods_code_config_max_submissions,selfservice_methods_code_config_length,selfservice_methods_code_config_alphabet"),
				ImportStateVerifyIgnore: []string{"cors_enabled", "selfservice_methods_password_config_min_password_length", "smtp_connection_uri"},
			},
			// Update to disabled
			{
				Config: acctest.LoadTestConfig(t, "testdata/code_mfa.tf.tmpl", updateData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_enabled", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_mfa_enabled", "false"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_config_max_submissions", "3"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_config_length", "6"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_config_alphabet", "digits"),
				),
			},
			// Verify no perpetual diff
			{
				Config:             acctest.LoadTestConfig(t, "testdata/code_mfa.tf.tmpl", updateData),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
		},
	})
}

// TestAccProjectConfigResource_codeChannelsPerFactor covers the per-factor code
// channels from spec v1.22.101. With passwordless login and MFA both on, Ory
// requires one factor to send codes by email and the other by SMS. The test
// creates that setup, imports it, swaps the channels, sees Ory reject email for
// both factors, and resets. Every apply step also proves that a refresh and a
// new plan show no diff. Destroy leaves the config in place, so the last step
// turns both factors off and restores the default channel, "any".
func TestAccProjectConfigResource_codeChannelsPerFactor(t *testing.T) {
	const name = "ory_project_config.test"
	config := func(passwordlessEnabled, passwordlessVia, mfaEnabled, mfaVia string) string {
		return acctest.LoadTestConfig(t, "testdata/code_channels.tf.tmpl", map[string]string{
			"PasswordlessEnabled": passwordlessEnabled, "PasswordlessVia": passwordlessVia,
			"MFAEnabled": mfaEnabled, "MFAVia": mfaVia,
		})
	}
	apply := func(passwordlessEnabled, passwordlessVia, mfaEnabled, mfaVia string) resource.TestStep {
		return resource.TestStep{
			Config: config(passwordlessEnabled, passwordlessVia, mfaEnabled, mfaVia),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(name, "selfservice_methods_code_passwordless_enabled", passwordlessEnabled),
				resource.TestCheckResourceAttr(name, "selfservice_methods_code_passwordless_via", passwordlessVia),
				resource.TestCheckResourceAttr(name, "selfservice_methods_code_mfa_enabled", mfaEnabled),
				resource.TestCheckResourceAttr(name, "selfservice_methods_code_mfa_via", mfaVia),
			),
		}
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			apply("true", "email", "true", "sms"),
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: selectedImportID("selfservice_methods_code_enabled,selfservice_methods_code_passwordless_enabled," +
					"selfservice_methods_code_passwordless_via,selfservice_methods_code_mfa_enabled,selfservice_methods_code_mfa_via"),
				ImportStateVerifyIgnore: []string{"cors_enabled", "selfservice_methods_password_config_min_password_length", "smtp_connection_uri"},
			},
			apply("true", "sms", "true", "email"),
			{
				Config:      config("true", "email", "true", "email"),
				ExpectError: regexp.MustCompile(`value\s+must\s+be\s+\\?"sms`),
			},
			apply("false", "any", "false", "any"),
		},
	})
}

func TestAccProjectConfigResource_oidc(t *testing.T) {
	acctest.RequireSocialProviderTests(t)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/oidc.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_oidc_enabled", "true"),
				),
			},
		},
	})
}

// TestAccProjectConfigResource_oidcAutoLinkPolicy covers create, import, update
// and idempotency for the OIDC auto-link policy toggle.
//
// Note: the auto-link policy is a plan-gated feature. Setting it to true on a
// project whose subscription plan does not include the "Auto Link Policy"
// feature is rejected by the Ory API with a 403 feature_not_available. The
// provider surfaces that feature name, reason, and request ID via wrapAPIError
// (see internal/client) instead of a bare "403 Forbidden". This test requires a
// project on a plan that includes the feature.
func TestAccProjectConfigResource_oidcAutoLinkPolicy(t *testing.T) {
	// Enabling the auto-link policy requires the enterprise use_auto_link
	// entitlement; without it the API returns 403 feature_not_available, so this
	// test only runs when ORY_AUTO_LINK_TESTS_ENABLED=true against an entitled
	// project.
	acctest.RequireAutoLinkTests(t)

	enabled := map[string]string{"EnableAutoLink": "true"}
	disabled := map[string]string{"EnableAutoLink": "false"}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create with the auto-link policy enabled.
			{
				Config: acctest.LoadTestConfig(t, "testdata/oidc_auto_link_policy.tf.tmpl", enabled),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_oidc_enabled", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_oidc_enable_auto_link_policy", "true"),
				),
			},
			// ImportState — import only sets id/project_id, so configured
			// attributes (and computed defaults like cors_enabled) are not
			// repopulated until apply and must be ignored here.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"selfservice_methods_oidc_enabled",
					"selfservice_methods_oidc_enable_auto_link_policy",
					"cors_enabled",
				},
			},
			// Update — toggle the auto-link policy back off.
			{
				Config: acctest.LoadTestConfig(t, "testdata/oidc_auto_link_policy.tf.tmpl", disabled),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_oidc_enable_auto_link_policy", "false"),
				),
			},
			// Verify no perpetual diff.
			{
				Config:   acctest.LoadTestConfig(t, "testdata/oidc_auto_link_policy.tf.tmpl", disabled),
				PlanOnly: true,
			},
		},
	})
}

func TestAccProjectConfigResource_accountExperience(t *testing.T) {
	// Two distinct 1x1 PNGs (red and blue pixels) so the update step changes
	// the image content hash.
	logoRed := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg=="
	logoBlue := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNgYPj/HwADAgH/5ncLrgAAAABJRU5ErkJggg=="

	createData := map[string]string{
		"LogoLight":    logoRed,
		"LogoDark":     logoBlue,
		"FaviconLight": logoRed,
		"FaviconDark":  logoBlue,
		"BrandColor":   "#0066ff",
	}
	updateData := map[string]string{
		"LogoLight":    logoBlue,
		"LogoDark":     logoRed,
		"FaviconLight": logoRed,
		"FaviconDark":  logoBlue,
		"BrandColor":   "#22cc88",
	}

	acctest.RunTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Step 1: Create with branding configured. Regression for issue
			// #250: the logo previously failed to apply (silently ignored
			// config key) and theme variables returned HTTP 500 (string sent
			// where the API expects a map of color tokens).
			{
				Config: acctest.LoadTestConfig(t, "testdata/account_experience.tf.tmpl", createData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_default_locale", "en"),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_logo_light", logoRed),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_logo_dark", logoBlue),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_favicon_light", logoRed),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_favicon_dark", logoBlue),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_theme_variables_light.ax_background_default", "#fafafa"),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_theme_variables_light.brand_500", "#0066ff"),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_theme_variables_dark.ax_background_default", "#0a0a0a"),
				),
			},
			// Step 2: No perpetual diff — the API stores the image at a
			// content-addressed storage URL; the provider must match it
			// against the configured data URI by content hash.
			{
				Config:   acctest.LoadTestConfig(t, "testdata/account_experience.tf.tmpl", createData),
				PlanOnly: true,
			},
			// Step 3: Update the logo image and a theme color.
			{
				Config: acctest.LoadTestConfig(t, "testdata/account_experience.tf.tmpl", updateData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_logo_light", logoBlue),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_logo_dark", logoRed),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_favicon_light", logoRed),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_favicon_dark", logoBlue),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_theme_variables_light.brand_500", "#22cc88"),
				),
			},
			// Step 4: No perpetual diff after the update.
			{
				Config:   acctest.LoadTestConfig(t, "testdata/account_experience.tf.tmpl", updateData),
				PlanOnly: true,
			},
			// Step 5: ImportState — import only sets id/project_id, so config
			// fields stay null until the next apply and are ignored.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"account_experience_default_locale",
					"account_experience_logo_light",
					"account_experience_logo_dark",
					"account_experience_favicon_light",
					"account_experience_favicon_dark",
					"account_experience_theme_variables_light",
					"account_experience_theme_variables_dark",
					"cors_enabled",
					"smtp_connection_uri",
				},
			},
			// Step 6: Clear all branding again (also restores the shared
			// test project to its pre-test state).
			{
				Config: acctest.LoadTestConfig(t, "testdata/account_experience_cleared.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_logo_light", ""),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_logo_dark", ""),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_favicon_light", ""),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_favicon_dark", ""),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_theme_variables_light.%", "0"),
					resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_theme_variables_dark.%", "0"),
				),
			},
			// Step 7: Cleared values round-trip without drift.
			{
				Config:   acctest.LoadTestConfig(t, "testdata/account_experience_cleared.tf.tmpl", nil),
				PlanOnly: true,
			},
		},
	})
}

// TestAccProjectConfigResource_accountExperienceIndexRoute covers the index
// route and the "Last used" badge toggle from spec v1.22.94. Every apply step
// also proves that a refresh and a new plan show no diff. The last step
// restores the server defaults: an empty mode and URL, which the API reports
// back as empty strings, and the badge off. Destroy leaves the config in place,
// so this keeps the shared project answering "/" with a 404.
func TestAccProjectConfigResource_accountExperienceIndexRoute(t *testing.T) {
	apply := func(mode, redirectURL, showLastUsedMethod string) resource.TestStep {
		return resource.TestStep{
			Config: acctest.LoadTestConfig(t, "testdata/account_experience_index_route.tf.tmpl", map[string]string{
				"Mode": mode, "RedirectURL": redirectURL, "ShowLastUsedMethod": showLastUsedMethod,
			}),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_index_route_mode", mode),
				resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_index_route_redirect_url", redirectURL),
				resource.TestCheckResourceAttr("ory_project_config.test", "account_experience_show_last_used_method", showLastUsedMethod),
			),
		}
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			apply("redirect", "/ui/login", "true"),
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: selectedImportID("account_experience_index_route_mode," +
					"account_experience_index_route_redirect_url,account_experience_show_last_used_method"),
				ImportStateVerifyIgnore: []string{"cors_enabled", "selfservice_methods_password_config_min_password_length", "smtp_connection_uri"},
			},
			apply("default_browser_return_url", "https://www.ory.sh/", "false"),
			apply("", "", "false"),
		},
	})
}

// TestAccProjectConfigResource_oauth2ClientIDMetadataDocument covers the client
// ID metadata document settings from spec v1.22.95. It creates an allowlist
// with two patterns, imports the four settings, switches to open mode with the
// patterns cleared, and resets to disabled with empty lists. Every apply step
// also proves that a refresh and a new plan show no diff, including for the
// empty lists that the API prunes. Destroy leaves the config in place, so the
// last step keeps the shared project on the disabled default. The settings need
// the Enterprise hydra_client_id_metadata_document feature, which the staging
// test workspace has.
func TestAccProjectConfigResource_oauth2ClientIDMetadataDocument(t *testing.T) {
	const name = "ory_project_config.test"
	apply := func(data map[string]string, checks ...resource.TestCheckFunc) resource.TestStep {
		checks = append(checks, resource.TestCheckResourceAttr(name, "oauth2_client_id_metadata_document_mode", data["Mode"]))
		return resource.TestStep{
			Config: acctest.LoadTestConfig(t, "testdata/oauth2_client_id_metadata_document.tf.tmpl", data),
			Check:  resource.ComposeAggregateTestCheckFunc(checks...),
		}
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			apply(map[string]string{
				"Mode":               "allowlist",
				"AllowedURLPatterns": `["https://app.example.com/oauth/*", "https://tools.example.com/clients/**"]`,
				"Audience":           `["https://mcp.example.com"]`,
				"Scope":              `["openid", "offline_access", "mcp:tools"]`,
			},
				resource.TestCheckResourceAttr(name, "oauth2_client_id_metadata_document_allowed_url_patterns.#", "2"),
				resource.TestCheckResourceAttr(name, "oauth2_client_id_metadata_document_allowed_url_patterns.1", "https://tools.example.com/clients/**"),
				resource.TestCheckResourceAttr(name, "oauth2_client_id_metadata_document_audience.0", "https://mcp.example.com"),
				resource.TestCheckResourceAttr(name, "oauth2_client_id_metadata_document_scope.#", "3"),
				resource.TestCheckResourceAttr(name, "oauth2_client_id_metadata_document_scope.2", "mcp:tools"),
			),
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: selectedImportID("oauth2_client_id_metadata_document_mode,oauth2_client_id_metadata_document_allowed_url_patterns," +
					"oauth2_client_id_metadata_document_audience,oauth2_client_id_metadata_document_scope"),
				ImportStateVerifyIgnore: []string{"cors_enabled", "selfservice_methods_password_config_min_password_length", "smtp_connection_uri"},
			},
			apply(map[string]string{
				"Mode":               "open",
				"AllowedURLPatterns": `[]`,
				"Audience":           `["https://mcp.example.com", "https://api.example.com"]`,
				"Scope":              `["openid"]`,
			},
				resource.TestCheckResourceAttr(name, "oauth2_client_id_metadata_document_allowed_url_patterns.#", "0"),
				resource.TestCheckResourceAttr(name, "oauth2_client_id_metadata_document_audience.#", "2"),
				resource.TestCheckResourceAttr(name, "oauth2_client_id_metadata_document_scope.#", "1"),
			),
			apply(map[string]string{"Mode": "disabled", "AllowedURLPatterns": `[]`, "Audience": `[]`, "Scope": `[]`},
				resource.TestCheckResourceAttr(name, "oauth2_client_id_metadata_document_audience.#", "0"),
				resource.TestCheckResourceAttr(name, "oauth2_client_id_metadata_document_scope.#", "0"),
			),
		},
	})
}

// TestAccProjectConfigResource_passwordBreachCheckAtLogin covers the Have I
// Been Pwned lookup at login from spec v1.22.97. It turns the lookup on,
// imports both settings, and turns the lookup off again. Every apply step also
// proves that a refresh and a new plan show no diff. The lookup is off by
// default, so the last step leaves the shared project on the default.
func TestAccProjectConfigResource_passwordBreachCheckAtLogin(t *testing.T) {
	apply := func(onLogin string) resource.TestStep {
		return resource.TestStep{
			Config: acctest.LoadTestConfig(t, "testdata/password_breach_check_at_login.tf.tmpl", map[string]string{"OnLogin": onLogin}),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_password_config_haveibeenpwned_enabled", "true"),
				resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_password_config_haveibeenpwned_on_login", onLogin),
			),
		}
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			apply("true"),
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: selectedImportID("selfservice_methods_password_config_haveibeenpwned_enabled," +
					"selfservice_methods_password_config_haveibeenpwned_on_login"),
				ImportStateVerifyIgnore: []string{"cors_enabled", "selfservice_methods_password_config_min_password_length", "smtp_connection_uri"},
			},
			apply("false"),
		},
	})
}

func TestAccProjectConfigResource_adminCORS(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/admin_cors.tf.tmpl", map[string]string{"AppURL": testutil.ExampleAppURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "cors_admin_enabled", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "cors_admin_origins.#", "1"),
				),
			},
		},
	})
}

func TestAccProjectConfigResource_tokenizerTemplates(t *testing.T) {
	templateData := map[string]string{"TTL": "1h"}

	acctest.RunTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Step 1: Create templates
			{
				Config: acctest.LoadTestConfig(t, "testdata/tokenizer_templates.tf.tmpl", templateData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "session_tokenizer_templates.my_jwt.ttl", "1h"),
					resource.TestCheckResourceAttr("ory_project_config.test", "session_tokenizer_templates.short_token.ttl", "5m"),
					resource.TestCheckResourceAttr("ory_project_config.test", "session_tokenizer_templates.short_token.subject_source", "external_id"),
				),
			},
			// Step 2: Verify no perpetual diff after create
			{
				Config:   acctest.LoadTestConfig(t, "testdata/tokenizer_templates.tf.tmpl", templateData),
				PlanOnly: true,
			},
			// Step 3: Update TTL
			{
				Config: acctest.LoadTestConfig(t, "testdata/tokenizer_templates.tf.tmpl", map[string]string{"TTL": "2h"}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "session_tokenizer_templates.my_jwt.ttl", "2h"),
					resource.TestCheckResourceAttr("ory_project_config.test", "session_tokenizer_templates.short_token.ttl", "5m"),
					resource.TestCheckResourceAttr("ory_project_config.test", "session_tokenizer_templates.short_token.subject_source", "external_id"),
				),
			},
			// Step 4: Verify no perpetual diff after update
			{
				Config:   acctest.LoadTestConfig(t, "testdata/tokenizer_templates.tf.tmpl", map[string]string{"TTL": "2h"}),
				PlanOnly: true,
			},
			// Step 5: Remove templates out-of-band via API, then re-apply
			// to verify drift detection correctly triggers re-creation.
			{
				PreConfig: clearTokenizerTemplatesOutOfBand(t),
				Config:    acctest.LoadTestConfig(t, "testdata/tokenizer_templates.tf.tmpl", map[string]string{"TTL": "2h"}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "session_tokenizer_templates.my_jwt.ttl", "2h"),
					resource.TestCheckResourceAttr("ory_project_config.test", "session_tokenizer_templates.short_token.ttl", "5m"),
				),
			},
			// Step 6: ImportState
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"session_tokenizer_templates",
					"smtp_connection_uri",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
				},
			},
		},
	})
}

// TestAccProjectConfigResource_tokenizerJWKSURLWriteOnly covers jwks_url_wo on
// a session tokenizer template. The key reaches the API but never Terraform
// state. A template moves from jwks_url to jwks_url_wo in place, and a new
// jwks_url_wo_version sends a new key. Write-only arguments need Terraform 1.11+.
func TestAccProjectConfigResource_tokenizerJWKSURLWriteOnly(t *testing.T) {
	keyA, keyB, keyC := tokenizerJWKS("tf-acc-a"), tokenizerJWKS("tf-acc-b"), tokenizerJWKS("tf-acc-c")
	config := func(jwksURL, jwksURLWO, version string) string {
		return acctest.LoadTestConfig(t, "testdata/tokenizer_jwks_url_wo.tf.tmpl", map[string]string{
			"JWKSURL": jwksURL, "JWKSURLWO": jwksURLWO, "Version": version,
		})
	}
	template := tfjsonpath.New("session_tokenizer_templates").AtMapKey("api")
	keyNotInState := []statecheck.StateCheck{
		statecheck.ExpectKnownValue("ory_project_config.test", template.AtMapKey("jwks_url"), knownvalue.Null()),
		statecheck.ExpectKnownValue("ory_project_config.test", template.AtMapKey("jwks_url_wo"), knownvalue.Null()),
	}
	updateInPlace := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
		plancheck.ExpectResourceAction("ory_project_config.test", plancheck.ResourceActionUpdate),
	}}

	acctest.RunTest(t, resource.TestCase{
		PreCheck: func() { acctest.AccPreCheck(t) },
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Each template takes exactly one of jwks_url and jwks_url_wo.
			{Config: config("", "", ""), PlanOnly: true, ExpectError: regexp.MustCompile(`No\s+attribute\s+specified\s+when\s+one\s+\(and\s+only\s+one\)`)},
			{Config: config(keyA, keyB, ""), PlanOnly: true, ExpectError: regexp.MustCompile(`2\s+attributes\s+specified\s+when\s+one\s+\(and\s+only\s+one\)`)},
			{Config: config(keyA, "", "1"), PlanOnly: true, ExpectError: regexp.MustCompile(`must\s+be\s+specified\s+when`)},
			// A configuration that already uses jwks_url.
			{
				Config: config(keyA, "", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "session_tokenizer_templates.api.jwks_url", keyA),
					checkStoredTokenizerJWKS(t, "api", keyA),
				),
			},
			// Move the key to jwks_url_wo. The update drops it from state.
			{
				Config:            config("", keyB, "1"),
				ConfigPlanChecks:  updateInPlace,
				ConfigStateChecks: keyNotInState,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "session_tokenizer_templates.api.jwks_url_wo_version", "1"),
					checkStoredTokenizerJWKS(t, "api", keyB),
				),
			},
			{Config: config("", keyB, "1"), PlanOnly: true},
			// Rotate the key with the version trigger.
			{
				Config:            config("", keyC, "2"),
				ConfigPlanChecks:  updateInPlace,
				ConfigStateChecks: keyNotInState,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "session_tokenizer_templates.api.jwks_url_wo_version", "2"),
					checkStoredTokenizerJWKS(t, "api", keyC),
				),
			},
			{Config: config("", keyC, "2"), PlanOnly: true},
			{
				ResourceName:            "ory_project_config.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"session_tokenizer_templates", "cors_enabled"},
			},
		},
	})
}

// tokenizerJWKS returns a base64:// JWKS URL with one public EC key. The kid
// makes each value distinct.
func tokenizerJWKS(kid string) string {
	jwks := fmt.Sprintf(`{"keys":[{"kty":"EC","crv":"P-256","alg":"ES256","use":"sig","kid":%q,`+
		`"x":"GSKg5gs8XdLhk_Qq-bARzqW5cgCZ4MxrRHtZ0XYvSSU","y":"ga0NZJBWLAjnOOGLV3XUiCvYm7b5aN8iIpv3Hcz5Y78"}]}`, kid)
	return "base64://" + base64.StdEncoding.EncodeToString([]byte(jwks))
}

// checkStoredTokenizerJWKS asserts that the API stores want as the template's
// jwks_url, which proves that the provider sent the key.
func checkStoredTokenizerJWKS(t *testing.T, template, want string) resource.TestCheckFunc {
	t.Helper()
	return func(*terraform.State) error {
		return acctest.Eventually(func() error {
			got, _, err := acctest.ProjectConfigValue(t, acctest.GetTestProjectID(t),
				"/services/identity/config/session/whoami/tokenizer/templates/"+template+"/jwks_url")
			if err != nil {
				return err
			}
			if got != want {
				return fmt.Errorf("template %q stores a different jwks_url than the configured key", template)
			}
			return nil
		})
	}
}

// clearTokenizerTemplatesOutOfBand returns a PreConfig function that removes
// tokenizer templates directly via the API to simulate external drift.
func clearTokenizerTemplatesOutOfBand(t *testing.T) func() {
	t.Helper()
	return func() {
		c, err := acctest.GetOryClient()
		require.NoError(t, err, "Failed to create Ory client")
		projectID := acctest.GetTestProjectID(t)
		patches := []ory.JsonPatch{
			{
				Op:    "replace",
				Path:  "/services/identity/config/session/whoami/tokenizer/templates",
				Value: map[string]interface{}{},
			},
		}
		_, err = c.PatchProject(context.Background(), projectID, patches)
		require.NoError(t, err, "Failed to clear tokenizer templates out-of-band")
		t.Log("Cleared tokenizer templates out-of-band to simulate drift")
	}
}

// Note on drift detection for values removed outside Terraform.
//
// There is deliberately no acceptance test that clears a project_config value
// out-of-band and asserts the next refresh notices. It cannot pass. The client
// caches the PatchProject response with no expiry, Read prefers that cache over
// a live GetProject, and Provider.Configure reuses the same client for the whole
// provider server lifecycle to work around API eventual consistency. Because the
// test framework builds the provider once per test case, every refresh after the
// first apply sees the cached pre-drift project, so a PreConfig hook that
// patches through a second client is invisible.
//
// Real terraform runs are unaffected: each CLI command is a fresh process with
// an empty cache. Coverage lives in read_simple_fields_test.go, which drives
// readSimpleFields against API responses that omit the key.

func TestAccProjectConfigResource_emptyReturnURLs(t *testing.T) {
	acctest.RunTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Step 1: Set return URLs to empty values (clears any server defaults)
			{
				Config: acctest.LoadTestConfig(t, "testdata/empty_return_urls.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "default_return_url", ""),
					resource.TestCheckResourceAttr("ory_project_config.test", "allowed_return_urls.#", "0"),
				),
			},
			// Step 2: Re-apply same config to verify no perpetual diff
			{
				Config:   acctest.LoadTestConfig(t, "testdata/empty_return_urls.tf.tmpl", nil),
				PlanOnly: true,
			},
		},
	})
}

func TestAccProjectConfigResource_returnURLsWithServerDefaults(t *testing.T) {
	acctest.RunTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Step 1: Set specific return URLs (API will append server defaults)
			{
				Config: acctest.LoadTestConfig(t, "testdata/with_return_urls.tf.tmpl", map[string]string{"AppURL": testutil.ExampleAppURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "default_return_url", testutil.ExampleAppURL),
					resource.TestCheckResourceAttr("ory_project_config.test", "allowed_return_urls.#", "1"),
					resource.TestCheckResourceAttr("ory_project_config.test", "allowed_return_urls.0", testutil.ExampleAppURL),
				),
			},
			// Step 2: Verify no perpetual diff despite API appending server defaults
			{
				Config:   acctest.LoadTestConfig(t, "testdata/with_return_urls.tf.tmpl", map[string]string{"AppURL": testutil.ExampleAppURL}),
				PlanOnly: true,
			},
			// Step 3: Clear to empty values
			{
				Config: acctest.LoadTestConfig(t, "testdata/empty_return_urls.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "default_return_url", ""),
					resource.TestCheckResourceAttr("ory_project_config.test", "allowed_return_urls.#", "0"),
				),
			},
			// Step 4: Verify no perpetual diff after clearing
			{
				Config:   acctest.LoadTestConfig(t, "testdata/empty_return_urls.tf.tmpl", nil),
				PlanOnly: true,
			},
		},
	})
}

func TestAccProjectConfigResource_loginStyle(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create with identifier_first
			{
				Config: acctest.LoadTestConfig(t, "testdata/login_style.tf.tmpl", map[string]string{"LoginStyle": "identifier_first"}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_login_style", "identifier_first"),
				),
			},
			// ImportState
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"selfservice_flows_login_style", "selfservice_methods_password_enabled",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
			// Update to unified
			{
				Config: acctest.LoadTestConfig(t, "testdata/login_style.tf.tmpl", map[string]string{"LoginStyle": "unified"}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_login_style", "unified"),
				),
			},
			// Verify no perpetual diff
			{
				Config:   acctest.LoadTestConfig(t, "testdata/login_style.tf.tmpl", map[string]string{"LoginStyle": "unified"}),
				PlanOnly: true,
			},
		},
	})
}

func TestAccProjectConfigResource_settingsAndVerification(t *testing.T) {
	createData := map[string]string{
		"EnableProfile":                        "true",
		"CodeLifespan":                         "15m0s",
		"CodeMissingCredentialFallbackEnabled": "true",
		"SettingsLifespan":                     "30m0s",
		"SettingsPrivilegedSessionMaxAge":      "15m0s",
		"RequiredAAL":                          "aal1",
		"VerificationUse":                      "code",
		"VerificationLifespan":                 "30m0s",
		"VerificationNotifyUnknownRecipients":  "false",
	}
	updateData := map[string]string{
		"EnableProfile":                        "true",
		"CodeLifespan":                         "20m0s",
		"CodeMissingCredentialFallbackEnabled": "false",
		"SettingsLifespan":                     "1h0m0s",
		"SettingsPrivilegedSessionMaxAge":      "30m0s",
		"RequiredAAL":                          "highest_available",
		"VerificationUse":                      "link",
		"VerificationLifespan":                 "1h0m0s",
		"VerificationNotifyUnknownRecipients":  "true",
	}

	acctest.RunTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create
			{
				Config: acctest.LoadTestConfig(t, "testdata/settings_verification.tf.tmpl", createData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					// Profile method
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_profile_enabled", "true"),
					// Code config
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_config_lifespan", "15m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_config_missing_credential_fallback_enabled", "true"),
					// Settings flow
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_lifespan", "30m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_privileged_session_max_age", "15m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_required_aal", "aal1"),
					// Verification flow
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_verification_use", "code"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_verification_lifespan", "30m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_verification_notify_unknown_recipients", "false"),
				),
			},
			// ImportState
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"selfservice_methods_profile_enabled",
					"selfservice_methods_code_enabled", "selfservice_methods_code_config_lifespan", "selfservice_methods_code_config_missing_credential_fallback_enabled",
					"selfservice_flows_settings_lifespan", "selfservice_flows_settings_privileged_session_max_age", "selfservice_flows_settings_required_aal",
					"selfservice_flows_verification_enabled", "selfservice_flows_verification_use", "selfservice_flows_verification_lifespan", "selfservice_flows_verification_notify_unknown_recipients",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
			// Update
			{
				Config: acctest.LoadTestConfig(t, "testdata/settings_verification.tf.tmpl", updateData),
				Check: resource.ComposeAggregateTestCheckFunc(
					// Code config updated
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_config_lifespan", "20m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_code_config_missing_credential_fallback_enabled", "false"),
					// Settings flow updated
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_lifespan", "1h0m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_privileged_session_max_age", "30m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_required_aal", "highest_available"),
					// Verification flow updated
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_verification_use", "link"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_verification_lifespan", "1h0m0s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_verification_notify_unknown_recipients", "true"),
				),
			},
			// Verify no perpetual diff
			{
				Config:   acctest.LoadTestConfig(t, "testdata/settings_verification.tf.tmpl", updateData),
				PlanOnly: true,
			},
		},
	})
}

func TestAccProjectConfigResource_oauth2TokenHookAuth(t *testing.T) {
	// Always wipe `oauth2.token_hook` after the test, even on intermediate
	// step failure. Background: the API normalizes a `replace token_hook =
	// "<url>"` patch into `{"url": "<url>"}`, but its own schema's `oneOf`
	// rejects that shape on the *next* PATCH (must be either a string URL
	// or a full `{url, auth}` object). Without this cleanup, a failed run
	// can leave the shared CI project in a state that breaks every
	// subsequent PATCH from every PR and trips the EU-W3 5xx alarm.
	t.Cleanup(func() { clearProjectTokenHook(t) })

	acctest.RunTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/oauth2_token_hook_auth.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_token_hook", "https://example.com/token-hook"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_token_hook_auth.type", "api_key"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_token_hook_auth.name", "X-Api-Key"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_token_hook_auth.value", "test-token-hook-api-key"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_token_hook_auth.in", "header"),
				),
			},
			{
				Config: acctest.LoadTestConfig(t, "testdata/oauth2_token_hook_auth_updated.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_token_hook", "https://example.com/token-hook-v2"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_token_hook_auth.name", "ory-token-hook-auth"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_token_hook_auth.value", "updated-cookie-value"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_token_hook_auth.in", "cookie"),
				),
			},
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"oauth2_token_hook",
					"oauth2_token_hook_auth",
					"smtp_connection_uri",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
				},
			},
			// Drop auth but keep URL: the provider must collapse the URL
			// patch with a full `token_hook` replace so the API doesn't reject
			// the remove (the schema requires either a URL string or a
			// `{url, auth}` object — never `{url}` alone).
			{
				Config: acctest.LoadTestConfig(t, "testdata/oauth2_token_hook_no_auth.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_token_hook", "https://example.com/token-hook-no-auth"),
					resource.TestCheckNoResourceAttr("ory_project_config.test", "oauth2_token_hook_auth"),
				),
			},
		},
	})
}

// clearProjectTokenHook removes the `oauth2.token_hook` field from the shared
// test project. The "no-auth" tail of the test leaves the API in a
// schema-invalid `{"url": ...}` shape that the API itself rejects on the next
// PATCH; we explicitly tear it down so the shared project doesn't break other
// tests. Errors are downgraded to log lines because a missing field is the
// expected post-cleanup state.
func clearProjectTokenHook(t *testing.T) {
	t.Helper()

	c, err := acctest.GetOryClient()
	if err != nil {
		t.Logf("Warning: could not create client to clear token_hook: %v", err)
		return
	}

	projectID := acctest.GetTestProjectID(t)
	patches := []ory.JsonPatch{
		{
			Op:   "remove",
			Path: "/services/oauth2/config/oauth2/token_hook",
		},
	}
	if _, err := c.PatchProject(context.Background(), projectID, patches); err != nil {
		t.Logf("Warning: failed to clear oauth2.token_hook (may already be absent): %v", err)
		return
	}
	t.Log("Cleared oauth2.token_hook on test project")
}

func TestAccProjectConfigResource_courierHTTP(t *testing.T) {
	acctest.RunTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/courier_http.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_delivery_strategy", "http"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_http_request_config.url", "https://example.com/mail-api/send"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_http_request_config.method", "POST"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_http_request_config.auth.type", "basic_auth"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_http_request_config.auth.user", "mailuser"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_channels.#", "1"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_channels.0.id", "sms"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_channels.0.request_config.url", "https://example.com/sms-api/send"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_channels.0.request_config.auth.type", "api_key"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_channels.0.request_config.auth.name", "Authorization"),
				),
			},
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"courier_delivery_strategy",
					"courier_http_request_config",
					"courier_channels",
					"smtp_connection_uri",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
				},
			},
		},
	})
}

// courierBodyTemplate and courierBodyTemplateUpdated are `base64://` Jsonnet
// payloads for the flat courier_http_request_config_body attribute. The Ory API
// stores the decoded payload and reports a storage URL instead, so each step's
// implicit post-apply plan check is what proves the read path resolves that URL
// back to the configured value. See issue #315.
const (
	courierBodyTemplate        = "base64://ewogICJyZWNpcGllbnQiOiB7eyAucmVjaXBpZW50IH19LAogICJib2R5Ijoge3sgLmJvZHkgfX0KfQ=="
	courierBodyTemplateUpdated = "base64://ewogICJyZWNpcGllbnQiOiB7eyAucmVjaXBpZW50IH19LAogICJzdWJqZWN0Ijoge3sgLnN1YmplY3QgfX0sCiAgImJvZHkiOiB7eyAuYm9keSB9fQp9"
)

// TestAccProjectConfigResource_courierHTTPBody covers the flat courier body
// attribute end to end: create, refresh, update, and import. Before the storage
// URL fix, the refresh after step 1 wrote
// `https://storage.googleapis.com/.../<sha512>.jsonnet` into state and the step
// failed with a non-empty plan.
func TestAccProjectConfigResource_courierHTTPBody(t *testing.T) {
	acctest.RunTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/courier_http_body.tf.tmpl", map[string]string{
					"Body": courierBodyTemplate,
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_delivery_strategy", "http"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_http_request_config_url", "https://example.com/mail-api/send"),
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_http_request_config_body", courierBodyTemplate),
				),
			},
			{
				Config: acctest.LoadTestConfig(t, "testdata/courier_http_body.tf.tmpl", map[string]string{
					"Body": courierBodyTemplateUpdated,
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "courier_http_request_config_body", courierBodyTemplateUpdated),
				),
			},
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				// Import starts from empty state, so every optional attribute
				// comes back null. That is the resource's existing import
				// behavior and is not what this test covers.
				ImportStateVerifyIgnore: []string{
					"courier_delivery_strategy",
					"courier_http_request_config_url",
					"courier_http_request_config_body",
					"smtp_connection_uri",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
				},
			},
		},
	})
}

func TestAccProjectConfigResource_featureFlags(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/feature_flags.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "feature_flags_cacheable_sessions", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "feature_flags_use_continue_with_transitions", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "feature_flags_webhook_response_directives", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_deviceauthn_config_android_allow_expired_factory_certificates", "true"),
				),
			},
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"feature_flags_cacheable_sessions",
					"feature_flags_cacheable_sessions_max_age",
					"feature_flags_use_continue_with_transitions",
					"feature_flags_webhook_response_directives",
					"selfservice_methods_deviceauthn_config_android_allow_expired_factory_certificates",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
		},
	})
}

// TestAccProjectConfigResource_ketoStrictModeLocked creates a fresh project,
// which the API locks with strict mode enabled, and checks that the provider
// refuses the one write the API would silently discard while still accepting
// the value the lock keeps. Gated like the project tests because it creates
// and deletes a real project.
func TestAccProjectConfigResource_ketoStrictModeLocked(t *testing.T) {
	acctest.RequireProjectTests(t)
	projectName := fmt.Sprintf("%s-keto-lock-%d", acctest.TestProjectPrefix, time.Now().UnixNano())
	acctest.RunTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/keto_strict_mode_locked.tf.tmpl", map[string]string{
					"Name":       projectName,
					"StrictMode": "false",
				}),
				ExpectError: regexp.MustCompile(`Keto strict mode is locked on this project`),
			},
			{
				Config: acctest.LoadTestConfig(t, "testdata/keto_strict_mode_locked.tf.tmpl", map[string]string{
					"Name":       projectName,
					"StrictMode": "true",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.locked", "id"),
					resource.TestCheckResourceAttr("ory_project_config.locked", "keto_feature_flags_strict_mode", "true"),
				),
			},
		},
	})
}

// A fresh project's namespaces value starts as an array. This exercises both
// namespace shapes and the OPL read-back without a preconfigured test project.
func TestAccProjectConfigResource_ketoNamespaceConfigurationFreshProject(t *testing.T) {
	acctest.RequireProjectTests(t)
	projectName := fmt.Sprintf("%s-keto-opl-%d", acctest.TestProjectPrefix, time.Now().UnixNano())
	oplURL := func(source string) string {
		return "base64://" + base64.StdEncoding.EncodeToString([]byte(source))
	}
	const oplImport = "import { Namespace } from \"@ory/keto-namespace-types\"\n"
	firstOPL := oplURL(oplImport + "class Document implements Namespace {}\n")
	updatedOPL := oplURL(oplImport + "class Document implements Namespace {}\nclass Folder implements Namespace {}\n")
	config := func(namespaceConfig string) string {
		return acctest.LoadTestConfig(t, "testdata/keto_namespace_configuration_fresh_project.tf.tmpl", map[string]string{
			"Name":            projectName,
			"NamespaceConfig": namespaceConfig,
		})
	}
	inline := `keto_namespaces = ["Document"]`
	oplConfig := func(opl string) string {
		return fmt.Sprintf(`keto_namespace_configuration = %q`, opl)
	}

	acctest.RunTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config(inline),
				Check:  resource.TestCheckResourceAttr("ory_project_config.opl", "keto_namespaces.0", "Document"),
			},
			{
				Config: config(oplConfig(firstOPL)),
				Check:  resource.TestCheckResourceAttr("ory_project_config.opl", "keto_namespace_configuration", firstOPL),
			},
			{
				Config: config(oplConfig(updatedOPL)),
				Check:  resource.TestCheckResourceAttr("ory_project_config.opl", "keto_namespace_configuration", updatedOPL),
			},
			{
				Config: config(inline),
				Check:  resource.TestCheckResourceAttr("ory_project_config.opl", "keto_namespaces.0", "Document"),
			},
		},
	})
}

// TestAccProjectConfigResource_passkeyConfig covers the passkey ceremony
// settings and the restricted origins list added in spec v1.22.81, and the
// AAL2 setting added in spec v1.22.103: create, update to the other enum
// variants, and import, with the selected-field import verifying the exact
// values the API reports back. Ory rejects aal2 "if_user_verified" while user
// verification is "discouraged". Destroy leaves the config on the shared
// project, so the last apply sets aal2 back to "never", the default, which
// accepts every user verification value.
func TestAccProjectConfigResource_passkeyConfig(t *testing.T) {
	const newAttrs = "selfservice_methods_passkey_config_attestation_preference," +
		"selfservice_methods_passkey_config_authenticator_selection_attachment," +
		"selfservice_methods_passkey_config_authenticator_selection_resident_key," +
		"selfservice_methods_passkey_config_authenticator_selection_user_verification," +
		"selfservice_methods_passkey_config_timeouts_login," +
		"selfservice_methods_passkey_config_timeouts_registration," +
		"selfservice_methods_passkey_config_aal2," +
		"security_restricted_origins"
	first := map[string]string{
		"Attestation":         "direct",
		"Attachment":          "platform",
		"ResidentKey":         "preferred",
		"UserVerification":    "required",
		"LoginTimeout":        "60s",
		"RegistrationTimeout": "5m",
		"AAL2":                "if_user_verified",
		"RestrictedOrigins":   `["https://embed.example.com"]`,
	}
	rejected := maps.Clone(first)
	rejected["UserVerification"] = "discouraged"
	acctest.RunTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/passkey_config.tf.tmpl", first),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_attestation_preference", "direct"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_authenticator_selection_attachment", "platform"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_authenticator_selection_resident_key", "preferred"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_authenticator_selection_user_verification", "required"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_timeouts_login", "60s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_timeouts_registration", "5m"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_aal2", "if_user_verified"),
					resource.TestCheckResourceAttr("ory_project_config.test", "security_restricted_origins.#", "1"),
					resource.TestCheckResourceAttr("ory_project_config.test", "security_restricted_origins.0", "https://embed.example.com"),
				),
			},
			{
				Config:      acctest.LoadTestConfig(t, "testdata/passkey_config.tf.tmpl", rejected),
				ExpectError: regexp.MustCompile(`passkey/config/authenticator_selection/user_verification`),
			},
			{
				Config: acctest.LoadTestConfig(t, "testdata/passkey_config.tf.tmpl", map[string]string{
					"Attestation":         "none",
					"Attachment":          "cross-platform",
					"ResidentKey":         "required",
					"UserVerification":    "discouraged",
					"LoginTimeout":        "2m",
					"RegistrationTimeout": "90s",
					"AAL2":                "never",
					"RestrictedOrigins":   `["https://embed.example.com", "https://widget.example.org"]`,
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_attestation_preference", "none"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_authenticator_selection_attachment", "cross-platform"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_authenticator_selection_resident_key", "required"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_authenticator_selection_user_verification", "discouraged"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_timeouts_login", "2m"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_timeouts_registration", "90s"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_passkey_config_aal2", "never"),
					resource.TestCheckResourceAttr("ory_project_config.test", "security_restricted_origins.#", "2"),
					resource.TestCheckResourceAttr("ory_project_config.test", "security_restricted_origins.1", "https://widget.example.org"),
				),
			},
			// A plain import only sets id/project_id, so the configured
			// attributes are not populated until the next apply.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"selfservice_methods_passkey_enabled",
					"selfservice_methods_passkey_config_attestation_preference",
					"selfservice_methods_passkey_config_authenticator_selection_attachment",
					"selfservice_methods_passkey_config_authenticator_selection_resident_key",
					"selfservice_methods_passkey_config_authenticator_selection_user_verification",
					"selfservice_methods_passkey_config_timeouts_login",
					"selfservice_methods_passkey_config_timeouts_registration",
					"selfservice_methods_passkey_config_aal2",
					"security_restricted_origins",
					"cors_enabled",
					"smtp_connection_uri",
				},
			},
			// The selected-field import must recover every new attribute.
			{
				ResourceName:            "ory_project_config.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       selectedImportID("selfservice_methods_passkey_enabled," + newAttrs),
				ImportStateVerifyIgnore: []string{"cors_enabled", "smtp_connection_uri"},
			},
		},
	})
}

// TestAccProjectConfigResource_nativeSAMLEngineFreshProject toggles the native
// SAML engine preview flag on a fresh project instead of the shared one, since
// the flag changes how enabled SAML providers behave. The flag is gated by the
// native_saml_engine feature, which the test workspace holds. Gated like the
// project tests because it creates and deletes a real project.
func TestAccProjectConfigResource_nativeSAMLEngineFreshProject(t *testing.T) {
	acctest.RequireProjectTests(t)
	projectName := fmt.Sprintf("%s-native-saml-%d", acctest.TestProjectPrefix, time.Now().UnixNano())
	config := func(enabled string) string {
		return acctest.LoadTestConfig(t, "testdata/native_saml_engine_fresh_project.tf.tmpl", map[string]string{
			"Name":    projectName,
			"Enabled": enabled,
		})
	}
	acctest.RunTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config("true"),
				Check:  resource.TestCheckResourceAttr("ory_project_config.saml", "preview_enable_native_saml_engine", "true"),
			},
			{
				Config: config("false"),
				Check:  resource.TestCheckResourceAttr("ory_project_config.saml", "preview_enable_native_saml_engine", "false"),
			},
		},
	})
}

func TestAccProjectConfigResource_recoveryFlow(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/recovery_flow.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_recovery_enabled", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_recovery_use", "code"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_recovery_notify_unknown_recipients", "true"),
				),
			},
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"selfservice_flows_recovery_enabled",
					"selfservice_flows_recovery_use",
					"selfservice_flows_recovery_lifespan",
					"selfservice_flows_recovery_notify_unknown_recipients",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
		},
	})
}

func TestAccProjectConfigResource_sessionHookOnPasswordRegistration(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Enable the session hook on the password registration flow.
			{
				Config: acctest.LoadTestConfig(t, "testdata/session_hook.tf.tmpl", map[string]string{
					"Session": "true",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_registration_after_password_hook_session", "true"),
				),
			},
			// Disable it.
			{
				Config: acctest.LoadTestConfig(t, "testdata/session_hook.tf.tmpl", map[string]string{
					"Session": "false",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_registration_after_password_hook_session", "false"),
				),
			},
			// Re-apply the same config to confirm no perpetual diff.
			{
				Config: acctest.LoadTestConfig(t, "testdata/session_hook.tf.tmpl", map[string]string{
					"Session": "false",
				}),
				PlanOnly: true,
			},
			// Import then verify state.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"selfservice_flows_registration_after_password_hook_session",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
			// Selected-field import must read the toggle from the live hook list.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: selectedImportID("selfservice_flows_registration_after_password_hook_session"),
				ImportStateVerifyIgnore: []string{
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
		},
	})
}

func TestAccProjectConfigResource_showVerificationUIHooks(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Enable all three show_verification_ui hooks.
			{
				Config: acctest.LoadTestConfig(t, "testdata/show_verification_ui_hooks.tf.tmpl", map[string]string{
					"Password": "true",
					"OIDC":     "true",
					"Profile":  "true",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_registration_after_password_hook_show_verification_ui", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_registration_after_oidc_hook_show_verification_ui", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_after_profile_hook_show_verification_ui", "true"),
				),
			},
			// Disable the password and profile hooks, keep oidc enabled.
			{
				Config: acctest.LoadTestConfig(t, "testdata/show_verification_ui_hooks.tf.tmpl", map[string]string{
					"Password": "false",
					"OIDC":     "true",
					"Profile":  "false",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_registration_after_password_hook_show_verification_ui", "false"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_registration_after_oidc_hook_show_verification_ui", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_after_profile_hook_show_verification_ui", "false"),
				),
			},
			// Re-apply the same config to confirm no perpetual diff.
			{
				Config: acctest.LoadTestConfig(t, "testdata/show_verification_ui_hooks.tf.tmpl", map[string]string{
					"Password": "false",
					"OIDC":     "true",
					"Profile":  "false",
				}),
				PlanOnly: true,
			},
			// Import then verify state.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"selfservice_flows_registration_after_password_hook_show_verification_ui",
					"selfservice_flows_registration_after_oidc_hook_show_verification_ui",
					"selfservice_flows_settings_after_profile_hook_show_verification_ui",
					"selfservice_flows_verification_enabled",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
		},
	})
}

func TestAccProjectConfigResource_emailVerificationHooks(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Enable all three Email verification hooks.
			{
				Config: acctest.LoadTestConfig(t, "testdata/email_verification_hooks.tf.tmpl", map[string]string{
					"RequireVerifiedAddress":     "true",
					"RequireVerifiedAddressOIDC": "true",
					"VerifyNewAddress":           "true",
					"NotifyPreviousAddresses":    "true",
					"Recipients":                 "all_verified",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_login_after_password_hook_require_verified_address", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_login_after_oidc_hook_require_verified_address", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_after_profile_hook_verify_new_address", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_after_profile_hook_notify_previous_addresses", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_after_profile_hook_notify_previous_addresses_recipients", "all_verified"),
				),
			},
			// Re-apply the same config to confirm no perpetual diff.
			{
				Config: acctest.LoadTestConfig(t, "testdata/email_verification_hooks.tf.tmpl", map[string]string{
					"RequireVerifiedAddress":     "true",
					"RequireVerifiedAddressOIDC": "true",
					"VerifyNewAddress":           "true",
					"NotifyPreviousAddresses":    "true",
					"Recipients":                 "all_verified",
				}),
				PlanOnly: true,
			},
			// Change only the recipient scope: the hook is updated in place.
			{
				Config: acctest.LoadTestConfig(t, "testdata/email_verification_hooks.tf.tmpl", map[string]string{
					"RequireVerifiedAddress":     "true",
					"RequireVerifiedAddressOIDC": "true",
					"VerifyNewAddress":           "true",
					"NotifyPreviousAddresses":    "true",
					"Recipients":                 "all",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_after_profile_hook_notify_previous_addresses_recipients", "all"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_after_profile_hook_notify_previous_addresses", "true"),
				),
			},
			// Disable the login and notify hooks, keep verify_new_address on.
			// Both hooks share the profile hooks array, so this also covers a
			// removal that must not disturb its neighbour.
			{
				Config: acctest.LoadTestConfig(t, "testdata/email_verification_hooks.tf.tmpl", map[string]string{
					"RequireVerifiedAddress":     "false",
					"RequireVerifiedAddressOIDC": "false",
					"VerifyNewAddress":           "true",
					"NotifyPreviousAddresses":    "false",
					"Recipients":                 "all",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_login_after_password_hook_require_verified_address", "false"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_login_after_oidc_hook_require_verified_address", "false"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_after_profile_hook_verify_new_address", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_flows_settings_after_profile_hook_notify_previous_addresses", "false"),
				),
			},
			// Import then verify state.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"selfservice_flows_login_after_password_hook_require_verified_address",
					"selfservice_flows_login_after_oidc_hook_require_verified_address",
					"selfservice_flows_settings_after_profile_hook_verify_new_address",
					"selfservice_flows_settings_after_profile_hook_notify_previous_addresses",
					"selfservice_flows_settings_after_profile_hook_notify_previous_addresses_recipients",
					"selfservice_flows_verification_enabled",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
		},
	})
}

// The passkey and WebAuthn flows get their own show_verification_ui and
// require_verified_address toggles. Ory Network appends a session hook to the
// registration lists on read, so the PlanOnly step proves that the merge
// keeps it without producing a diff.
func TestAccProjectConfigResource_passwordlessVerificationHooks(t *testing.T) {
	const (
		passkeyRegistration  = "selfservice_flows_registration_after_passkey_hook_show_verification_ui"
		webauthnRegistration = "selfservice_flows_registration_after_webauthn_hook_show_verification_ui"
		passkeyLogin         = "selfservice_flows_login_after_passkey_hook_require_verified_address"
		webauthnLogin        = "selfservice_flows_login_after_webauthn_hook_require_verified_address"
	)
	config := func(passkey, webauthn string) string {
		return acctest.LoadTestConfig(t, "testdata/passwordless_verification_hooks.tf.tmpl", map[string]string{
			"PasskeyRegistration":  passkey,
			"WebAuthnRegistration": webauthn,
			"PasskeyLogin":         passkey,
			"WebAuthnLogin":        webauthn,
		})
	}
	commonIgnores := []string{"cors_enabled", "selfservice_methods_password_config_min_password_length", "smtp_connection_uri"}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Enable all four hooks.
			{
				Config: config("true", "true"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", passkeyRegistration, "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", webauthnRegistration, "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", passkeyLogin, "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", webauthnLogin, "true"),
				),
			},
			// Re-apply the same config to confirm no perpetual diff.
			{
				Config:   config("true", "true"),
				PlanOnly: true,
			},
			// Import then verify state. The bare import leaves the toggles unset.
			{
				ResourceName:            "ory_project_config.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: append([]string{passkeyRegistration, webauthnRegistration, passkeyLogin, webauthnLogin}, commonIgnores...),
			},
			// Selected-field import must read every toggle from its live hook list.
			{
				ResourceName:            "ory_project_config.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       selectedImportID(strings.Join([]string{passkeyRegistration, webauthnRegistration, passkeyLogin, webauthnLogin}, ",")),
				ImportStateVerifyIgnore: commonIgnores,
			},
			// Disable the passkey hooks only: the WebAuthn lists are separate
			// arrays and must be left alone.
			{
				Config: config("false", "true"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", passkeyRegistration, "false"),
					resource.TestCheckResourceAttr("ory_project_config.test", webauthnRegistration, "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", passkeyLogin, "false"),
					resource.TestCheckResourceAttr("ory_project_config.test", webauthnLogin, "true"),
				),
			},
			// Disable the rest, leaving the shared project as it was.
			{
				Config: config("false", "false"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", webauthnRegistration, "false"),
					resource.TestCheckResourceAttr("ory_project_config.test", webauthnLogin, "false"),
				),
			},
		},
	})
}

// Ory Network turns on two revoke_active_sessions hooks and three OAuth2
// feature flags for new projects (issue #512). The shared test project
// predates these defaults, so the test turns all five on and then off again.
func TestAccProjectConfigResource_newProjectDefaults(t *testing.T) {
	attrs := []string{
		"selfservice_flows_settings_after_password_hook_revoke_active_sessions",
		"selfservice_flows_recovery_after_hook_revoke_active_sessions",
		"oauth2_feature_flags_resource_indicators_enabled",
		"oauth2_feature_flags_strict_client_assertions",
		"oauth2_feature_flags_token_hook_claim_replacement",
	}
	config := func(enabled string) string {
		return acctest.LoadTestConfig(t, "testdata/new_project_defaults.tf.tmpl", map[string]string{"Enabled": enabled})
	}
	checkAll := func(want string) resource.TestCheckFunc {
		checks := make([]resource.TestCheckFunc, 0, len(attrs))
		for _, name := range attrs {
			checks = append(checks, resource.TestCheckResourceAttr("ory_project_config.test", name, want))
		}
		return resource.ComposeAggregateTestCheckFunc(checks...)
	}
	commonIgnores := []string{"cors_enabled", "selfservice_methods_password_config_min_password_length", "smtp_connection_uri"}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				// Registered here, not before resource.Test, so a skipped run
				// never reads or creates a project.
				PreConfig: func() { t.Cleanup(func() { turnOffNewProjectDefaults(t) }) },
				Config:    config("true"),
				Check:     checkAll("true"),
			},
			// Re-apply the same config to confirm no perpetual diff.
			{
				Config:   config("true"),
				PlanOnly: true,
			},
			// Import then verify state. The bare import leaves the attributes unset.
			{
				ResourceName:            "ory_project_config.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: append(slices.Clone(attrs), commonIgnores...),
			},
			// Selected-field import must read every attribute from the live project.
			{
				ResourceName:            "ory_project_config.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       selectedImportID(strings.Join(attrs, ",")),
				ImportStateVerifyIgnore: commonIgnores,
			},
			// Turn all five off. The shared project had them off before the test.
			{
				Config: config("false"),
				Check:  checkAll("false"),
			},
		},
	})
}

// turnOffNewProjectDefaults removes both revoke_active_sessions hooks and sets
// the three OAuth2 feature flags to false through the API, and keeps every
// other hook. A run of TestAccProjectConfigResource_newProjectDefaults that
// fails before its last step then still leaves the shared project with all
// five off.
func turnOffNewProjectDefaults(t *testing.T) {
	t.Helper()

	c, err := acctest.GetOryClient()
	if err != nil {
		t.Logf("Warning: could not create client to turn off the new project defaults: %v", err)
		return
	}

	projectID := acctest.GetTestProjectID(t)
	patches := []ory.JsonPatch{}
	for _, flag := range []string{"resource_indicators_enabled", "strict_client_assertions", "token_hook_claim_replacement"} {
		patches = append(patches, ory.JsonPatch{Op: "replace", Path: "/services/oauth2/config/feature_flags/" + flag, Value: false})
	}
	for _, hooksPath := range []string{
		"/services/identity/config/selfservice/flows/settings/after/password/hooks",
		"/services/identity/config/selfservice/flows/recovery/after/hooks",
	} {
		value, _, err := acctest.ProjectConfigValue(t, projectID, hooksPath)
		if err != nil {
			t.Logf("Warning: could not read %s to turn off the new project defaults: %v", hooksPath, err)
			return
		}
		hooks, _ := value.([]interface{})
		kept := []interface{}{}
		for _, hook := range hooks {
			if entry, _ := hook.(map[string]interface{}); entry["hook"] != "revoke_active_sessions" {
				kept = append(kept, hook)
			}
		}
		patches = append(patches, ory.JsonPatch{Op: "replace", Path: hooksPath, Value: kept})
	}
	if _, err := c.PatchProject(context.Background(), projectID, patches); err != nil {
		t.Logf("Warning: failed to turn off the new project defaults: %v", err)
		return
	}
	t.Log("Turned off the new project defaults on the test project")
}

func TestAccProjectConfigResource_oauth2Advanced(t *testing.T) {
	// The pairwise salt is a write-only secret. The API accepts the write at
	// oidc.subject_identifiers.pairwise_salt and redacts the salt from project
	// revision responses, so the provider never reads it back and state holds
	// the configured value. The PlanOnly steps prove that neither the create
	// nor the rotation leaves a diff, and the import step ignores the attribute
	// because a redacted secret cannot be imported.
	const salt = "tf-acc-pairwise-salt"
	const rotatedSalt = "tf-acc-pairwise-salt-rotated"
	templateData := map[string]string{"PairwiseSalt": salt}
	rotatedData := map[string]string{"PairwiseSalt": rotatedSalt}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/oauth2_advanced.tf.tmpl", templateData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_grant_jwt_jti_optional", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_grant_jwt_iat_optional", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_exclude_not_before_claim", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oidc_subject_identifiers_pairwise_salt", salt),
				),
			},
			// Verify no perpetual diff: the redacted salt must not null state
			{
				Config:             acctest.LoadTestConfig(t, "testdata/oauth2_advanced.tf.tmpl", templateData),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			// Rotate the salt: update sends the new value and state follows the plan
			{
				Config: acctest.LoadTestConfig(t, "testdata/oauth2_advanced.tf.tmpl", rotatedData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "oidc_subject_identifiers_pairwise_salt", rotatedSalt),
				),
			},
			{
				Config:             acctest.LoadTestConfig(t, "testdata/oauth2_advanced.tf.tmpl", rotatedData),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"oauth2_grant_jwt_max_ttl",
					"oauth2_grant_jwt_jti_optional",
					"oauth2_grant_jwt_iat_optional",
					"oauth2_exclude_not_before_claim",
					"oauth2_client_credentials_default_grant_allowed_scope",
					"oidc_subject_identifiers_supported_types",
					"oidc_subject_identifiers_pairwise_salt",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
		},
	})
}

// TestAccProjectConfigResource_dynamicClientRegistrationDefaultAudience
// covers the default audience list added in spec v1.22.87: create, update,
// and a selected-field import. Dynamic registration itself stays disabled, so
// the shared project does not open its registration endpoint. The last step
// writes an empty list, which the API prunes, so the shared project ends
// without a default audience.
func TestAccProjectConfigResource_dynamicClientRegistrationDefaultAudience(t *testing.T) {
	const attr = "oidc_dynamic_client_registration_default_audience"
	config := func(audience string) string {
		return acctest.LoadTestConfig(t, "testdata/dynamic_client_registration.tf.tmpl", map[string]string{"DefaultAudience": audience})
	}
	one := `["https://api.example.com"]`
	two := `["https://api.example.com", "https://billing.example.com"]`

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config(one),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", attr+".#", "1"),
					resource.TestCheckResourceAttr("ory_project_config.test", attr+".0", "https://api.example.com"),
				),
			},
			{
				Config:             config(one),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			{
				Config: config(two),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", attr+".#", "2"),
					resource.TestCheckResourceAttr("ory_project_config.test", attr+".1", "https://billing.example.com"),
				),
			},
			{
				Config:             config(two),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			// The selected-field import must recover the stored list.
			{
				ResourceName:            "ory_project_config.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       selectedImportID(attr),
				ImportStateVerifyIgnore: []string{"cors_enabled", "selfservice_methods_password_config_min_password_length", "smtp_connection_uri"},
			},
			{
				Config: config("[]"),
				Check:  resource.TestCheckResourceAttr("ory_project_config.test", attr+".#", "0"),
			},
			{
				Config:             config("[]"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
		},
	})
}

// TestAccProjectConfigResource_loginBruteForceProtection covers the login
// brute force protection attributes added in spec v1.22.89 and the
// second_factor group added in spec v1.22.106: create with the throttle on, a
// selected-field import, an initial delay above the longest delay that the API
// rejects, and an update that turns the throttle off with new thresholds.
// Kratos only accepts the block with enabled and complete groups, so the
// template always sets every attribute. Turning the throttle on needs the
// Enterprise kratos_brute_force_protection feature, which the staging test
// workspace has. Destroy leaves the config in place, so the test ends with the
// throttle off; no acceptance test signs in.
func TestAccProjectConfigResource_loginBruteForceProtection(t *testing.T) {
	const prefix = "selfservice_flows_login_brute_force_protection_"
	config := func(enabled, identifierMaxFailures, identifierWindow, secondFactorMaxFailures, secondFactorWindow, secondFactorInitial string) string {
		return acctest.LoadTestConfig(t, "testdata/login_brute_force_protection.tf.tmpl", map[string]string{
			"Enabled":                 enabled,
			"IdentifierMaxFailures":   identifierMaxFailures,
			"IdentifierWindow":        identifierWindow,
			"SecondFactorMaxFailures": secondFactorMaxFailures,
			"SecondFactorWindow":      secondFactorWindow,
			"SecondFactorInitial":     secondFactorInitial,
		})
	}
	var fields []string
	for _, suffix := range []string{"enabled",
		"identifier_max_failures", "identifier_window", "identifier_exponential_backoff_initial", "identifier_exponential_backoff_max",
		"ip_max_failures", "ip_window", "ip_exponential_backoff_initial", "ip_exponential_backoff_max",
		"second_factor_max_failures", "second_factor_window", "second_factor_exponential_backoff_initial", "second_factor_exponential_backoff_max"} {
		fields = append(fields, prefix+suffix)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config("true", "50", "5m", "5", "5m", "1s"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"enabled", "true"),
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"identifier_max_failures", "50"),
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"identifier_window", "5m"),
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"ip_exponential_backoff_max", "1h"),
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"second_factor_max_failures", "5"),
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"second_factor_window", "5m"),
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"second_factor_exponential_backoff_initial", "1s"),
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"second_factor_exponential_backoff_max", "15m"),
				),
			},
			{
				Config:             config("true", "50", "5m", "5", "5m", "1s"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			// The selected-field import must recover every attribute as stored.
			{
				ResourceName:            "ory_project_config.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       selectedImportID(strings.Join(fields, ",")),
				ImportStateVerifyIgnore: []string{"cors_enabled", "selfservice_methods_password_config_min_password_length", "smtp_connection_uri"},
			},
			// The plan cannot compare two durations, so the API rejects an
			// initial delay above the longest delay with an HTTP 400.
			{
				Config:      config("true", "50", "5m", "5", "5m", "20m"),
				ExpectError: regexp.MustCompile(`second_factor\.exponential_backoff\.initial\s+must\s+not\s+exceed\s+max`),
			},
			{
				Config: config("false", "10", "1h30m", "3", "90s", "500ms"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"enabled", "false"),
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"identifier_max_failures", "10"),
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"identifier_window", "1h30m"),
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"second_factor_max_failures", "3"),
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"second_factor_window", "90s"),
					resource.TestCheckResourceAttr("ory_project_config.test", prefix+"second_factor_exponential_backoff_initial", "500ms"),
				),
			},
			{
				Config:             config("false", "10", "1h30m", "3", "90s", "500ms"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
		},
	})
}

func TestAccProjectConfigResource_emptyValues(t *testing.T) {
	// Issue #321: the API accepts empty lists/maps/strings and integer zero
	// with HTTP 200 and prunes them from the stored config, so the keys never
	// appear in any read. Nulling state on the missing keys produced a diff on
	// every plan that no apply could settle. The PlanOnly steps are the
	// regression proof.
	//
	// The bool covers another perpetual-diff class: enable_ax_v2 is reported
	// under the config key "enabled".
	createData := map[string]string{"EnableAXV2": "true"}
	// End at the server default, AX v2 off, so the shared acceptance project is
	// left in its default state.
	updateData := map[string]string{"EnableAXV2": "false"}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create — fails on unfixed code with "the refresh plan was not empty".
			{
				Config: acctest.LoadTestConfig(t, "testdata/empty_values.tf.tmpl", createData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_allowed_top_level_claims.#", "0"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_webfinger_oidc_discovery_supported_claims.#", "0"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_webfinger_oidc_discovery_supported_scope.#", "0"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oidc_dynamic_client_registration_default_scope.#", "0"),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_captcha_config_allowed_domains.#", "0"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_provider_headers.%", "0"),
					resource.TestCheckResourceAttr("ory_project_config.test", "oauth2_token_prefix", ""),
					resource.TestCheckResourceAttr("ory_project_config.test", "selfservice_methods_password_config_max_breaches", "0"),
					resource.TestCheckResourceAttr("ory_project_config.test", "enable_ax_v2", "true"),
				),
			},
			// Verify no perpetual diff after create
			{
				Config:             acctest.LoadTestConfig(t, "testdata/empty_values.tf.tmpl", createData),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			// Update flips the bool; the empty values stay put.
			{
				Config: acctest.LoadTestConfig(t, "testdata/empty_values.tf.tmpl", updateData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "enable_ax_v2", "false"),
				),
			},
			// Verify no perpetual diff after update
			{
				Config:             acctest.LoadTestConfig(t, "testdata/empty_values.tf.tmpl", updateData),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			// ImportState — import only sets id/project_id; Read only refreshes
			// fields that are non-null in state, so config attributes won't be
			// populated until apply.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"oauth2_allowed_top_level_claims",
					"oauth2_webfinger_oidc_discovery_supported_claims",
					"oauth2_webfinger_oidc_discovery_supported_scope",
					"oidc_dynamic_client_registration_default_scope",
					"selfservice_methods_captcha_config_allowed_domains",
					"oauth2_provider_headers",
					"oauth2_token_prefix",
					"selfservice_methods_password_config_max_breaches",
					"enable_ax_v2",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
		},
	})
}

func TestAccProjectConfigResource_welcomeScreenFlag(t *testing.T) {
	// disable_account_experience_welcome_screen is a top-level revision column
	// with no config document key: document patches to the spec-derived path
	// return HTTP 200 and are silently discarded. The provider writes it via
	// PATCH /normalized/projects/{id}/revision/{rev} and reads it back from
	// GET /normalized/projects/{id}. The PlanOnly steps prove the write is
	// really stored and read back unchanged (a discarded write would refresh
	// to the old value and show a diff), and the update step proves both
	// values round-trip on a real project.
	createData := map[string]string{"DisableWelcomeScreen": "true"}
	// End at false, the server default, so the shared acceptance project is
	// left in its default state.
	updateData := map[string]string{"DisableWelcomeScreen": "false"}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/welcome_screen.tf.tmpl", createData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_project_config.test", "id"),
					resource.TestCheckResourceAttr("ory_project_config.test", "disable_account_experience_welcome_screen", "true"),
				),
			},
			{
				Config:             acctest.LoadTestConfig(t, "testdata/welcome_screen.tf.tmpl", createData),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			{
				Config: acctest.LoadTestConfig(t, "testdata/welcome_screen.tf.tmpl", updateData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", "disable_account_experience_welcome_screen", "false"),
				),
			},
			{
				Config:             acctest.LoadTestConfig(t, "testdata/welcome_screen.tf.tmpl", updateData),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			// ImportState — import only sets id/project_id; the flag has no read
			// path, so it stays unset until the first apply.
			{
				ResourceName:      "ory_project_config.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"disable_account_experience_welcome_screen",
					"cors_enabled",
					"selfservice_methods_password_config_min_password_length",
					"smtp_connection_uri",
				},
			},
		},
	})
}

// TestAccProjectConfigResource_sessionWhoamiRules covers the session risk
// rules added in spec v1.22.93: create two rules, import, reorder and change
// them, see Ory reject an invalid CEL condition, and clear the list. Every
// apply is checked against the rules the API stores, in order. The rules need
// the Enterprise kratos_session_risk_rules feature, which the staging test
// workspace has. The conditions match only VPN, anonymizer, and botnet IP
// labels, so they cannot end a CI session. Destroy leaves the config in place,
// so the test ends with an empty list.
func TestAccProjectConfigResource_sessionWhoamiRules(t *testing.T) {
	const attr = "session_whoami_rules"
	config := func(rules ...string) string {
		return acctest.LoadTestConfig(t, "testdata/session_whoami_rules.tf.tmpl", map[string]string{"Rules": "[" + strings.Join(rules, ", ") + "]"})
	}
	vpn := `{ id = "vpn-step-up", condition = "'ory:vpn' in request.ip_labels", action = "require_aal2" }`
	botnet := `{ id = "botnet", condition = "'ory:botnet_cc' in request.ip_labels", action = "revoke" }`
	anonymous := `{ id = "vpn-step-up", condition = "'ory:vpn' in request.ip_labels || 'ory:anonymizer' in request.ip_labels", action = "revoke" }`
	invalid := `{ id = "typo", condition = "request.ipp == ''", action = "revoke" }`

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config(vpn, botnet),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", attr+".#", "2"),
					resource.TestCheckResourceAttr("ory_project_config.test", attr+".0.id", "vpn-step-up"),
					resource.TestCheckResourceAttr("ory_project_config.test", attr+".1.action", "revoke"),
					checkStoredSessionWhoamiRules(t, `[{"action":"require_aal2","condition":"'ory:vpn' in request.ip_labels","id":"vpn-step-up"},{"action":"revoke","condition":"'ory:botnet_cc' in request.ip_labels","id":"botnet"}]`),
				),
			},
			{
				Config:             config(vpn, botnet),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			// A project-ID import does not read nested attributes, and the
			// field-selected form rejects them, so the rules are not verified.
			{
				ResourceName:            "ory_project_config.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{attr, "cors_enabled", "selfservice_methods_password_config_min_password_length", "smtp_connection_uri"},
			},
			{
				Config: config(botnet, anonymous),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", attr+".#", "2"),
					resource.TestCheckResourceAttr("ory_project_config.test", attr+".0.id", "botnet"),
					resource.TestCheckResourceAttr("ory_project_config.test", attr+".1.action", "revoke"),
					checkStoredSessionWhoamiRules(t, `[{"action":"revoke","condition":"'ory:botnet_cc' in request.ip_labels","id":"botnet"},{"action":"revoke","condition":"'ory:vpn' in request.ip_labels || 'ory:anonymizer' in request.ip_labels","id":"vpn-step-up"}]`),
				),
			},
			{
				Config:             config(botnet, anonymous),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
			// Ory compiles each new or changed condition on save.
			{
				Config:      config(invalid),
				ExpectError: regexp.MustCompile(`undefined field 'ipp'`),
			},
			{
				Config: config(),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_project_config.test", attr+".#", "0"),
					checkStoredSessionWhoamiRules(t, ""),
				),
			},
			{
				Config:             config(),
				PlanOnly:           true,
				ExpectNonEmptyPlan: false,
			},
		},
	})
}

// checkStoredSessionWhoamiRules compares the rules the API stores with want,
// a JSON array with sorted keys. An empty want means the API stores no rules:
// it drops the key when the list is empty.
func checkStoredSessionWhoamiRules(t *testing.T, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		return acctest.Eventually(func() error {
			value, ok, err := acctest.ProjectConfigValue(t, acctest.GetTestProjectID(t), "/services/identity/config/session/whoami/rules")
			if err != nil {
				return err
			}
			got := ""
			if ok {
				raw, err := json.Marshal(value)
				if err != nil {
					return err
				}
				got = string(raw)
			}
			if got != want {
				return fmt.Errorf("API stores session risk rules %s, want %s", got, want)
			}
			return nil
		})
	}
}
