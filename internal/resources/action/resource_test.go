//go:build acceptance

package action_test

import (
	"context"
	"fmt"
	"os"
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

// TestAccActionResource_writeOnlyBasicAuth verifies that the basic-auth password
// supplied via webhook_auth_basic_auth_password_wo is sent to the API but never
// written to Terraform state, and that bumping the version trigger rotates it.
// Write-only arguments require Terraform 1.11+.
func TestAccActionResource_writeOnlyBasicAuth(t *testing.T) {
	hookPath := "/services/identity/config/selfservice/flows/registration/after/password/hooks"
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, testutil.ExampleWebhookURL+"/wo-basic-auth-webhook")
		},
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/write_only_basic_auth.tf.tmpl", map[string]string{
					"WebhookURL": testutil.ExampleWebhookURL,
					"Version":    "1",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_action.wo", "webhook_auth_type", "basic_auth"),
					resource.TestCheckResourceAttr("ory_action.wo", "webhook_auth_basic_auth_user", "webhook-user"),
					resource.TestCheckResourceAttr("ory_action.wo", "webhook_auth_basic_auth_password_wo_version", "1"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("ory_action.wo", tfjsonpath.New("webhook_auth_basic_auth_password_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue("ory_action.wo", tfjsonpath.New("webhook_auth_basic_auth_password"), knownvalue.Null()),
				},
			},
			// Rotate via version bump.
			{
				Config: acctest.LoadTestConfig(t, "testdata/write_only_basic_auth.tf.tmpl", map[string]string{
					"WebhookURL": testutil.ExampleWebhookURL,
					"Version":    "2",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_action.wo", "webhook_auth_basic_auth_password_wo_version", "2"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("ory_action.wo", tfjsonpath.New("webhook_auth_basic_auth_password_wo"), knownvalue.Null()),
				},
			},
			// Idempotency.
			{
				Config: acctest.LoadTestConfig(t, "testdata/write_only_basic_auth.tf.tmpl", map[string]string{
					"WebhookURL": testutil.ExampleWebhookURL,
					"Version":    "2",
				}),
				PlanOnly: true,
			},
		},
	})
}

// TestAccActionResource_writeOnlyAPIKey verifies the same for the api-key value
// supplied via webhook_auth_api_key_value_wo.
func TestAccActionResource_writeOnlyAPIKey(t *testing.T) {
	hookPath := "/services/identity/config/selfservice/flows/registration/after/password/hooks"
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, testutil.ExampleWebhookURL+"/wo-api-key-webhook")
		},
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/write_only_api_key.tf.tmpl", map[string]string{
					"WebhookURL": testutil.ExampleWebhookURL,
					"Version":    "1",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_action.wo", "webhook_auth_type", "api_key"),
					resource.TestCheckResourceAttr("ory_action.wo", "webhook_auth_api_key_name", "X-API-KEY"),
					resource.TestCheckResourceAttr("ory_action.wo", "webhook_auth_api_key_value_wo_version", "1"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("ory_action.wo", tfjsonpath.New("webhook_auth_api_key_value_wo"), knownvalue.Null()),
					statecheck.ExpectKnownValue("ory_action.wo", tfjsonpath.New("webhook_auth_api_key_value"), knownvalue.Null()),
				},
			},
			// Rotate via version bump.
			{
				Config: acctest.LoadTestConfig(t, "testdata/write_only_api_key.tf.tmpl", map[string]string{
					"WebhookURL": testutil.ExampleWebhookURL,
					"Version":    "2",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_action.wo", "webhook_auth_api_key_value_wo_version", "2"),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("ory_action.wo", tfjsonpath.New("webhook_auth_api_key_value_wo"), knownvalue.Null()),
				},
			},
			// Idempotency.
			{
				Config: acctest.LoadTestConfig(t, "testdata/write_only_api_key.tf.tmpl", map[string]string{
					"WebhookURL": testutil.ExampleWebhookURL,
					"Version":    "2",
				}),
				PlanOnly: true,
			},
		},
	})
}

