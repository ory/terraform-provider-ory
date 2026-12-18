package relationship

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	ory "github.com/ory/client-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubjectOf(t *testing.T) {
	t.Run("subject set", func(t *testing.T) {
		state := RelationshipResourceModel{
			SubjectID:           types.StringNull(),
			SubjectSetNamespace: types.StringValue("Group"),
			SubjectSetObject:    types.StringValue("editors"),
			SubjectSetRelation:  types.StringValue("members"),
		}

		subject := subjectOf(&state)
		assert.Nil(t, subject.ID)
		require.NotNil(t, subject.Set)
		assert.Equal(t, ory.SubjectSet{Namespace: "Group", Object: "editors", Relation: "members"}, *subject.Set)
	})

	t.Run("subject set with an empty relation", func(t *testing.T) {
		state := RelationshipResourceModel{
			SubjectID:           types.StringNull(),
			SubjectSetNamespace: types.StringValue("User"),
			SubjectSetObject:    types.StringValue("alice"),
			SubjectSetRelation:  types.StringValue(""),
		}

		subject := subjectOf(&state)
		require.NotNil(t, subject.Set)
		assert.Equal(t, ory.SubjectSet{Namespace: "User", Object: "alice"}, *subject.Set)
	})

	t.Run("subject ID", func(t *testing.T) {
		state := RelationshipResourceModel{
			SubjectID:           types.StringValue("alice"),
			SubjectSetNamespace: types.StringNull(),
			SubjectSetObject:    types.StringNull(),
			SubjectSetRelation:  types.StringNull(),
		}

		subject := subjectOf(&state)
		assert.Nil(t, subject.Set)
		require.NotNil(t, subject.ID)
		assert.Equal(t, "alice", *subject.ID)
	})
}
