package action

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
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

const (
	rulesHookName         = "rules"
	ruleActionBlock       = "block"
	ruleActionRequireAAL2 = "require_aal2"
)

var (
	_ resource.Resource                   = &RulesHookResource{}
	_ resource.ResourceWithConfigure      = &RulesHookResource{}
	_ resource.ResourceWithImportState    = &RulesHookResource{}
	_ resource.ResourceWithValidateConfig = &RulesHookResource{}
)

// rulesHookTimings lists, per flow, the hook lists where Ory runs a rules
// hook. The API rejects a rules hook in any other list with HTTP 400, for
// example at login failure, settings before and verification after.
var rulesHookTimings = map[string][]string{
	"login":        {timingBefore, timingSubmit, timingAfter},
	"registration": {timingBefore, timingAfter},
	"settings":     {timingAfter},
	"recovery":     {timingBefore, timingAfter},
	"verification": {timingBefore},
}

// ruleIDRegex is the pattern the API enforces for a rule ID.
var ruleIDRegex = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func NewRulesHookResource() resource.Resource {
	return &RulesHookResource{}
}

// RulesHookResource manages the rules hook of one hook list. Ory allows at
// most one rules hook per list. The resource edits the same hook lists as
// ory_action, so it reuses the hook list helpers of ActionResource.
type RulesHookResource struct {
	client *client.OryClient
	hooks  ActionResource
}

type RulesHookResourceModel struct {
	ID         types.String `tfsdk:"id"`
	ProjectID  types.String `tfsdk:"project_id"`
	Flow       types.String `tfsdk:"flow"`
	Timing     types.String `tfsdk:"timing"`
	AuthMethod types.String `tfsdk:"auth_method"`
	Rules      []RuleModel  `tfsdk:"rules"`
}

type RuleModel struct {
	ID        types.String `tfsdk:"id"`
	Condition types.String `tfsdk:"condition"`
	Action    types.String `tfsdk:"action"`
	Reason    types.String `tfsdk:"reason"`
}

func (r *RulesHookResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_rules_hook"
}

func (r *RulesHookResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "Manages the rules hook of one hook list in an Ory Network project. The rules block a self-service flow, or require a second factor at login, when a CEL condition matches.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Resource ID: project_id:flow:timing, followed by :auth_method for a method's hook list.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"project_id": schema.StringAttribute{
				Description: "Project ID. If not set, uses the provider's project_id.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"flow": schema.StringAttribute{
				Description: "Self-service flow: `login`, `registration`, `settings`, `recovery` or `verification`.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.OneOf(slices.Sorted(maps.Keys(rulesHookTimings))...),
				},
				PlanModifiers: replace,
			},
			"timing": schema.StringAttribute{
				Description: "When the rules run: `before`, `submit` or `after`. The flows support these timings: login `before`, `submit` and `after`; registration `before` and `after`; settings `after`; recovery `before` and `after`; verification `before`.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.OneOf(timingBefore, timingSubmit, timingAfter),
				},
				PlanModifiers: replace,
			},
			"auth_method": schema.StringAttribute{
				Description: "Method whose hook list holds the rules hook, such as `password` or `passkey`. Required for timing `after` on the login, registration and settings flows, where the rules run only in the hook list of a method. Not allowed anywhere else. The rules check only logins, registrations or settings changes with this method, so add a rules hook for every method your users can use.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("password", "oidc", "code", "profile", "webauthn", "passkey", "totp", "lookup_secret", "saml"),
				},
				PlanModifiers: replace,
			},
			"rules": schema.ListNestedAttribute{
				Description: "Rules that Ory evaluates in order, 1 to 5. The first rule that matches with action `block` stops the flow, and the rules after it do not run.",
				Required:    true,
				Validators: []validator.List{
					listvalidator.SizeBetween(1, 5),
				},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id": schema.StringAttribute{
							Description: "Rule ID, unique in the hook. Up to 64 lowercase letters, digits, `-` and `_`, starting with a letter or a digit. Logs, events and error messages name the rule by it.",
							Required:    true,
							Validators: []validator.String{
								stringvalidator.RegexMatches(ruleIDRegex, "must be up to 64 lowercase letters, digits, - and _, starting with a lowercase letter or a digit"),
							},
						},
						"condition": schema.StringAttribute{
							Description: "CEL expression that evaluates to a bool, up to 512 characters. The rule matches when it is true. Ory checks that the expression compiles when it saves the hook.",
							Required:    true,
							Validators: []validator.String{
								stringvalidator.UTF8LengthBetween(1, 512),
							},
						},
						"action": schema.StringAttribute{
							Description: "What a match does: `block` stops the flow, and `require_aal2` makes the login session reach AAL2. `require_aal2` is allowed only at login `after`.",
							Required:    true,
							Validators: []validator.String{
								stringvalidator.OneOf(ruleActionBlock, ruleActionRequireAAL2),
							},
						},
						"reason": schema.StringAttribute{
							Description: "CEL expression that evaluates to the message the user sees when the rule blocks the flow, up to 512 characters. Only allowed with action `block`. Without it, the user sees `This request was blocked.`",
							Optional:    true,
							Validators: []validator.String{
								stringvalidator.UTF8LengthBetween(1, 512),
							},
						},
					},
				},
			},
		},
	}
}

