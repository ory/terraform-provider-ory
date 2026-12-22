package relationship

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	ory "github.com/ory/client-go"

	"github.com/ory/terraform-provider-ory/internal/client"
	"github.com/ory/terraform-provider-ory/internal/helpers"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ resource.Resource                   = &RelationshipResource{}
	_ resource.ResourceWithConfigure      = &RelationshipResource{}
	_ resource.ResourceWithImportState    = &RelationshipResource{}
	_ resource.ResourceWithValidateConfig = &RelationshipResource{}
)

// NewResource returns a new Relationship resource.
func NewResource() resource.Resource {
	return &RelationshipResource{}
}

// RelationshipResource defines the resource implementation.
type RelationshipResource struct {
	client *client.OryClient
}

// RelationshipResourceModel describes the resource data model.
type RelationshipResourceModel struct {
	ID                  types.String `tfsdk:"id"`
	ProjectSlug         types.String `tfsdk:"project_slug"`
	ProjectAPIKey       types.String `tfsdk:"project_api_key"`
	Namespace           types.String `tfsdk:"namespace"`
	Object              types.String `tfsdk:"object"`
	Relation            types.String `tfsdk:"relation"`
	SubjectID           types.String `tfsdk:"subject_id"`
	SubjectSetNamespace types.String `tfsdk:"subject_set_namespace"`
	SubjectSetObject    types.String `tfsdk:"subject_set_object"`
	SubjectSetRelation  types.String `tfsdk:"subject_set_relation"`
}

func (r *RelationshipResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_relationship"
}

const relationshipMarkdownDescription = `
Manages an Ory Keto relationship tuple for fine-grained authorization.

Relationships are the foundation of Ory Keto's permission system. They define
who (subject) has what relation to which resource (object) in a namespace.

## Relationship Tuple Structure

A relationship tuple consists of:
- **namespace**: The type of resource (e.g., "documents", "folders")
- **object**: The specific resource ID
- **relation**: The type of relationship (e.g., "viewer", "editor", "owner")
- **subject**: Either a subject set or a subject ID (` + "`subject_id`" + `)

## Example Usage

### User Permission

A user is a subject set with an empty relation. This form works on every
project, including a project with Keto strict mode on:

` + "```hcl" + `
resource "ory_relationship" "user_can_view" {
  namespace             = "documents"
  object                = "doc-123"
  relation              = "viewer"
  subject_set_namespace = "users"
  subject_set_object    = "user-456"
  subject_set_relation  = ""
}
` + "```" + `

### Subject Set (Inherited Permission)

Grant all editors of a folder access to view documents in that folder:

` + "```hcl" + `
resource "ory_relationship" "editors_can_view" {
  namespace             = "documents"
  object                = "doc-123"
  relation              = "viewer"
  subject_set_namespace = "folders"
  subject_set_object    = "folder-789"
  subject_set_relation  = "editor"
}
` + "```" + `

This means: anyone who is an "editor" of "folder-789" in the "folders" namespace
is automatically a "viewer" of "doc-123" in the "documents" namespace.

## Note

You must configure Ory Keto namespaces and permissions in your project
configuration before creating relationships. Use ` + "`ory_project_config`" + ` or
configure via the Ory Console.

` + "`subject_id`" + ` works only on a project with Keto strict mode off. New projects
have strict mode on, and the API rejects ` + "`subject_id`" + ` there with HTTP 400.
`

