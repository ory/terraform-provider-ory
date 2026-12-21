//go:build acceptance

package projectconfig_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/ory/terraform-provider-ory/internal/acctest"
	"github.com/ory/terraform-provider-ory/internal/testutil"
)

// TestAccProjectConfigResource_hookMergeKeepsActions is the regression test for
// the hook merge race. ory_project_config built its replacement of a hook list
// from a read before its patch, so the webhooks that ory_action added to the
// same list in the same apply disappeared while both reported success. Each
// apply step also proves that a refresh and a new plan show no diff, which
// fails while a webhook is missing. The last step turns the toggle off, which
// is the default.
func TestAccProjectConfigResource_hookMergeKeepsActions(t *testing.T) {
	config := func(toggle string) string {
		return acctest.LoadTestConfig(t, "testdata/hook_merge_with_actions.tf.tmpl", map[string]string{
			"RequireVerifiedAddress": toggle, "WebhookURL": testutil.ExampleWebhookURL,
		})
	}
	urls := []string{
		testutil.ExampleWebhookURL + "/hook-merge-0",
		testutil.ExampleWebhookURL + "/hook-merge-1",
		testutil.ExampleWebhookURL + "/hook-merge-2",
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config("true"), Check: loginPasswordHooks(t, true, urls)},
			{Config: config("false"), Check: loginPasswordHooks(t, false, urls)},
		},
	})
}

// loginPasswordHooks checks the login after password hook list of the test
// project: require_verified_address is there exactly when wantToggle is true,
// and every URL in urls is a webhook in the list. GetProject is eventually
// consistent, so the read is retried for up to 30 seconds.
func loginPasswordHooks(t *testing.T, wantToggle bool, urls []string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		c, err := acctest.GetOryClient()
		if err != nil {
			return err
		}
		var lastErr error
		for i := 0; i < 15; i++ {
			if i > 0 {
				time.Sleep(2 * time.Second)
			}
			project, err := c.GetProject(context.Background(), acctest.GetTestProject(t).ID)
			if err != nil {
				return err
			}
			var names []string
			node := any(project.Services.Identity.Config)
			for _, key := range []string{"selfservice", "flows", "login", "after", "password"} {
				m, _ := node.(map[string]any)
				node = m[key]
			}
			m, _ := node.(map[string]any)
			hooks, _ := m["hooks"].([]any)
			for _, h := range hooks {
				hook, _ := h.(map[string]any)
				name, _ := hook["hook"].(string)
				if cfg, ok := hook["config"].(map[string]any); ok && name == "web_hook" {
					name, _ = cfg["url"].(string)
				}
				names = append(names, name)
			}
			lastErr = nil
			if slices.Contains(names, "require_verified_address") != wantToggle {
				lastErr = fmt.Errorf("require_verified_address present = %t, want %t: %v", !wantToggle, wantToggle, names)
			}
			for _, url := range urls {
				if !slices.Contains(names, url) {
					lastErr = fmt.Errorf("webhook %s is missing from login after password: %v", url, names)
				}
			}
			if lastErr == nil {
				return nil
			}
		}
		return lastErr
	}
}
