//go:build acceptance

package relationship_test

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/ory/terraform-provider-ory/internal/acctest"
	"github.com/ory/terraform-provider-ory/internal/client"
)

func TestAccRelationshipResource_withResourceCredentials(t *testing.T) {
	project := acctest.GetTestProject(t)

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			acctest.RequireKetoTests(t)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			// Create with resource-level project credentials
			{
				Config: acctest.LoadTestConfig(t, "testdata/with_resource_credentials.tf.tmpl", map[string]string{
					"ProjectSlug":   project.Slug,
					"ProjectAPIKey": project.APIKey,
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_relationship.test", "id", "documents:doc-creds-123#viewer@groups:group-creds-456#member"),
					resource.TestCheckResourceAttr("ory_relationship.test", "namespace", "documents"),
					resource.TestCheckResourceAttr("ory_relationship.test", "object", "doc-creds-123"),
					resource.TestCheckResourceAttr("ory_relationship.test", "relation", "viewer"),
					resource.TestCheckResourceAttr("ory_relationship.test", "subject_set_namespace", "groups"),
					resource.TestCheckResourceAttr("ory_relationship.test", "subject_set_object", "group-creds-456"),
					resource.TestCheckResourceAttr("ory_relationship.test", "subject_set_relation", "member"),
					resource.TestCheckResourceAttr("ory_relationship.test", "project_slug", project.Slug),
				),
			},
			// ImportState — ignore resource-level credentials (not in API response)
			{
				ResourceName:            "ory_relationship.test",
				ImportState:             true,
				ImportStateId:           "documents:doc-creds-123#viewer@groups:group-creds-456#member",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"project_slug", "project_api_key"},
			},
			// Move the credentials to the provider. The relationship does not
			// change, so the plan updates it in place and the apply succeeds
			// (issue #508). The empty plan after the apply shows that the
			// relationship is still in Ory.
			{
				Config: acctest.LoadTestConfig(t, "testdata/with_resource_credentials.tf.tmpl", map[string]string{}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("ory_relationship.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_relationship.test", "id", "documents:doc-creds-123#viewer@groups:group-creds-456#member"),
					resource.TestCheckNoResourceAttr("ory_relationship.test", "project_slug"),
					resource.TestCheckNoResourceAttr("ory_relationship.test", "project_api_key"),
				),
			},
		},
	})
}

// A user is a subject set with an empty relation, which every project accepts,
// including a project with Keto strict mode on (issue #506).
func TestAccRelationshipResource_basic(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			acctest.RequireKetoTests(t)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/basic.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_relationship.test", "id", "documents:doc-123#viewer@users:user-456#"),
					resource.TestCheckResourceAttr("ory_relationship.test", "namespace", "documents"),
					resource.TestCheckResourceAttr("ory_relationship.test", "object", "doc-123"),
					resource.TestCheckResourceAttr("ory_relationship.test", "relation", "viewer"),
					resource.TestCheckResourceAttr("ory_relationship.test", "subject_set_namespace", "users"),
					resource.TestCheckResourceAttr("ory_relationship.test", "subject_set_object", "user-456"),
					resource.TestCheckResourceAttr("ory_relationship.test", "subject_set_relation", ""),
					resource.TestCheckNoResourceAttr("ory_relationship.test", "subject_id"),
				),
			},
			// The ID of a subject set with an empty relation ends in "#" (issue #507).
			{
				ResourceName:      "ory_relationship.test",
				ImportState:       true,
				ImportStateId:     "documents:doc-123#viewer@users:user-456#",
				ImportStateVerify: true,
			},
		},
	})
}

