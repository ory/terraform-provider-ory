package relationship

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	ory "github.com/ory/client-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every ID that Create writes must import the same relationship (issue #507).
func TestParseRelationshipID_ReadsGeneratedIDs(t *testing.T) {
	tests := map[string]*ory.Relationship{
		"subject ID": {
			Namespace: "documents", Object: "doc-123", Relation: "viewer",
			SubjectId: ory.PtrString("user-456"),
		},
		"subject ID with @": {
			Namespace: "documents", Object: "doc-123", Relation: "viewer",
			SubjectId: ory.PtrString("alice@example.com"),
		},
		"subject ID with :": {
			Namespace: "documents", Object: "doc-123", Relation: "viewer",
			SubjectId: ory.PtrString("urn:user:123"),
		},
		"object with @ and #": {
			Namespace: "users", Object: "alice@example.com#1", Relation: "owner",
			SubjectId: ory.PtrString("bob@example.com"),
		},
		"subject set": {
			Namespace: "documents", Object: "doc-123", Relation: "viewer",
			SubjectSet: &ory.SubjectSet{Namespace: "folders", Object: "folder-789", Relation: "editor"},
		},
		"subject set with an empty relation": {
			Namespace: "documents", Object: "doc-123", Relation: "viewer",
			SubjectSet: &ory.SubjectSet{Namespace: "users", Object: "alice"},
		},
		"subject set with @ in the object": {
			Namespace: "documents", Object: "doc-123", Relation: "viewer",
			SubjectSet: &ory.SubjectSet{Namespace: "users", Object: "alice@example.com"},
		},
	}

	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			id := generateRelationshipID(want)
			got, err := parseRelationshipID(id)
			require.NoError(t, err, id)
			assert.Equal(t, want, got, id)
		})
	}
}

func TestParseRelationshipID_SubjectSetNeedsHash(t *testing.T) {
	// Keto prints a subject set with an empty relation as users:alice. Without
	// the trailing "#" the subject is a subject ID, as the docs say.
	rel, err := parseRelationshipID("documents:doc-123#viewer@users:alice")
	require.NoError(t, err)
	assert.Nil(t, rel.SubjectSet)
	assert.Equal(t, "users:alice", rel.GetSubjectId())
}

func TestParseRelationshipID_RejectsMalformedIDs(t *testing.T) {
	for id, want := range map[string]string{
		"documents":                  "no ':' after the namespace",
		"documents:doc-123@user-456": "no '#' before the relation",
		"documents:doc-123#viewer":   "no '@' before the subject",
	} {
		_, err := parseRelationshipID(id)
		assert.EqualError(t, err, want, id)
	}
}

// A change to project_slug or project_api_key alone must apply without an API
// call (issue #508). The resource has no client, so an API call would panic.
func TestUpdate_StoresCredentialChangeWithoutAPICall(t *testing.T) {
	ctx := context.Background()
	r := &RelationshipResource{}
	schemaResp := &resource.SchemaResponse{}
	r.Schema(ctx, resource.SchemaRequest{}, schemaResp)

	model := RelationshipResourceModel{
		ID:                  types.StringValue("documents:doc-123#viewer@folders:folder-a#editor"),
		ProjectSlug:         types.StringValue("slug"),
		ProjectAPIKey:       types.StringValue("key"),
		Namespace:           types.StringValue("documents"),
		Object:              types.StringValue("doc-123"),
		Relation:            types.StringValue("viewer"),
		SubjectID:           types.StringNull(),
		SubjectSetNamespace: types.StringValue("folders"),
		SubjectSetObject:    types.StringValue("folder-a"),
		SubjectSetRelation:  types.StringValue("editor"),
	}
	state := tfsdk.State{Schema: schemaResp.Schema}
	require.False(t, state.Set(ctx, model).HasError())

	// The credentials move from the resource to the provider.
	model.ProjectSlug = types.StringNull()
	model.ProjectAPIKey = types.StringNull()
	plan := tfsdk.Plan{Schema: schemaResp.Schema}
	require.False(t, plan.Set(ctx, model).HasError())

	resp := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, resp)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

	var got RelationshipResourceModel
	require.False(t, resp.State.Get(ctx, &got).HasError())
	assert.Equal(t, model, got)
}
