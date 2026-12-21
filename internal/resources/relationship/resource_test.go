//go:build acceptance

package relationship_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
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
					resource.TestCheckResourceAttrSet("ory_relationship.test", "id"),
					resource.TestCheckResourceAttr("ory_relationship.test", "namespace", "documents"),
					resource.TestCheckResourceAttr("ory_relationship.test", "object", "doc-creds-123"),
					resource.TestCheckResourceAttr("ory_relationship.test", "relation", "viewer"),
					resource.TestCheckResourceAttr("ory_relationship.test", "subject_id", "user-creds-456"),
					resource.TestCheckResourceAttr("ory_relationship.test", "project_slug", project.Slug),
				),
			},
			// ImportState — ignore resource-level credentials (not in API response)
			{
				ResourceName:            "ory_relationship.test",
				ImportState:             true,
				ImportStateId:           "documents:doc-creds-123#viewer@user-creds-456",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"project_slug", "project_api_key"},
			},
		},
	})
}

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
					resource.TestCheckResourceAttrSet("ory_relationship.test", "id"),
					resource.TestCheckResourceAttr("ory_relationship.test", "namespace", "documents"),
					resource.TestCheckResourceAttr("ory_relationship.test", "object", "doc-123"),
					resource.TestCheckResourceAttr("ory_relationship.test", "relation", "viewer"),
					resource.TestCheckResourceAttr("ory_relationship.test", "subject_id", "user-456"),
				),
			},
			// Import using the composite ID format: namespace:object#relation@subject_id
			{
				ResourceName:      "ory_relationship.test",
				ImportState:       true,
				ImportStateId:     "documents:doc-123#viewer@user-456",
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