// cleanupDanglingWebhook removes a specific webhook left behind by a previous
// failed test run. Only the matching webhook is removed; other hooks at the
// same path are preserved. hookPath must be a full JSON Patch path ending in
// "/hooks" (e.g. "/services/identity/config/selfservice/flows/registration/after/password/hooks").
func cleanupDanglingWebhook(t *testing.T, hookPath, webhookURL string) {
	t.Helper()

	hooksSlice, err := readRemoteHooks(t, hookPath)
	if err != nil {
		t.Logf("Warning: could not read hooks for cleanup: %v", err)
		return
	}
	if len(hooksSlice) == 0 {
		return
	}

	c, err := acctest.GetOryClient()
	if err != nil {
		t.Logf("Warning: could not create client for cleanup: %v", err)
		return
	}
	project := acctest.GetTestProject(t)
	ctx := context.Background()

	// Build a new hooks list without the dangling test webhook.
	filtered := make([]interface{}, 0, len(hooksSlice))
	found := false
	for _, h := range hooksSlice {
		hm, _ := h.(map[string]interface{})
		if hm["hook"] == "web_hook" {
			cfg, _ := hm["config"].(map[string]interface{})
			if url, _ := cfg["url"].(string); url == webhookURL {
				found = true
				continue // skip the dangling webhook
			}
		}
		filtered = append(filtered, h)
	}

	if !found {
		return
	}

	t.Logf("Cleaning up dangling webhook at %s: %s", hookPath, webhookURL)
	patches := []ory.JsonPatch{{
		Op:    "replace",
		Path:  hookPath,
		Value: filtered,
	}}
	_, err = c.PatchProject(ctx, project.ID, patches)
	if err != nil {
		t.Logf("Warning: failed to clean up dangling webhook: %v", err)
	}
}

// readRemoteHooks returns the hooks array the test project stores at hookPath.
// hookPath must be a full JSON Patch path ending in "/hooks". A path that does
// not exist yields an empty slice and no error, which is how the API reports a
// flow and method pair with no hooks configured.
func readRemoteHooks(t *testing.T, hookPath string) ([]interface{}, error) {
	t.Helper()

	c, err := acctest.GetOryClient()
	if err != nil {
		return nil, fmt.Errorf("could not create client: %w", err)
	}

	project := acctest.GetTestProject(t)
	p, err := c.GetProject(context.Background(), project.ID)
	if err != nil {
		return nil, fmt.Errorf("could not get project: %w", err)
	}

	var current interface{} = p.Services.Identity.Config
	if current == nil {
		return nil, nil
	}

	// Derive navigation segments from hookPath.
	// e.g. "/services/identity/config/selfservice/flows/registration/after/password/hooks"
	// → strip prefix "/services/identity/config/" and suffix "/hooks"
	// → segments: ["selfservice", "flows", "registration", "after", "password"]
	trimmed := strings.TrimPrefix(hookPath, "/services/identity/config/")
	trimmed = strings.TrimSuffix(trimmed, "/hooks")

	for _, seg := range strings.Split(trimmed, "/") {
		m, ok := current.(map[string]interface{})
		if !ok {
			return nil, nil
		}
		current = m[seg]
		if current == nil {
			return nil, nil
		}
	}

	m, ok := current.(map[string]interface{})
	if !ok {
		return nil, nil
	}
	hooks, _ := m["hooks"].([]interface{})
	return hooks, nil
}

// checkWebhookDestroyed reports whether the webhook is gone from hookPath while
// the hooks Ory manages itself at that path are still there. Deleting an action
// is a read-modify-write of a shared array, so a delete that took the built-in
// hooks with it would pass a state-only check.
//
// GetProject is eventually consistent, so the read is retried for a bounded
// window before the check is treated as a failure.
func checkWebhookDestroyed(t *testing.T, hookPath, webhookURL string, keepHooks []string) resource.TestCheckFunc {
	const (
		attempts = 15
		interval = 2 * time.Second
	)

	return func(*terraform.State) error {
		var lastErr error
		for i := 0; i < attempts; i++ {
			if i > 0 {
				time.Sleep(interval)
			}
			lastErr = webhookAbsentFrom(t, hookPath, webhookURL, keepHooks)
			if lastErr == nil {
				return nil
			}
		}
		return lastErr
	}
}

// webhookAbsentFrom performs a single check of the post-destroy expectation.
func webhookAbsentFrom(t *testing.T, hookPath, webhookURL string, keepHooks []string) error {
	hooks, err := readRemoteHooks(t, hookPath)
	if err != nil {
		return err
	}

	remaining := make(map[string]bool, len(hooks))
	for _, h := range hooks {
		hm, _ := h.(map[string]interface{})
		name, _ := hm["hook"].(string)
		remaining[name] = true
		if name != "web_hook" {
			continue
		}
		cfg, _ := hm["config"].(map[string]interface{})
		if url, _ := cfg["url"].(string); url == webhookURL {
			return fmt.Errorf("webhook %s is still configured at %s after destroy", webhookURL, hookPath)
		}
	}

	for _, name := range keepHooks {
		if !remaining[name] {
			return fmt.Errorf("destroy removed the %q hook from %s, which it does not own", name, hookPath)
		}
	}
	return nil
}