func (r *RulesHookResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	oryClient, ok := req.ProviderData.(*client.OryClient)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *client.OryClient, got: %T", req.ProviderData))
		return
	}
	r.client = oryClient
	r.hooks = ActionResource{client: oryClient}
}

// ValidateConfig mirrors the API's position and rule checks, so a mistake
// fails at plan time. The API checks the CEL expressions themselves.
func (r *RulesHookResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var flow, timing, authMethod types.String
	var rules types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("flow"), &flow)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("timing"), &timing)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("auth_method"), &authMethod)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("rules"), &rules)...)
	if resp.Diagnostics.HasError() {
		return
	}

	positionKnown := !flow.IsUnknown() && !flow.IsNull() && !timing.IsUnknown() && !timing.IsNull()
	if positionKnown {
		f, t := flow.ValueString(), timing.ValueString()
		if allowed, ok := rulesHookTimings[f]; ok && !slices.Contains(allowed, t) {
			resp.Diagnostics.AddAttributeError(path.Root("timing"), "Unsupported Rules Hook Position",
				fmt.Sprintf("Ory runs a rules hook on the %s flow only at timing %s.", f, strings.Join(allowed, ", ")))
		}
		methodScoped := t == timingAfter && flowSupportsAuthMethod(f)
		switch {
		case authMethod.IsUnknown():
		case methodScoped && authMethod.IsNull():
			resp.Diagnostics.AddAttributeError(path.Root("auth_method"), "Missing auth_method",
				fmt.Sprintf("At %s after, a rules hook runs only in the hook list of a method. Set auth_method to one of: %s.",
					f, strings.Join(authMethodsForFlow(f), ", ")))
		case methodScoped && !flowSupportsMethod(f, authMethod.ValueString()):
			resp.Diagnostics.AddAttributeError(path.Root("auth_method"), "Unsupported auth_method",
				unsupportedMethodDetail(f, authMethod.ValueString()))
		case !methodScoped && !authMethod.IsNull():
			resp.Diagnostics.AddAttributeError(path.Root("auth_method"), "Unexpected auth_method",
				fmt.Sprintf("The %s %s hook list is not scoped by method. Remove auth_method.", f, t))
		}
	}

	if rules.IsNull() || rules.IsUnknown() {
		return
	}
	var models []RuleModel
	if diags := rules.ElementsAs(ctx, &models, false); diags.HasError() {
		// An unknown rule object; the plan checks it once it is known.
		return
	}
	seen := map[string]int{}
	for i, rule := range models {
		at := path.Root("rules").AtListIndex(i)
		action := rule.Action.ValueString()
		if positionKnown && action == ruleActionRequireAAL2 && (flow.ValueString() != "login" || timing.ValueString() != timingAfter) {
			resp.Diagnostics.AddAttributeError(at.AtName("action"), "Unsupported Rule Action",
				fmt.Sprintf("The action require_aal2 is allowed only at login after, not at %s %s.", flow.ValueString(), timing.ValueString()))
		}
		if !rule.Reason.IsNull() && !rule.Reason.IsUnknown() && !rule.Action.IsUnknown() && action != ruleActionBlock {
			resp.Diagnostics.AddAttributeError(at.AtName("reason"), "Unexpected Rule Reason",
				"Only a rule with action block has a reason. Remove reason.")
		}
		if rule.ID.IsUnknown() || rule.ID.IsNull() {
			continue
		}
		if first, dup := seen[rule.ID.ValueString()]; dup {
			resp.Diagnostics.AddAttributeError(at.AtName("id"), "Duplicate Rule ID",
				fmt.Sprintf("The rule ID %q is already used by rules[%d].", rule.ID.ValueString(), first))
			continue
		}
		seen[rule.ID.ValueString()] = i
	}
}