func (r *RelationshipResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description:         "Manages an Ory Keto relationship tuple.",
		MarkdownDescription: relationshipMarkdownDescription,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Internal Terraform ID (composite of namespace:object#relation@subject).",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"project_slug": schema.StringAttribute{
				Description: "Project slug for API access. Use this to pass credentials at the resource level when the provider is configured before the project exists (e.g., creating a project and relationship in the same apply). Overrides the provider-level project_slug.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"project_api_key": schema.StringAttribute{
				Description: "Project API key for API access. Use this to pass credentials at the resource level when the provider is configured before the project exists (e.g., creating a project and relationship in the same apply). Overrides the provider-level project_api_key.",
				Optional:    true,
				Sensitive:   true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"namespace": schema.StringAttribute{
				Description: "The namespace of the relationship (e.g., 'documents', 'folders').",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"object": schema.StringAttribute{
				Description: "The object ID in the namespace.",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"relation": schema.StringAttribute{
				Description: "The relation type (e.g., 'viewer', 'editor', 'owner').",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"subject_id": schema.StringAttribute{
				Description: "The subject ID, for example a user ID. Mutually exclusive with subject_set_* attributes. A project with Keto strict mode on rejects subject_id, and new projects have strict mode on. On such a project, write a user as a subject set with an empty subject_set_relation.",
				Optional:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"subject_set_namespace": schema.StringAttribute{
				Description: "The namespace for a subject set. Use with subject_set_object and subject_set_relation.",
				Optional:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"subject_set_object": schema.StringAttribute{
				Description: "The object ID for a subject set.",
				Optional:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"subject_set_relation": schema.StringAttribute{
				Description: "The relation for a subject set. An empty string makes the subject the object itself, for example the user alice in the users namespace.",
				Optional:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
		},
	}
}

func (r *RelationshipResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	oryClient, ok := req.ProviderData.(*client.OryClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *client.OryClient, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}

	r.client = oryClient
}

func (r *RelationshipResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config RelationshipResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(helpers.ValidateProjectCredentialPair(config.ProjectSlug, config.ProjectAPIKey)...)
}

func (r *RelationshipResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan RelationshipResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Derive a request-scoped client, using resource-level credentials if provided
	client := helpers.ResolveProjectClient(r.client, plan.ProjectSlug, plan.ProjectAPIKey)

	// Validate that either subject_id or subject_set is provided, not both
	hasSubjectID := !plan.SubjectID.IsNull() && !plan.SubjectID.IsUnknown()
	hasSubjectSet := (!plan.SubjectSetNamespace.IsNull() && !plan.SubjectSetNamespace.IsUnknown()) ||
		(!plan.SubjectSetObject.IsNull() && !plan.SubjectSetObject.IsUnknown()) ||
		(!plan.SubjectSetRelation.IsNull() && !plan.SubjectSetRelation.IsUnknown())

	if hasSubjectID && hasSubjectSet {
		resp.Diagnostics.AddError(
			"Invalid Configuration",
			"Cannot specify both subject_id and subject_set_* attributes. Use one or the other.",
		)
		return
	}

	if !hasSubjectID && !hasSubjectSet {
		resp.Diagnostics.AddError(
			"Invalid Configuration",
			"Must specify either subject_id or all subject_set_* attributes.",
		)
		return
	}

	if hasSubjectSet {
		// Validate all subject_set fields are provided
		if plan.SubjectSetNamespace.IsNull() || plan.SubjectSetObject.IsNull() || plan.SubjectSetRelation.IsNull() {
			resp.Diagnostics.AddError(
				"Invalid Configuration",
				"When using subject_set, all of subject_set_namespace, subject_set_object, and subject_set_relation must be provided.",
			)
			return
		}
	}

	body := ory.CreateRelationshipBody{
		Namespace: ory.PtrString(plan.Namespace.ValueString()),
		Object:    ory.PtrString(plan.Object.ValueString()),
		Relation:  ory.PtrString(plan.Relation.ValueString()),
	}

	if hasSubjectID {
		body.SubjectId = ory.PtrString(plan.SubjectID.ValueString())
	} else {
		body.SubjectSet = &ory.SubjectSet{
			Namespace: plan.SubjectSetNamespace.ValueString(),
			Object:    plan.SubjectSetObject.ValueString(),
			Relation:  plan.SubjectSetRelation.ValueString(),
		}
	}

	rel, err := client.CreateRelationship(ctx, body)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error Creating Relationship",
			"Could not create relationship: "+err.Error(),
		)
		return
	}

	// Generate composite ID
	plan.ID = types.StringValue(generateRelationshipID(rel))

	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *RelationshipResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state RelationshipResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Derive a request-scoped client, using resource-level credentials if provided
	client := helpers.ResolveProjectClient(r.client, state.ProjectSlug, state.ProjectAPIKey)

	// Query for the specific relationship
	object := state.Object.ValueString()
	relation := state.Relation.ValueString()

	rels, err := client.GetRelationships(ctx, state.Namespace.ValueString(), &object, &relation, subjectOf(&state))
	if err != nil {
		resp.Diagnostics.AddError(
			"Error Reading Relationship",
			"Could not read relationship: "+err.Error(),
		)
		return
	}

	// Find our specific relationship
	found := false
	if rels != nil && rels.RelationTuples != nil {
		for _, rel := range rels.RelationTuples {
			if matchesRelationship(&state, &rel) {
				found = true
				break
			}
		}
	}

	if !found {
		resp.State.RemoveResource(ctx)
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update runs only for a change to project_slug or project_api_key, because
// every other attribute requires replacement. These 2 attributes select the
// credentials, not the relationship, so Update writes them to state and does
// not call the API.
func (r *RelationshipResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan RelationshipResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *RelationshipResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state RelationshipResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Derive a request-scoped client, using resource-level credentials if provided
	client := helpers.ResolveProjectClient(r.client, state.ProjectSlug, state.ProjectAPIKey)

	object := state.Object.ValueString()
	relation := state.Relation.ValueString()

	// Filtered on the subject as well, so that only this relationship is deleted:
	// without it, the API deletes every relationship on the object and relation.
	err := client.DeleteRelationships(ctx, state.Namespace.ValueString(), &object, &relation, subjectOf(&state))
	if err != nil {
		resp.Diagnostics.AddError(
			"Error Deleting Relationship",
			"Could not delete relationship: "+err.Error(),
		)
		return
	}
}

// ImportState imports an existing relationship into Terraform state. The import
// ID is the ID that Create writes: namespace:object#relation@subject. See
// parseRelationshipID for how the subject is read.
//
// Examples:
// - Subject ID: documents:doc-123#viewer@alice@example.com
// - Subject set: documents:doc-123#viewer@folders:folder-789#editor
// - Subject set with an empty relation: documents:doc-123#viewer@users:alice#
func (r *RelationshipResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	rel, err := parseRelationshipID(req.ID)
	if err != nil {
		resp.Diagnostics.AddError(
			"Invalid Import ID",
			fmt.Sprintf("Import ID must be in format: namespace:object#relation@subject. The ID %q has %s.", req.ID, err),
		)
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("namespace"), rel.Namespace)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("object"), rel.Object)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("relation"), rel.Relation)...)

	if set := rel.SubjectSet; set != nil {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("subject_set_namespace"), set.Namespace)...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("subject_set_object"), set.Object)...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("subject_set_relation"), set.Relation)...)
	} else {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("subject_id"), rel.GetSubjectId())...)
	}
}