func TestAccActionResource_basic(t *testing.T) {
	webhookURL := testutil.ExampleWebhookURL + "/user-registered"
	hookPath := "/services/identity/config/selfservice/flows/registration/after/password/hooks"

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, webhookURL)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create and Read
			{
				Config: acctest.LoadTestConfig(t, "testdata/basic.tf.tmpl", map[string]string{"WebhookURL": testutil.ExampleWebhookURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_action.test", "id"),
					resource.TestCheckResourceAttr("ory_action.test", "flow", "registration"),
					resource.TestCheckResourceAttr("ory_action.test", "timing", "after"),
					resource.TestCheckResourceAttr("ory_action.test", "auth_method", "password"),
					resource.TestCheckResourceAttr("ory_action.test", "method", "POST"),
				),
			},
			// Import using the new 6-part format: project_id:flow:timing:auth_method:method:url
			{
				ResourceName:      "ory_action.test",
				ImportState:       true,
				ImportStateIdFunc: actionImportStateIDFunc,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccActionResource_bodyUpdateAfterOutOfBandChange is the regression test
// for issue #449. The config leaves project_id to the provider default, so a
// body change used to plan a destroy and create. The delete then removed the
// hook at the array index the provider had cached. After another writer added
// a hook in front of it, that index pointed at a different hook: the delete
// removed the wrong hook, and the create failed with "Hook Already Exists".
// The body change must now update the hook in place, and the update and the
// destroy must change only this action's hook while the provider's cached view
// of the array is stale.
func TestAccActionResource_bodyUpdateAfterOutOfBandChange(t *testing.T) {
	webhookURL := testutil.ExampleWebhookURL + "/body-update"
	otherURL := testutil.ExampleWebhookURL + "/body-update-out-of-band"
	hookPath := "/services/identity/config/selfservice/flows/registration/after/password/hooks"
	config := func(version string) string {
		return acctest.LoadTestConfig(t, "testdata/body_update.tf.tmpl", map[string]string{
			"WebhookURL": testutil.ExampleWebhookURL,
			"Version":    version,
		})
	}
	// baseline lists the hooks at hookPath that this test does not own.
	var baseline []string
	others := func() []string {
		return slices.DeleteFunc(hookNames(t, hookPath), func(n string) bool { return n == webhookURL })
	}

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, webhookURL)
			cleanupDanglingWebhook(t, hookPath, otherURL)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			checkWebhookDestroyed(t, hookPath, webhookURL, nil),
			func(*terraform.State) error {
				if got := hookNames(t, hookPath); !slices.Equal(got, baseline) {
					return fmt.Errorf("the destroy changed other hooks at %s:\nwant: %v\ngot:  %v", hookPath, baseline, got)
				}
				return nil
			},
		),
		Steps: []resource.TestStep{
			{
				Config: config("1"),
				Check:  allParallelHooksExist(hookPath, []string{webhookURL}),
			},
			{
				// Another writer, such as the Ory Console, adds a hook in front of
				// this one. It uses a separate client, so the provider's cached
				// view of the project does not include the new hook.
				PreConfig: func() {
					t.Cleanup(func() { cleanupDanglingWebhook(t, hookPath, otherURL) })
					baseline = others()
					prependWebhook(t, hookPath, otherURL)
				},
				Config: config("2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("ory_action.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: func(*terraform.State) error {
					names := hookNames(t, hookPath)
					if n := slices.Index(names, webhookURL); n < 0 || slices.Contains(names[n+1:], webhookURL) {
						return fmt.Errorf("want the webhook %s exactly once at %s, got %v", webhookURL, hookPath, names)
					}
					if want, got := append([]string{otherURL}, baseline...), others(); !slices.Equal(got, want) {
						return fmt.Errorf("the update changed other hooks at %s:\nwant: %v\ngot:  %v", hookPath, want, got)
					}
					return nil
				},
			},
			{
				// The other writer removes its hook again, so the destroy after
				// this step starts from a stale view with this hook one index off.
				PreConfig:         func() { cleanupDanglingWebhook(t, hookPath, otherURL) },
				ResourceName:      "ory_action.test",
				ImportState:       true,
				ImportStateIdFunc: actionImportStateIDFunc,
				ImportStateVerify: true,
				// The API stores the body as an object storage URL, so an import
				// cannot recover the Jsonnet source.
				ImportStateVerifyIgnore: []string{"body"},
			},
		},
	})
}