// rulesHookIndex returns the index of the rules hook in a hook list, or -1.
func rulesHookIndex(hooks []map[string]interface{}) int {
	return slices.IndexFunc(hooks, func(h map[string]interface{}) bool {
		return h["hook"] == rulesHookName
	})
}

// rulesHookValue builds the hook list entry for the rules.
func rulesHookValue(rules []RuleModel) map[string]interface{} {
	list := make([]interface{}, 0, len(rules))
	for _, rule := range rules {
		entry := map[string]interface{}{
			"id":        rule.ID.ValueString(),
			"condition": rule.Condition.ValueString(),
			"action":    rule.Action.ValueString(),
		}
		if !rule.Reason.IsNull() && rule.Reason.ValueString() != "" {
			entry["reason"] = rule.Reason.ValueString()
		}
		list = append(list, entry)
	}
	return map[string]interface{}{
		"hook":   rulesHookName,
		"config": map[string]interface{}{"rules": list},
	}
}

// rulesFromHook reads the rules of a rules hook entry. The API omits an empty
// reason, so a missing reason reads as null.
func rulesFromHook(hook map[string]interface{}) []RuleModel {
	config, _ := hook["config"].(map[string]interface{})
	raw, _ := config["rules"].([]interface{})
	rules := make([]RuleModel, 0, len(raw))
	for _, item := range raw {
		entry, _ := item.(map[string]interface{})
		str := func(key string) string {
			s, _ := entry[key].(string)
			return s
		}
		rule := RuleModel{
			ID:        types.StringValue(str("id")),
			Condition: types.StringValue(str("condition")),
			Action:    types.StringValue(str("action")),
			Reason:    types.StringNull(),
		}
		if reason := str("reason"); reason != "" {
			rule.Reason = types.StringValue(reason)
		}
		rules = append(rules, rule)
	}
	return rules
}

// rulesHookID builds the resource ID: project_id:flow:timing, with
// :auth_method for a method's hook list.
func rulesHookID(projectID, flow, timing, authMethod string) string {
	id := fmt.Sprintf("%s:%s:%s", projectID, flow, timing)
	if authMethod != "" {
		id += ":" + authMethod
	}
	return id
}