// parseRelationshipID reads an ID that generateRelationshipID wrote.
//
// The relation ends at the first "@" after the first "#", as in Keto's own
// tuple strings. Everything after that "@" is the subject, so a subject ID can
// contain "@", for example alice@example.com. The relation starts after the
// last "#" before that "@", so an object can contain "#".
//
// A subject is a subject set when its first "#" follows its first ":", for
// example folders:folder-789#editor. A subject set with an empty relation ends
// in "#", for example users:alice#. Every other subject is a subject ID, for
// example urn:user:123. Keto prints users:alice for a subject set with an empty
// relation. This parser reads users:alice as a subject ID, because a subject ID
// can contain ":".
func parseRelationshipID(id string) (*ory.Relationship, error) {
	namespace, rest, ok := strings.Cut(id, ":")
	if !ok {
		return nil, errors.New("no ':' after the namespace")
	}

	hash := strings.Index(rest, "#")
	if hash == -1 {
		return nil, errors.New("no '#' before the relation")
	}
	at := strings.Index(rest[hash:], "@")
	if at == -1 {
		return nil, errors.New("no '@' before the subject")
	}
	at += hash
	hash = strings.LastIndex(rest[:at], "#")

	rel := &ory.Relationship{
		Namespace: namespace,
		Object:    rest[:hash],
		Relation:  rest[hash+1 : at],
	}

	subject := rest[at+1:]
	setColon, setHash := strings.Index(subject, ":"), strings.Index(subject, "#")
	if setColon > 0 && setHash > setColon {
		rel.SubjectSet = &ory.SubjectSet{
			Namespace: subject[:setColon],
			Object:    subject[setColon+1 : setHash],
			Relation:  subject[setHash+1:],
		}
	} else {
		rel.SubjectId = &subject
	}

	return rel, nil
}

// generateRelationshipID creates a composite ID for the relationship
func generateRelationshipID(rel *ory.Relationship) string {
	subject := ""
	if rel.SubjectId != nil {
		subject = *rel.SubjectId
	} else if rel.SubjectSet != nil {
		subject = fmt.Sprintf("%s:%s#%s", rel.SubjectSet.Namespace, rel.SubjectSet.Object, rel.SubjectSet.Relation)
	}
	return fmt.Sprintf("%s:%s#%s@%s", rel.Namespace, rel.Object, rel.Relation, subject)
}

// subjectOf returns the subject of the relationship in state, so that a query
// matches that relationship and no other on the same object and relation.
func subjectOf(state *RelationshipResourceModel) client.RelationshipSubject {
	if !state.SubjectID.IsNull() && !state.SubjectID.IsUnknown() {
		id := state.SubjectID.ValueString()
		return client.RelationshipSubject{ID: &id}
	}

	return client.RelationshipSubject{Set: &ory.SubjectSet{
		Namespace: state.SubjectSetNamespace.ValueString(),
		Object:    state.SubjectSetObject.ValueString(),
		Relation:  state.SubjectSetRelation.ValueString(),
	}}
}

// matchesRelationship checks if a relationship matches the state
func matchesRelationship(state *RelationshipResourceModel, rel *ory.Relationship) bool {
	if rel.Namespace != state.Namespace.ValueString() ||
		rel.Object != state.Object.ValueString() ||
		rel.Relation != state.Relation.ValueString() {
		return false
	}

	if !state.SubjectID.IsNull() && !state.SubjectID.IsUnknown() {
		return rel.SubjectId != nil && *rel.SubjectId == state.SubjectID.ValueString()
	}

	if rel.SubjectSet != nil {
		return rel.SubjectSet.Namespace == state.SubjectSetNamespace.ValueString() &&
			rel.SubjectSet.Object == state.SubjectSetObject.ValueString() &&
			rel.SubjectSet.Relation == state.SubjectSetRelation.ValueString()
	}

	return false
}