// prependWebhook adds a webhook at the front of the hooks array at hookPath
// with the test client, the way another writer such as the Ory Console would.
func prependWebhook(t *testing.T, hookPath, webhookURL string) {
	t.Helper()

	c, err := acctest.GetOryClient()
	require.NoError(t, err)
	_, err = c.PatchProject(context.Background(), acctest.GetTestProject(t).ID, []ory.JsonPatch{{
		Op:   "add",
		Path: hookPath + "/0",
		Value: map[string]interface{}{
			"hook":   "web_hook",
			"config": map[string]interface{}{"url": webhookURL, "method": "POST"},
		},
	}})
	require.NoError(t, err)
}

// hookNames lists the hooks at hookPath in order. A webhook is listed by its
// URL, any other hook by its name.
func hookNames(t *testing.T, hookPath string) []string {
	t.Helper()

	hooks, err := readRemoteHooks(t, hookPath)
	require.NoError(t, err)
	names := make([]string, 0, len(hooks))
	for _, h := range hooks {
		hm, _ := h.(map[string]interface{})
		name, _ := hm["hook"].(string)
		if name == "web_hook" {
			cfg, _ := hm["config"].(map[string]interface{})
			name, _ = cfg["url"].(string)
		}
		names = append(names, name)
	}
	return names
}

// TestAccActionResource_samlLogin is the regression test for issue #305: the
// SAML authentication method is offered in the Ory Console UI for after-login
// hooks but the provider's auth_method validator rejected "saml". This exercises
// create, read, import, and delete of a webhook bound to the SAML method on the
// login flow (stored at .../login/after/saml/hooks, alongside any organization
// hook already configured for SAML SSO).
func TestAccActionResource_samlLogin(t *testing.T) {
	webhookURL := testutil.ExampleWebhookURL + "/saml-after-login"
	hookPath := "/services/identity/config/selfservice/flows/login/after/saml/hooks"

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, webhookURL)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create and Read
			{
				Config: acctest.LoadTestConfig(t, "testdata/saml_login.tf.tmpl", map[string]string{"WebhookURL": testutil.ExampleWebhookURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_action.test", "id"),
					resource.TestCheckResourceAttr("ory_action.test", "flow", "login"),
					resource.TestCheckResourceAttr("ory_action.test", "timing", "after"),
					resource.TestCheckResourceAttr("ory_action.test", "auth_method", "saml"),
					resource.TestCheckResourceAttr("ory_action.test", "method", "POST"),
				),
			},
			// Import using the 6-part format: project_id:flow:timing:auth_method:method:url
			{
				ResourceName:      "ory_action.test",
				ImportState:       true,
				ImportStateIdFunc: actionImportStateIDFunc,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccActionResource_settingsProfile is the regression test for issue #328:
// the Ory API stores settings:after:profile hooks under the "profile"
// authentication method, but the provider's auth_method validator rejected
// "profile", making those webhooks unmanageable. This exercises create, read,
// update, import, and delete of a webhook bound to the profile method on the
// settings flow (stored at .../settings/after/profile/hooks, alongside the
// built-in verify_new_address and organization hooks configured there).
// project_id is set explicitly here. TestAccActionResource_bodyUpdateAfterOutOfBandChange
// covers an in-place update with the provider default.
func TestAccActionResource_settingsProfile(t *testing.T) {
	projectID := os.Getenv("ORY_PROJECT_ID")
	if projectID == "" {
		t.Skip("ORY_PROJECT_ID must be set to exercise the in-place update step")
	}

	webhookURL := testutil.ExampleWebhookURL + "/profile-after-settings"
	hookPath := "/services/identity/config/selfservice/flows/settings/after/profile/hooks"
	configData := map[string]string{
		"ProjectID":  projectID,
		"WebhookURL": testutil.ExampleWebhookURL,
	}

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, webhookURL)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		// Ory manages verify_new_address and organization at this path, so the
		// delete must remove only the webhook.
		CheckDestroy: checkWebhookDestroyed(t, hookPath, webhookURL,
			[]string{"verify_new_address", "organization"}),
		Steps: []resource.TestStep{
			// Create and Read
			{
				Config: acctest.LoadTestConfig(t, "testdata/settings_profile.tf.tmpl", configData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_action.test", "id"),
					resource.TestCheckResourceAttr("ory_action.test", "flow", "settings"),
					resource.TestCheckResourceAttr("ory_action.test", "timing", "after"),
					resource.TestCheckResourceAttr("ory_action.test", "auth_method", "profile"),
					resource.TestCheckResourceAttr("ory_action.test", "method", "POST"),
					resource.TestCheckResourceAttr("ory_action.test", "url", webhookURL),
				),
			},
			// Update: the url and auth_method are unchanged, so the hook is patched
			// at its existing index under the profile method.
			{
				Config: acctest.LoadTestConfig(t, "testdata/settings_profile_updated.tf.tmpl", configData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_action.test", "auth_method", "profile"),
					resource.TestCheckResourceAttr("ory_action.test", "response_parse", "true"),
					resource.TestCheckResourceAttr("ory_action.test", "can_interrupt", "true"),
				),
			},
			// Import using the 6-part format: project_id:flow:timing:auth_method:method:url
			{
				ResourceName:      "ory_action.test",
				ImportState:       true,
				ImportStateIdFunc: actionImportStateIDFunc,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccActionResource_beforeTiming is the regression test for issue #280:
// before-timing actions could not be imported because the url's own colons
// (https://...) broke the segment-counting import ID parser. Both documented
// before formats are exercised: with an explicit method and the legacy form
// without one. The webhook url also embeds a nested scheme in a query param
// (?redirect=https://...) to guard against the method detector mistaking it for
// an invalid HTTP method when the method segment is omitted.
func TestAccActionResource_beforeTiming(t *testing.T) {
	webhookURL := testutil.ExampleWebhookURL + "/before-login?redirect=https://callback.example.com"
	hookPath := "/services/identity/config/selfservice/flows/login/before/hooks"

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, webhookURL)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create and Read
			{
				Config: acctest.LoadTestConfig(t, "testdata/before_login.tf.tmpl", map[string]string{"WebhookURL": testutil.ExampleWebhookURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_action.test", "id"),
					resource.TestCheckResourceAttr("ory_action.test", "flow", "login"),
					resource.TestCheckResourceAttr("ory_action.test", "timing", "before"),
					resource.TestCheckResourceAttr("ory_action.test", "method", "POST"),
				),
			},
			// Import using the documented format: project_id:flow:before:method:url
			{
				ResourceName:      "ory_action.test",
				ImportState:       true,
				ImportStateIdFunc: noAuthMethodImportStateIDFunc(true),
				ImportStateVerify: true,
			},
			// Import using the legacy format without method: project_id:flow:before:url
			{
				ResourceName:      "ory_action.test",
				ImportState:       true,
				ImportStateIdFunc: noAuthMethodImportStateIDFunc(false),
				ImportStateVerify: true,
			},
		},
	})
}

// noAuthMethodImportStateIDFunc builds an import ID without the auth_method
// segment, the layout used by before-timing and failure-timing hooks, with or
// without the optional method segment.
func noAuthMethodImportStateIDFunc(includeMethod bool) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources["ory_action.test"]
		if !ok {
			return "", fmt.Errorf("resource not found: ory_action.test")
		}
		projectID := rs.Primary.Attributes["project_id"]
		flow := rs.Primary.Attributes["flow"]
		timing := rs.Primary.Attributes["timing"]
		url := rs.Primary.Attributes["url"]
		if includeMethod {
			return fmt.Sprintf("%s:%s:%s:%s:%s", projectID, flow, timing, rs.Primary.Attributes["method"], url), nil
		}
		return fmt.Sprintf("%s:%s:%s:%s", projectID, flow, timing, url), nil
	}
}

