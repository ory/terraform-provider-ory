package relationship

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ory/terraform-provider-ory/internal/client"
)

// Read and Delete must send the subject set of the relationship in state. The
// other unit tests cover subjectOf and the client on their own. This one covers
// the two calls that join them, which is where the subject filter was missing.
func TestReadAndDeleteFilterOnTheSubjectSet(t *testing.T) {
	var queries []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"relation_tuples":[]}`))
	}))
	t.Cleanup(srv.Close)

	c, err := client.NewOryClient(client.OryClientConfig{
		ProjectSlug:   "slug",
		ProjectAPIKey: "key",
		ProjectAPIURL: srv.URL + "/%s",
	})
	require.NoError(t, err)
	r := &RelationshipResource{client: c}

	ctx := context.Background()
	schemaResp := &resource.SchemaResponse{}
	r.Schema(ctx, resource.SchemaRequest{}, schemaResp)
	state := tfsdk.State{Schema: schemaResp.Schema}
	diags := state.Set(ctx, RelationshipResourceModel{
		Namespace:           types.StringValue("Document"),
		Object:              types.StringValue("doc-123"),
		Relation:            types.StringValue("viewers"),
		SubjectSetNamespace: types.StringValue("Group"),
		SubjectSetObject:    types.StringValue("editors"),
		SubjectSetRelation:  types.StringValue("members"),
	})
	require.False(t, diags.HasError(), "%v", diags)

	readResp := &resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, readResp)
	require.False(t, readResp.Diagnostics.HasError(), "%v", readResp.Diagnostics)

	deleteResp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, deleteResp)
	require.False(t, deleteResp.Diagnostics.HasError(), "%v", deleteResp.Diagnostics)

	require.Len(t, queries, 2)
	for i, call := range []string{"read", "delete"} {
		assert.Equal(t, "Group", queries[i].Get("subject_set.namespace"), call)
		assert.Equal(t, "editors", queries[i].Get("subject_set.object"), call)
		assert.Equal(t, "members", queries[i].Get("subject_set.relation"), call)
	}
}
