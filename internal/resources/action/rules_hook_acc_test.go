//go:build acceptance

package action_test

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	ory "github.com/ory/client-go"
	"github.com/stretchr/testify/require"

	"github.com/ory/terraform-provider-ory/internal/acctest"
	"github.com/ory/terraform-provider-ory/internal/testutil"
)

// Rules for the tests. The conditions never match in CI: no runner is in
// Antarctica or on Bouvet Island, and Ory sets no IP label named tf-acc-never.
const (
	ruleGeo = `{
    id        = "geo"
    condition = "request.location.country in ['AQ', 'BV']"
    action    = "block"
    reason    = "'Registrations from ' + request.location.country + ' are not possible.'"
  }`
	ruleLabel = `{
    id        = "label"
    condition = "'tf-acc-never' in request.ip_labels"
    action    = "block"
  }`
	ruleStepUp = `{
    id        = "step-up"
    condition = "'tf-acc-never' in request.ip_labels"
    action    = "require_aal2"
  }`
)

func rulesHookConfig(t *testing.T, flow, timing, authMethod string, rules ...string) string {
	t.Helper()
	list := "["
	for _, r := range rules {
		list += "\n  " + r + ","
	}
	return acctest.LoadTestConfig(t, "testdata/rules_hook.tf.tmpl", map[string]string{
		"ProjectID": acctest.GetTestProjectID(t), "Flow": flow, "Timing": timing,
		"AuthMethod": authMethod, "Rules": list + "\n  ]",
	})
}

// removeRulesHook removes a rules hook that an earlier failed run left at
// hookPath, because a hook list holds at most one.
func removeRulesHook(t *testing.T, hookPath string) {
	t.Helper()
	names := hookNames(t, hookPath)
	for i, name := range names {
		if name != "rules" {
			continue
		}
		c, err := acctest.GetOryClient()
		require.NoError(t, err)
		t.Logf("Removing a dangling rules hook at %s", hookPath)
		_, err = c.PatchProject(context.Background(), acctest.GetTestProject(t).ID, []ory.JsonPatch{{
			Op: "remove", Path: fmt.Sprintf("%s/%d", hookPath, i),
		}})
		require.NoError(t, err)
		return
	}
}

// eventually retries check while GetProject converges, with the same window
// as checkWebhookDestroyed.
func eventually(check func() error) resource.TestCheckFunc {
	return func(*terraform.State) error {
		var err error
		for i := 0; i < 15; i++ {
			if i > 0 {
				time.Sleep(2 * time.Second)
			}
			if err = check(); err == nil {
				return nil
			}
		}
		return err
	}
}

// rulesHookFirst checks that the rules hook is the first hook at hookPath and
// that the hook named keep is still there.
func rulesHookFirst(t *testing.T, hookPath, keep string) resource.TestCheckFunc {
	return eventually(func() error {
		names := hookNames(t, hookPath)
		if len(names) == 0 || names[0] != "rules" {
			return fmt.Errorf("expected the rules hook first at %s, got %v", hookPath, names)
		}
		if keep != "" && !slices.Contains(names, keep) {
			return fmt.Errorf("expected %s to stay at %s, got %v", keep, hookPath, names)
		}
		return nil
	})
}

// rulesHookDestroyed checks that the rules hook is gone from hookPath and that
// the hook named keep is still there.
func rulesHookDestroyed(t *testing.T, hookPath, keep string) resource.TestCheckFunc {
	return eventually(func() error {
		names := hookNames(t, hookPath)
		if slices.Contains(names, "rules") {
			return fmt.Errorf("expected no rules hook at %s, got %v", hookPath, names)
		}
		if keep != "" && !slices.Contains(names, keep) {
			return fmt.Errorf("expected %s to stay at %s, got %v", keep, hookPath, names)
		}
		return nil
	})
}

// TestAccRulesHookResource_registrationBefore covers a rules hook in a hook
// list without methods. The list already holds a webhook, which must stay
// behind the rules hook through create, update and delete. The test also
// imports the hook, updates the rules in place and sees the API reject a
// condition that does not compile.
func TestAccRulesHookResource_registrationBefore(t *testing.T) {
	acctest.AccPreCheck(t)
	const name = "ory_rules_hook.test"
	hookPath := "/services/identity/config/selfservice/flows/registration/before/hooks"
	neighbor := testutil.ExampleWebhookURL + "/rules-hook-neighbor"
	t.Cleanup(func() { cleanupDanglingWebhook(t, hookPath, neighbor) })

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			removeRulesHook(t, hookPath)
			cleanupDanglingWebhook(t, hookPath, neighbor)
			prependWebhook(t, hookPath, neighbor)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		CheckDestroy:             rulesHookDestroyed(t, hookPath, neighbor),
		Steps: []resource.TestStep{
			{
				Config: rulesHookConfig(t, "registration", "before", "", ruleGeo, ruleLabel),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "id", acctest.GetTestProjectID(t)+":registration:before"),
					resource.TestCheckResourceAttr(name, "rules.#", "2"),
					resource.TestCheckResourceAttr(name, "rules.0.id", "geo"),
					resource.TestCheckResourceAttr(name, "rules.0.action", "block"),
					resource.TestCheckResourceAttr(name, "rules.0.reason", "'Registrations from ' + request.location.country + ' are not possible.'"),
					resource.TestCheckNoResourceAttr(name, "rules.1.reason"),
					resource.TestCheckNoResourceAttr(name, "auth_method"),
					rulesHookFirst(t, hookPath, neighbor),
				),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateId:     acctest.GetTestProjectID(t) + ":registration:before",
				ImportStateVerify: true,
			},
			{
				Config: rulesHookConfig(t, "registration", "before", "", ruleLabel, ruleGeo),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "rules.0.id", "label"),
					resource.TestCheckResourceAttr(name, "rules.1.id", "geo"),
					rulesHookFirst(t, hookPath, neighbor),
				),
			},
			{
				Config: rulesHookConfig(t, "registration", "before", "", `{
    id        = "broken"
    condition = "request.(("
    action    = "block"
  }`),
				ExpectError: regexp.MustCompile(`Syntax\s+error`),
			},
			// The last step must be valid, because the post-test destroy runs
			// with its configuration.
			{
				Config: rulesHookConfig(t, "registration", "before", "", ruleGeo),
				Check:  resource.TestCheckResourceAttr(name, "rules.#", "1"),
			},
		},
	})
}

// TestAccRulesHookResource_loginAfterMethod covers a rules hook in the hook
// list of a method, with the require_aal2 action that only login after allows.
func TestAccRulesHookResource_loginAfterMethod(t *testing.T) {
	acctest.AccPreCheck(t)
	const name = "ory_rules_hook.test"
	hookPath := "/services/identity/config/selfservice/flows/login/after/passkey/hooks"

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			removeRulesHook(t, hookPath)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		CheckDestroy:             rulesHookDestroyed(t, hookPath, ""),
		Steps: []resource.TestStep{
			{
				Config: rulesHookConfig(t, "login", "after", "passkey", ruleLabel, ruleStepUp),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "id", acctest.GetTestProjectID(t)+":login:after:passkey"),
					resource.TestCheckResourceAttr(name, "auth_method", "passkey"),
					resource.TestCheckResourceAttr(name, "rules.1.action", "require_aal2"),
					rulesHookFirst(t, hookPath, ""),
				),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateId:     acctest.GetTestProjectID(t) + ":login:after:passkey",
				ImportStateVerify: true,
			},
		},
	})
}