// TestAccActionResource_loginFailure exercises create, read, update, import, and
// delete of a login failure hook (timing = "failure"). Ory stores these in the
// flat selfservice.flows.login.failure.hooks array with no auth-method level,
// and leaves the failure key out of the config until it holds a hook. Ory runs
// failure hooks in the background, so the hook keeps response_parse and
// can_interrupt at false.
func TestAccActionResource_loginFailure(t *testing.T) {
	// AccPreCheck initializes the test project, creating one when the
	// environment names none, so the project ID is known for the config.
	acctest.AccPreCheck(t)
	projectID := acctest.GetTestProjectID(t)

	webhookURL := testutil.ExampleWebhookURL + "/login-failure"
	hookPath := "/services/identity/config/selfservice/flows/login/failure/hooks"
	configData := map[string]string{
		"ProjectID":  projectID,
		"WebhookURL": testutil.ExampleWebhookURL,
	}

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, webhookURL)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		CheckDestroy:             checkWebhookDestroyed(t, hookPath, webhookURL, nil),
		Steps: []resource.TestStep{
			// Create and Read
			{
				Config: acctest.LoadTestConfig(t, "testdata/login_failure.tf.tmpl", configData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_action.test", "id"),
					resource.TestCheckResourceAttr("ory_action.test", "flow", "login"),
					resource.TestCheckResourceAttr("ory_action.test", "timing", "failure"),
					resource.TestCheckResourceAttr("ory_action.test", "method", "POST"),
					resource.TestCheckResourceAttr("ory_action.test", "url", webhookURL),
					resource.TestCheckResourceAttr("ory_action.test", "response_ignore", "false"),
					resource.TestCheckResourceAttr("ory_action.test", "response_parse", "false"),
					resource.TestCheckResourceAttr("ory_action.test", "can_interrupt", "false"),
					// Pin the storage location: the hook must land in the flat
					// failure array, not under an auth method.
					allParallelHooksExist(hookPath, []string{webhookURL}),
				),
			},
			// Update: the url is unchanged, so the hook is patched in place at
			// its existing index in the failure array.
			{
				Config: acctest.LoadTestConfig(t, "testdata/login_failure_updated.tf.tmpl", configData),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("ory_action.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_action.test", "method", "PUT"),
					resource.TestCheckResourceAttr("ory_action.test", "response_ignore", "true"),
					allParallelHooksExist(hookPath, []string{webhookURL}),
				),
			},
			// Import using the documented format: project_id:login:failure:method:url
			{
				ResourceName:      "ory_action.test",
				ImportState:       true,
				ImportStateIdFunc: noAuthMethodImportStateIDFunc(true),
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccActionResource_loginSubmit exercises create, read, update, import, and
// delete of a login submit hook (timing = "submit"). Ory stores these in the
// flat selfservice.flows.login.submit.hooks array with no auth-method level,
// and leaves the submit key out of the config until it holds a hook. The hook
// starts as a blocking hook (can_interrupt = true) and changes in place to a
// background hook (response_ignore = true). project_id is set explicitly so the
// update step is an in-place Update rather than a replace.
func TestAccActionResource_loginSubmit(t *testing.T) {
	// AccPreCheck initializes the test project, creating one when the
	// environment names none, so the project ID is known for the config.
	acctest.AccPreCheck(t)
	projectID := acctest.GetTestProjectID(t)

	webhookURL := testutil.ExampleWebhookURL + "/login-submit"
	hookPath := "/services/identity/config/selfservice/flows/login/submit/hooks"
	configData := map[string]string{
		"ProjectID":  projectID,
		"WebhookURL": testutil.ExampleWebhookURL,
	}

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, webhookURL)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		CheckDestroy:             checkWebhookDestroyed(t, hookPath, webhookURL, nil),
		Steps: []resource.TestStep{
			// Create and Read a hook that can block the submission.
			{
				Config: acctest.LoadTestConfig(t, "testdata/login_submit.tf.tmpl", configData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_action.test", "id"),
					resource.TestCheckResourceAttr("ory_action.test", "flow", "login"),
					resource.TestCheckResourceAttr("ory_action.test", "timing", "submit"),
					resource.TestCheckResourceAttr("ory_action.test", "method", "POST"),
					resource.TestCheckResourceAttr("ory_action.test", "url", webhookURL),
					resource.TestCheckResourceAttr("ory_action.test", "response_ignore", "false"),
					resource.TestCheckResourceAttr("ory_action.test", "response_parse", "false"),
					resource.TestCheckResourceAttr("ory_action.test", "can_interrupt", "true"),
					// Pin the storage location: the hook must land in the flat
					// submit array, not under an auth method.
					allParallelHooksExist(hookPath, []string{webhookURL}),
				),
			},
			// Update: the url is unchanged, so the hook is patched in place at
			// its existing index in the submit array.
			{
				Config: acctest.LoadTestConfig(t, "testdata/login_submit_updated.tf.tmpl", configData),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("ory_action.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_action.test", "method", "PUT"),
					resource.TestCheckResourceAttr("ory_action.test", "response_ignore", "true"),
					resource.TestCheckResourceAttr("ory_action.test", "can_interrupt", "false"),
					allParallelHooksExist(hookPath, []string{webhookURL}),
				),
			},
			// Import using the documented format: project_id:login:submit:method:url
			{
				ResourceName:      "ory_action.test",
				ImportState:       true,
				ImportStateIdFunc: noAuthMethodImportStateIDFunc(true),
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccActionResource_verificationFlow is the regression test for issue #241:
// the verification flow's "after" hooks are stored in a flat array at
// .../verification/after/hooks (no auth_method level). Before the fix, the
// provider PATCHed to .../verification/after/password/hooks, which the API
// accepted with 200 but silently dropped — failing with "Hook not found in
// PatchProject response". This exercises create, read, update, import, delete.
func TestAccActionResource_verificationFlow(t *testing.T) {
	hookPath := "/services/identity/config/selfservice/flows/verification/after/hooks"
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, testutil.ExampleWebhookURL+"/verification-after")
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create and Read
			{
				Config: acctest.LoadTestConfig(t, "testdata/verification.tf.tmpl", map[string]string{"WebhookURL": testutil.ExampleWebhookURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_action.test", "id"),
					resource.TestCheckResourceAttr("ory_action.test", "flow", "verification"),
					resource.TestCheckResourceAttr("ory_action.test", "timing", "after"),
					resource.TestCheckResourceAttr("ory_action.test", "method", "POST"),
					resource.TestCheckResourceAttr("ory_action.test", "response_ignore", "false"),
				),
			},
			// Import (auth_method defaults to "password" in the composite ID but is ignored for this flow)
			{
				ResourceName:      "ory_action.test",
				ImportState:       true,
				ImportStateIdFunc: actionImportStateIDFunc,
				ImportStateVerify: true,
			},
			// Update an in-place attribute
			{
				Config: acctest.LoadTestConfig(t, "testdata/verification_updated.tf.tmpl", map[string]string{"WebhookURL": testutil.ExampleWebhookURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_action.test", "response_ignore", "true"),
				),
			},
		},
	})
}

