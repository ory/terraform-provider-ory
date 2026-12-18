package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	ory "github.com/ory/client-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// relationshipServer records the query of every relationship request it serves.
func relationshipServer(t *testing.T) (*OryClient, *[]url.Values) {
	t.Helper()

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

	c, err := NewOryClient(OryClientConfig{
		ProjectSlug:   "slug",
		ProjectAPIKey: "key",
		ProjectAPIURL: srv.URL + "/%s",
	})
	require.NoError(t, err)

	return c, &queries
}

func TestRelationshipQueriesFilterOnTheSubject(t *testing.T) {
	object, relation := "doc-123", "viewers"

	tests := map[string]struct {
		subject RelationshipSubject
		want    url.Values
	}{
		"subject set": {
			subject: RelationshipSubject{Set: &ory.SubjectSet{Namespace: "Group", Object: "editors", Relation: "members"}},
			want: url.Values{
				"subject_set.namespace": {"Group"},
				"subject_set.object":    {"editors"},
				"subject_set.relation":  {"members"},
			},
		},
		"subject set with an empty relation": {
			// User:alice is a subject set whose relation is empty. The relation
			// must still be sent: with any of the three missing, the API does
			// not filter on the subject at all.
			subject: RelationshipSubject{Set: &ory.SubjectSet{Namespace: "User", Object: "alice"}},
			want: url.Values{
				"subject_set.namespace": {"User"},
				"subject_set.object":    {"alice"},
				"subject_set.relation":  {""},
			},
		},
		"subject ID": {
			subject: RelationshipSubject{ID: new("alice")},
			want:    url.Values{"subject_id": {"alice"}},
		},
		"any subject": {
			want: url.Values{},
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			c, queries := relationshipServer(t)

			_, err := c.GetRelationships(context.Background(), "Document", &object, &relation, test.subject)
			require.NoError(t, err)
			require.NoError(t, c.DeleteRelationships(context.Background(), "Document", &object, &relation, test.subject))

			want := url.Values{
				"namespace": {"Document"},
				"object":    {object},
				"relation":  {relation},
			}
			for key, values := range test.want {
				want[key] = values
			}

			require.Len(t, *queries, 2)
			get := (*queries)[0]
			get.Del("page_size") // the client's default, not part of the filter
			assert.Equal(t, want, get, "get")
			assert.Equal(t, want, (*queries)[1], "delete")
		})
	}
}