func (r *RulesHookResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan RulesHookResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID := helpers.ResolveProjectID(plan.ProjectID, r.client.ProjectID(), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	flow, timing, authMethod := plan.Flow.ValueString(), plan.Timing.ValueString(), plan.AuthMethod.ValueString()
	value := rulesHookValue(plan.Rules)
	hookPath := r.hooks.hookPath(flow, timing, authMethod)

	// The rules hook goes to the start of its list, as the Ory Console adds
	// it: hooks before it have already run when a rule blocks the flow.
	result, err := r.client.PatchProjectWith(ctx, projectID, func(project *ory.Project) ([]ory.JsonPatch, error) {
		hooks := r.hooks.getHooksFromProject(project, flow, timing, authMethod)
		if rulesHookIndex(hooks) >= 0 {
			return nil, errHookExists
		}
		newHooks := []interface{}{value}
		for _, h := range hooks {
			newHooks = append(newHooks, h)
		}
		return []ory.JsonPatch{{Op: "replace", Path: hookPath, Value: newHooks}}, nil
	})
	id := rulesHookID(projectID, flow, timing, authMethod)
	if errors.Is(err, errHookExists) {
		resp.Diagnostics.AddError("Rules Hook Already Exists",
			fmt.Sprintf("The %s hook list already has a rules hook, and a hook list holds at most one. "+
				"To manage it with Terraform, import it with the ID %q.", hookPath, id))
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error Creating Rules Hook", err.Error())
		return
	}
	project := result.GetProject()
	if rulesHookIndex(r.hooks.getHooksFromProject(&project, flow, timing, authMethod)) < 0 {
		resp.Diagnostics.AddError("Error Verifying Rules Hook",
			fmt.Sprintf("The rules hook is missing from %s in the PatchProject response.", hookPath))
		return
	}

	plan.ID = types.StringValue(id)
	plan.ProjectID = types.StringValue(projectID)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *RulesHookResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state RulesHookResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	hooks, err := r.hooks.getHooks(ctx, state.ProjectID.ValueString(), state.Flow.ValueString(), state.Timing.ValueString(), state.AuthMethod.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Rules Hook", err.Error())
		return
	}
	index := rulesHookIndex(hooks)
	if index < 0 {
		resp.State.RemoveResource(ctx)
		return
	}
	state.Rules = rulesFromHook(hooks[index])
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *RulesHookResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan RulesHookResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID := plan.ProjectID.ValueString()
	flow, timing, authMethod := plan.Flow.ValueString(), plan.Timing.ValueString(), plan.AuthMethod.ValueString()
	value := rulesHookValue(plan.Rules)
	hookPath := r.hooks.hookPath(flow, timing, authMethod)

	// The hook keeps its place in the list. The index comes from the revision
	// the patch is applied to, so it cannot point at another hook.
	_, err := r.client.PatchProjectWith(ctx, projectID, func(project *ory.Project) ([]ory.JsonPatch, error) {
		index := rulesHookIndex(r.hooks.getHooksFromProject(project, flow, timing, authMethod))
		if index < 0 {
			return nil, errHookNotFound
		}
		return []ory.JsonPatch{{Op: "replace", Path: fmt.Sprintf("%s/%d", hookPath, index), Value: value}}, nil
	})
	if errors.Is(err, errHookNotFound) {
		resp.Diagnostics.AddError("Rules Hook Not Found",
			fmt.Sprintf("The rules hook is missing from %s. It was removed outside Terraform; run terraform apply again to create it.", hookPath))
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error Updating Rules Hook", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *RulesHookResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state RulesHookResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	flow, timing, authMethod := state.Flow.ValueString(), state.Timing.ValueString(), state.AuthMethod.ValueString()
	hookPath := r.hooks.hookPath(flow, timing, authMethod)
	_, err := r.client.PatchProjectWith(ctx, state.ProjectID.ValueString(), func(project *ory.Project) ([]ory.JsonPatch, error) {
		index := rulesHookIndex(r.hooks.getHooksFromProject(project, flow, timing, authMethod))
		if index < 0 {
			return nil, nil // Already deleted
		}
		return []ory.JsonPatch{{Op: "remove", Path: fmt.Sprintf("%s/%d", hookPath, index)}}, nil
	})
	// A purged project has no hooks left to delete.
	if err != nil && !client.IsNotFoundStatus(err) {
		resp.Diagnostics.AddError("Error Deleting Rules Hook", err.Error())
	}
}

const rulesHookImportFormat = "Import ID must be project_id:flow:timing, or project_id:flow:after:auth_method " +
	"for timing after on the login, registration and settings flows. Examples:\n" +
	"  550e8400-...:registration:before\n" +
	"  550e8400-...:login:after:password"

// parseRulesHookImportID splits an import ID into the project ID, flow,
// timing and auth method. It returns a detail message for an invalid ID.
func parseRulesHookImportID(id string) (projectID, flow, timing, authMethod, detail string) {
	parts := strings.Split(id, ":")
	if len(parts) < 3 || len(parts) > 4 || slices.Contains(parts, "") {
		return "", "", "", "", rulesHookImportFormat
	}
	projectID, flow, timing = parts[0], parts[1], parts[2]
	methodScoped := timing == timingAfter && flowSupportsAuthMethod(flow)
	switch {
	case methodScoped && len(parts) != 4:
		return "", "", "", "", fmt.Sprintf("The %s after hook lists are scoped by method, so the ID needs an auth_method.\n\n%s", flow, rulesHookImportFormat)
	case !methodScoped && len(parts) != 3:
		return "", "", "", "", fmt.Sprintf("The %s %s hook list is not scoped by method, so the ID has no auth_method.\n\n%s", flow, timing, rulesHookImportFormat)
	}
	if len(parts) == 4 {
		authMethod = parts[3]
	}
	return projectID, flow, timing, authMethod, ""
}

func (r *RulesHookResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	projectID, flow, timing, authMethod, detail := parseRulesHookImportID(req.ID)
	if detail != "" {
		resp.Diagnostics.AddError("Invalid Import ID", detail)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), rulesHookID(projectID, flow, timing, authMethod))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), projectID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("flow"), flow)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("timing"), timing)...)
	if authMethod != "" {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("auth_method"), authMethod)...)
	}
}