// TestAccActionResource_recoveryFlow verifies the recovery flow (also flat,
// no auth_method level) creates, reads, and imports correctly. See issue #241.
func TestAccActionResource_recoveryFlow(t *testing.T) {
	hookPath := "/services/identity/config/selfservice/flows/recovery/after/hooks"
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, testutil.ExampleWebhookURL+"/recovery-after")
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create and Read
			{
				Config: acctest.LoadTestConfig(t, "testdata/recovery.tf.tmpl", map[string]string{"WebhookURL": testutil.ExampleWebhookURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_action.test", "id"),
					resource.TestCheckResourceAttr("ory_action.test", "flow", "recovery"),
					resource.TestCheckResourceAttr("ory_action.test", "timing", "after"),
					resource.TestCheckResourceAttr("ory_action.test", "method", "POST"),
				),
			},
			// Import
			{
				ResourceName:      "ory_action.test",
				ImportState:       true,
				ImportStateIdFunc: actionImportStateIDFunc,
				ImportStateVerify: true,
			},
		},
	})
}

func actionImportStateIDFunc(s *terraform.State) (string, error) {
	rs, ok := s.RootModule().Resources["ory_action.test"]
	if !ok {
		return "", fmt.Errorf("resource not found: ory_action.test")
	}
	projectID := rs.Primary.Attributes["project_id"]
	flow := rs.Primary.Attributes["flow"]
	timing := rs.Primary.Attributes["timing"]
	authMethod := rs.Primary.Attributes["auth_method"]
	method := rs.Primary.Attributes["method"]
	url := rs.Primary.Attributes["url"]
	return fmt.Sprintf("%s:%s:%s:%s:%s:%s", projectID, flow, timing, authMethod, method, url), nil
}