// Destroying one subject-set relationship must leave the others on the same
// object and relation in place. The step that removes folder_b would otherwise
// also delete folder_a in Ory, and the refresh that follows the apply would
// find it gone and plan to recreate it, failing the step's empty-plan check.
func TestAccRelationshipResource_deleteKeepsSiblingSubjectSets(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			acctest.RequireKetoTests(t)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		CheckDestroy:             checkServerSubjects("doc-siblings"),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/sibling_subject_sets.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_relationship.folder_a", "id"),
					resource.TestCheckResourceAttrSet("ory_relationship.folder_b", "id"),
					checkServerSubjects("doc-siblings", "folders:folder-a#editor", "folders:folder-b#editor", "users:alice#"),
				),
			},
			{
				Config: acctest.LoadTestConfig(t, "testdata/sibling_subject_sets_one_removed.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_relationship.folder_a", "subject_set_object", "folder-a"),
					checkServerSubjects("doc-siblings", "folders:folder-a#editor", "users:alice#"),
				),
			},
			{
				ResourceName:      "ory_relationship.folder_a",
				ImportState:       true,
				ImportStateId:     "documents:doc-siblings#viewer@folders:folder-a#editor",
				ImportStateVerify: true,
			},
		},
	})
}

// checkServerSubjects lists documents:<object>#viewer from the API, with no
// subject filter, and compares the subjects it finds with want.
func checkServerSubjects(object string, want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		c, err := acctest.GetOryClient()
		if err != nil {
			return fmt.Errorf("could not create client: %w", err)
		}

		relation := "viewer"
		rels, err := c.GetRelationships(context.Background(), "documents", &object, &relation, client.RelationshipSubject{})
		if err != nil {
			return fmt.Errorf("could not list relationships: %w", err)
		}

		var got []string
		for _, rel := range rels.RelationTuples {
			if set := rel.SubjectSet; set != nil {
				got = append(got, fmt.Sprintf("%s:%s#%s", set.Namespace, set.Object, set.Relation))
			} else {
				got = append(got, rel.GetSubjectId())
			}
		}
		slices.Sort(got)
		slices.Sort(want)

		if !slices.Equal(got, want) {
			return fmt.Errorf("subjects on documents:%s#viewer are %q, want %q", object, got, want)
		}
		return nil
	}
}

// subject_id needs a project with Keto strict mode off. New projects have it
// on, so the test skips on them (issue #506).
func TestAccRelationshipResource_subjectID(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			acctest.RequireKetoTests(t)
			skipIfKetoStrictMode(t)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/subject_id.tf.tmpl", nil),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_relationship.test", "id", "documents:doc-subject-id#viewer@alice@example.com"),
					resource.TestCheckResourceAttr("ory_relationship.test", "subject_id", "alice@example.com"),
					resource.TestCheckNoResourceAttr("ory_relationship.test", "subject_set_namespace"),
				),
			},
			// The subject ID contains "@", so the ID has 2. The import splits at
			// the first "@" after the relation (issue #507).
			{
				ResourceName:      "ory_relationship.test",
				ImportState:       true,
				ImportStateId:     "documents:doc-subject-id#viewer@alice@example.com",
				ImportStateVerify: true,
			},
		},
	})
}

// The error shows the reason from the API, not only "404 Not Found" (issue #505).
func TestAccRelationshipResource_unknownNamespace(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			acctest.AccPreCheck(t)
			acctest.RequireKetoTests(t)
		},
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config:      acctest.LoadTestConfig(t, "testdata/unknown_namespace.tf.tmpl", nil),
				ExpectError: regexp.MustCompile(`Unknown\s+namespace\s+with\s+name\s+"tf-acc-unconfigured"`),
			},
		},
	})
}

// skipIfKetoStrictMode skips the test when the test project has Keto strict
// mode on, because the API then rejects subject_id with HTTP 400.
func skipIfKetoStrictMode(t *testing.T) {
	t.Helper()

	strict, _, err := acctest.ProjectConfigValue(t, acctest.GetTestProjectID(t), "/services/permission/config/feature_flags/strict_mode")
	if err != nil {
		t.Fatalf("could not read Keto strict mode of the test project: %v", err)
	}
	if strict == true {
		t.Skip("the test project has Keto strict mode on, which rejects subject_id")
	}
}
