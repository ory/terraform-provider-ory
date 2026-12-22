package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	ory "github.com/ory/client-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ory/terraform-provider-ory/internal/testutil"
)

// Error bodies that the relationship API of Ory Network staging returned on
// 2026-12-21. The status line of each response holds no cause. The cause is
// the reason of the 404 and the message of the 400.
const (
	ketoUnknownNamespaceBody = `{"error":{"code":404,"status":"Not Found",` +
		`"request":"ee964f15-d99b-9fa7-aaf9-54f5e114e14a",` +
		`"reason":"Unknown namespace with name \"projects\".",` +
		`"message":"The requested resource could not be found"}}`
	ketoStrictModeSubjectIDBody = `{"error":{"code":400,"status":"Bad Request",` +
		`"request":"4961bdf8-d704-9b2e-8c47-0d7638db003e",` +
		`"message":"subject_id is not supported; please migrate to subject sets"}}`
)

// TestRelationships_SurfaceAPIErrorCause checks that the create, get and delete
// relationship calls show the cause from the response body and the request ID,
// not only "404 Not Found" or "400 Bad Request" (issue #505).
func TestRelationships_SurfaceAPIErrorCause(t *testing.T) {
	tests := map[string]struct {
		status    int
		body      string
		cause     string
		requestID string
	}{
		"unknown namespace": {
			status:    http.StatusNotFound,
			body:      ketoUnknownNamespaceBody,
			cause:     `Error Reason: Unknown namespace with name "projects".`,
			requestID: "ee964f15-d99b-9fa7-aaf9-54f5e114e14a",
		},
		"subject_id on a strict-mode project": {
			status:    http.StatusBadRequest,
			body:      ketoStrictModeSubjectIDBody,
			cause:     "subject_id is not supported; please migrate to subject sets",
			requestID: "4961bdf8-d704-9b2e-8c47-0d7638db003e",
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			t.Cleanup(srv.Close)

			c, err := NewOryClient(OryClientConfig{
				ProjectAPIKey: testutil.TestProjectAPIKey,
				ProjectSlug:   testutil.TestProjectSlug,
				ProjectAPIURL: srv.URL + "/%s",
			})
			require.NoError(t, err)

			ctx := context.Background()
			object, relation := "project-abc", "editor"
			_, createErr := c.CreateRelationship(ctx, ory.CreateRelationshipBody{Namespace: ory.PtrString("projects")})
			_, getErr := c.GetRelationships(ctx, "projects", &object, &relation, RelationshipSubject{})
			deleteErr := c.DeleteRelationships(ctx, "projects", &object, &relation, RelationshipSubject{})

			for operation, err := range map[string]error{
				"creating relationship":  createErr,
				"getting relationships":  getErr,
				"deleting relationships": deleteErr,
			} {
				require.Error(t, err, operation)
				assert.Contains(t, err.Error(), operation)
				assert.Contains(t, err.Error(), test.cause, operation)
				assert.Contains(t, err.Error(), test.requestID, operation)
			}
		})
	}
}