func TestAccActionResource_withBasicAuth(t *testing.T) {
	hookPath := "/services/identity/config/selfservice/flows/registration/after/password/hooks"
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, testutil.ExampleWebhookURL+"/basic-auth-webhook")
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create with basic auth
			{
				Config: acctest.LoadTestConfig(t, "testdata/with_basic_auth.tf.tmpl", map[string]string{"WebhookURL": testutil.ExampleWebhookURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_action.test", "id"),
					resource.TestCheckResourceAttr("ory_action.test", "flow", "registration"),
					resource.TestCheckResourceAttr("ory_action.test", "timing", "after"),
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_type", "basic_auth"),
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_basic_auth_user", "webhook-user"),
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_basic_auth_password", "webhook-password"),
				),
			},
			// Import
			{
				ResourceName:      "ory_action.test",
				ImportState:       true,
				ImportStateIdFunc: actionImportStateIDFunc,
				ImportStateVerify: true,
				// Sensitive fields may not be returned by the API
				ImportStateVerifyIgnore: []string{
					"webhook_auth_basic_auth_password",
				},
			},
			// Update auth credentials
			{
				Config: acctest.LoadTestConfig(t, "testdata/with_basic_auth_updated.tf.tmpl", map[string]string{"WebhookURL": testutil.ExampleWebhookURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_type", "basic_auth"),
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_basic_auth_user", "updated-user"),
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_basic_auth_password", "updated-password"),
				),
			},
		},
	})
}

// TestAccActionResource_parallel verifies that creating and destroying multiple
// actions in the same flow/timing/auth_method does not suffer from
// read-modify-write races. Without per-project serialization, Terraform's
// default parallelism causes concurrent goroutines to read the same hooks
// array, append their own hook, and replace the array — so the last writer
// wins and the other hooks are silently dropped. See issue #189.
func TestAccActionResource_parallel(t *testing.T) {
	hookPath := "/services/identity/config/selfservice/flows/registration/after/password/hooks"
	urls := []string{
		testutil.ExampleWebhookURL + "/parallel-a",
		testutil.ExampleWebhookURL + "/parallel-b",
		testutil.ExampleWebhookURL + "/parallel-c",
		testutil.ExampleWebhookURL + "/parallel-d",
	}

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			for _, u := range urls {
				cleanupDanglingWebhook(t, hookPath, u)
			}
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/parallel.tf.tmpl", map[string]string{"WebhookURL": testutil.ExampleWebhookURL}),
				Check:  allParallelHooksExist(hookPath, urls),
			},
		},
	})
}

// allParallelHooksExist asserts that every URL in urls is present in the hooks
// array at hookPath on the test project. This is the invariant issue #189
// breaks: all resources report success, but only some of them actually landed.
func allParallelHooksExist(hookPath string, urls []string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		c, err := acctest.GetOryClient()
		if err != nil {
			return fmt.Errorf("could not create client: %w", err)
		}

		var projectID string
		for _, rs := range s.RootModule().Resources {
			if pid := rs.Primary.Attributes["project_id"]; pid != "" {
				projectID = pid
				break
			}
		}
		if projectID == "" {
			return fmt.Errorf("no project_id found in state")
		}

		ctx := context.Background()
		p, err := c.GetProject(ctx, projectID)
		if err != nil {
			return fmt.Errorf("could not get project: %w", err)
		}

		trimmed := strings.TrimPrefix(hookPath, "/services/identity/config/")
		trimmed = strings.TrimSuffix(trimmed, "/hooks")
		segments := strings.Split(trimmed, "/")

		var current interface{} = p.Services.Identity.Config
		for _, seg := range segments {
			m, ok := current.(map[string]interface{})
			if !ok {
				return fmt.Errorf("unexpected type at segment %q", seg)
			}
			current = m[seg]
			if current == nil {
				return fmt.Errorf("nothing found at segment %q", seg)
			}
		}
		hooks, _ := current.(map[string]interface{})["hooks"].([]interface{})

		found := make(map[string]bool, len(urls))
		for _, h := range hooks {
			hm, _ := h.(map[string]interface{})
			if hm["hook"] != "web_hook" {
				continue
			}
			cfg, _ := hm["config"].(map[string]interface{})
			if url, _ := cfg["url"].(string); url != "" {
				found[url] = true
			}
		}

		for _, u := range urls {
			if !found[u] {
				return fmt.Errorf("expected webhook %q to exist at %s but it was not found (race condition clobbered it)", u, hookPath)
			}
		}
		return nil
	}
}

func TestAccActionResource_withAPIKeyAuth(t *testing.T) {
	hookPath := "/services/identity/config/selfservice/flows/registration/after/password/hooks"
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			cleanupDanglingWebhook(t, hookPath, testutil.ExampleWebhookURL+"/api-key-webhook")
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create with API key auth
			{
				Config: acctest.LoadTestConfig(t, "testdata/with_api_key_auth.tf.tmpl", map[string]string{"WebhookURL": testutil.ExampleWebhookURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_action.test", "id"),
					resource.TestCheckResourceAttr("ory_action.test", "flow", "registration"),
					resource.TestCheckResourceAttr("ory_action.test", "timing", "after"),
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_type", "api_key"),
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_api_key_name", "X-API-KEY"),
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_api_key_value", "test-api-key-value"),
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_api_key_in", "header"),
				),
			},
			// Import
			{
				ResourceName:      "ory_action.test",
				ImportState:       true,
				ImportStateIdFunc: actionImportStateIDFunc,
				ImportStateVerify: true,
				// Sensitive fields may not be returned by the API
				ImportStateVerifyIgnore: []string{
					"webhook_auth_api_key_value",
				},
			},
			// Update to cookie-based API key
			{
				Config: acctest.LoadTestConfig(t, "testdata/with_api_key_auth_updated.tf.tmpl", map[string]string{"WebhookURL": testutil.ExampleWebhookURL}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_type", "api_key"),
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_api_key_name", "X-Custom-Auth"),
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_api_key_value", "updated-api-key-value"),
					resource.TestCheckResourceAttr("ory_action.test", "webhook_auth_api_key_in", "cookie"),
				),
			},
		},
	})
}
