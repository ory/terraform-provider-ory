package socialprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	ory "github.com/ory/client-go"

	"github.com/ory/terraform-provider-ory/internal/client"
	"github.com/ory/terraform-provider-ory/internal/helpers"
)

var (
	_ resource.Resource                   = &SocialProviderResource{}
	_ resource.ResourceWithConfigure      = &SocialProviderResource{}
	_ resource.ResourceWithImportState    = &SocialProviderResource{}
	_ resource.ResourceWithValidateConfig = &SocialProviderResource{}
)

// projectMutexes serializes Create, Update, and Delete operations per project.
// The Ory API stores social providers as an array in the project config. All
// mutations use a read-modify-write pattern (read providers → build patch →
// PatchProject). Without serialization, concurrent operations read the same
// stale state and the last write wins, silently discarding the others.
// See: https://github.com/ory/terraform-provider-ory/issues/165
//
// This map is never pruned, but Terraform provider processes are short-lived
// (one per apply/plan) and typically target a single project, so the map
// holds at most a handful of entries before the process exits.
var projectMutexes sync.Map // map[projectID]*sync.Mutex

// projectMutex returns the mutex for the given project, creating one if needed.
func projectMutex(projectID string) *sync.Mutex {
	v, _ := projectMutexes.LoadOrStore(projectID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func NewResource() resource.Resource {
	return &SocialProviderResource{}
}

type SocialProviderResource struct {
	client *client.OryClient
}

type SocialProviderResourceModel struct {
	ID                         types.String `tfsdk:"id"`
	ProjectID                  types.String `tfsdk:"project_id"`
	ProviderID                 types.String `tfsdk:"provider_id"`
	ProviderType               types.String `tfsdk:"provider_type"`
	ClientID                   types.String `tfsdk:"client_id"`
	ClientIDWO                 types.String `tfsdk:"client_id_wo"`
	ClientIDWOVersion          types.String `tfsdk:"client_id_wo_version"`
	ClientSecret               types.String `tfsdk:"client_secret"`
	ClientSecretWO             types.String `tfsdk:"client_secret_wo"`
	ClientSecretWOVersion      types.String `tfsdk:"client_secret_wo_version"`
	IssuerURL                  types.String `tfsdk:"issuer_url"`
	Scope                      types.List   `tfsdk:"scope"`
	MapperURL                  types.String `tfsdk:"mapper_url"`
	AuthURL                    types.String `tfsdk:"auth_url"`
	TokenURL                   types.String `tfsdk:"token_url"`
	Tenant                     types.String `tfsdk:"tenant"`
	AppleTeamID                types.String `tfsdk:"apple_team_id"`
	ApplePrivateKeyID          types.String `tfsdk:"apple_private_key_id"`
	ApplePrivateKey            types.String `tfsdk:"apple_private_key"`
	ApplePrivateKeyWO          types.String `tfsdk:"apple_private_key_wo"`
	ApplePrivateKeyWOVersion   types.String `tfsdk:"apple_private_key_wo_version"`
	AutoLink                   types.Bool   `tfsdk:"auto_link"`
	Label                      types.String `tfsdk:"label"`
	OrganizationID             types.String `tfsdk:"organization_id"`
	AccountLinkingMode         types.String `tfsdk:"account_linking_mode"`
	AdditionalIDTokenAudiences types.List   `tfsdk:"additional_id_token_audiences"`
	Aal2AcrValues              types.List   `tfsdk:"aal2_acr_values"`
	Aal2AmrValues              types.List   `tfsdk:"aal2_amr_values"`
	Pkce                       types.String `tfsdk:"pkce"`
	FedcmConfigURL             types.String `tfsdk:"fedcm_config_url"`
	NetIDTokenOriginHeader     types.String `tfsdk:"net_id_token_origin_header"`
	UpdateIdentityOnLogin      types.String `tfsdk:"update_identity_on_login"`
	UpdateTokensOnLogin        types.String `tfsdk:"update_tokens_on_login"`
	FrontChannelLogout         types.Bool   `tfsdk:"front_channel_logout"`
	SubjectSource              types.String `tfsdk:"subject_source"`
	ClaimsSource               types.String `tfsdk:"claims_source"`
	RequestedClaims            types.String `tfsdk:"requested_claims"`
}

func (r *SocialProviderResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_social_provider"
}

func (r *SocialProviderResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages an Ory Network social sign-in provider (Google, GitHub, etc.).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Resource ID (same as provider_id).",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"project_id": schema.StringAttribute{
				Description: "Project ID. If not set, uses provider's project_id.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"provider_id": schema.StringAttribute{
				Description: "Unique identifier for the provider (used in callback URLs).",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"provider_type": schema.StringAttribute{
				Description: "Provider type (google, github, microsoft, apple, generic, etc.).",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"client_id": schema.StringAttribute{
				Description: "OAuth2 client ID from the provider. Exactly one of client_id or client_id_wo must be set.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("client_id_wo")),
				},
			},
			"client_id_wo": schema.StringAttribute{
				Description: "Write-only equivalent of client_id (Terraform 1.11+ write-only argument): the value is sent to Ory but never stored in Terraform state or plan. Use this to source the client ID from an ephemeral resource such as a Vault secret. Because write-only values are not persisted, Terraform cannot detect when the value changes on its own — change client_id_wo_version to force the new value to be sent. Mutually exclusive with client_id.",
				Optional:    true,
				WriteOnly:   true,
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("client_id")),
				},
			},
			"client_id_wo_version": schema.StringAttribute{
				Description: "Version trigger for client_id_wo. Change this value whenever the write-only client_id_wo changes so Terraform sends the new value to Ory (write-only values are not stored in state and cannot be diffed). Has no effect unless client_id_wo is set.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.AlsoRequires(path.MatchRoot("client_id_wo")),
				},
			},
			"client_secret": schema.StringAttribute{
				Description: "OAuth2 client secret from the provider. Required for all providers except Apple (where Ory generates the secret from apple_team_id, apple_private_key_id, and apple_private_key). Exactly one of client_secret or client_secret_wo may be set.",
				Optional:    true,
				Sensitive:   true,
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("client_secret_wo")),
				},
			},
			"client_secret_wo": schema.StringAttribute{
				Description: "Write-only equivalent of client_secret (Terraform 1.11+ write-only argument): the value is sent to Ory but never stored in Terraform state or plan. Use this to source the client secret from an ephemeral resource such as a Vault secret. Because write-only values are not persisted, Terraform cannot detect when the value changes on its own — change client_secret_wo_version to rotate it. Mutually exclusive with client_secret.",
				Optional:    true,
				WriteOnly:   true,
				Sensitive:   true,
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("client_secret")),
				},
			},
			"client_secret_wo_version": schema.StringAttribute{
				Description: "Version trigger for client_secret_wo. Change this value whenever the write-only client_secret_wo changes so Terraform sends the new secret to Ory (write-only values are not stored in state and cannot be diffed). Has no effect unless client_secret_wo is set.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.AlsoRequires(path.MatchRoot("client_secret_wo")),
				},
			},
			"issuer_url": schema.StringAttribute{
				Description: "OIDC issuer URL (required for generic providers).",
				Optional:    true,
			},
			"scope": schema.ListAttribute{
				Description: "OAuth2 scopes to request.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"mapper_url": schema.StringAttribute{
				Description: "Jsonnet mapper URL for claims mapping. Can be a URL or base64-encoded Jsonnet (base64://...). If not set, a default mapper that extracts email from claims will be used.",
				Optional:    true,
			},
			"auth_url": schema.StringAttribute{
				Description: "Custom authorization URL (for non-standard providers).",
				Optional:    true,
			},
			"token_url": schema.StringAttribute{
				Description: "Custom token URL (for non-standard providers).",
				Optional:    true,
			},
			"tenant": schema.StringAttribute{
				Description: "Tenant ID (for Microsoft/Azure providers).",
				Optional:    true,
			},
			"apple_team_id": schema.StringAttribute{
				Description: "Apple Developer Team ID (e.g., \"KP76DQS54M\"). Required when provider_type is \"apple\" and client_secret is not set.",
				Optional:    true,
			},
			"apple_private_key_id": schema.StringAttribute{
				Description: "Apple private key ID from the Apple Developer portal (e.g., \"UX56C66723\"). Required when provider_type is \"apple\" and client_secret is not set.",
				Optional:    true,
			},
			"apple_private_key": schema.StringAttribute{
				Description: "Apple private key in PEM format (contents of the .p8 file). Required when provider_type is \"apple\" and client_secret is not set. Ory uses this to generate the JWT client secret automatically. Exactly one of apple_private_key or apple_private_key_wo may be set.",
				Optional:    true,
				Sensitive:   true,
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("apple_private_key_wo")),
				},
			},
			"apple_private_key_wo": schema.StringAttribute{
				Description: "Write-only equivalent of apple_private_key (Terraform 1.11+ write-only argument): the value is sent to Ory but never stored in Terraform state or plan. Use this to source the Apple private key from an ephemeral resource such as a Vault secret. Because write-only values are not persisted, Terraform cannot detect when the value changes on its own — change apple_private_key_wo_version to rotate it. Mutually exclusive with apple_private_key.",
				Optional:    true,
				WriteOnly:   true,
				Sensitive:   true,
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("apple_private_key")),
				},
			},
			"apple_private_key_wo_version": schema.StringAttribute{
				Description: "Version trigger for apple_private_key_wo. Change this value whenever the write-only apple_private_key_wo changes so Terraform sends the new key to Ory (write-only values are not stored in state and cannot be diffed). Has no effect unless apple_private_key_wo is set.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.AlsoRequires(path.MatchRoot("apple_private_key_wo")),
				},
			},
			"auto_link": schema.BoolAttribute{
				Description: "Enable automatic account linking for this provider. When true, if an identity with the same identifier (e.g., email) already exists, the social sign-in will automatically link to that identity instead of failing. Requires selfservice_methods_oidc_enable_auto_link_policy to be true in the project config (ory_project_config). This attribute is write-only — the API accepts it on create/update but does not return it on read, so Terraform preserves the value from state. On import, the value will not be populated. Removing this attribute from your configuration will automatically disable auto-linking server-side.",
				Optional:    true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"label": schema.StringAttribute{
				Description: "Human-readable label for the provider, displayed on the login button (e.g., \"Sign in with Corporate SSO\").",
				Optional:    true,
			},
			"organization_id": schema.StringAttribute{
				Description: "Organization ID to associate this OIDC provider with (for B2B SSO). Set it to the ID of an existing `ory_organization`. The provider is then only offered to users of that organization, and the callback URL gains an `/organization/<organization_id>` segment. Leave it unset for a normal social sign-in provider that every user can use. Requires a B2B plan.",
				Optional:    true,
			},
			"account_linking_mode": schema.StringAttribute{
				Description: "Controls how accounts are linked when a user signs in with this provider and a matching identity already exists. \"automatic\" links without user interaction; \"confirm_with_existing_credential\" requires the user to verify ownership of the existing account first.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("automatic", "confirm_with_existing_credential"),
				},
			},
			"additional_id_token_audiences": schema.ListAttribute{
				Description: "Additional audiences allowed in the ID Token. Only relevant in OIDC flows that submit an ID Token directly instead of using the callback from the OIDC provider (e.g., native mobile apps signing in with Google or Apple where the app and the OIDC client are registered with different audiences).",
				Optional:    true,
				ElementType: types.StringType,
			},
			"aal2_acr_values": schema.ListAttribute{
				Description: "Upstream OpenID Connect `acr` claim values that elevate the resulting Ory session to AAL2. If the ID token returned by the upstream provider contains an `acr` claim matching any of these values, the user is not prompted for a second factor. Leave unset to always issue AAL1 sessions through this provider. Works with providers that return the `acr` claim (Auth0, Okta, Keycloak, PingFederate, Entra ID v1, generic enterprise IdPs).",
				Optional:    true,
				ElementType: types.StringType,
			},
			"aal2_amr_values": schema.ListAttribute{
				Description: "Upstream OpenID Connect `amr` values (per RFC 8176, for example `mfa`, `otp`, `hwk`) that mark the session AAL2 when they appear in the upstream `amr` array. Leave unset to ignore the `amr` claim.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"pkce": schema.StringAttribute{
				Description: "PKCE (Proof Key for Code Exchange) behavior for the OAuth2 authorization code flow. \"auto\" (default) enables PKCE when the upstream provider advertises support via OIDC discovery; \"force\" always sends PKCE (use only with providers known to support it); \"never\" disables PKCE.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("auto", "force", "never"),
				},
			},
			"fedcm_config_url": schema.StringAttribute{
				Description: "URL of the provider's FedCM (Federated Credential Management) configuration file. When set, Ory can use the browser's FedCM API for sign-in with this provider instead of a full-page redirect. For example, Google's FedCM configuration is served at \"https://accounts.google.com/gsi/fedcm.json\". Leave unset to disable FedCM for this provider.",
				Optional:    true,
			},
			"net_id_token_origin_header": schema.StringAttribute{
				Description: "Origin header Ory sends when it exchanges a NetID FedCM token for an ID token. The value must be one of the `origin_uris` registered on the NetID client, for example \"https://www.example.com\". Set it together with fedcm_config_url on a NetID provider. Leave it unset for every other provider.",
				Optional:    true,
			},
			"update_identity_on_login": schema.StringAttribute{
				Description: "Controls whether the identity's traits and metadata are refreshed from the upstream OIDC claims on every login. \"never\" (the API default) keeps the identity as-is after the initial sign-up. \"automatic\" re-runs the Jsonnet claims mapper on each login and updates the identity accordingly. Leave unset to use the Ory default (\"never\").",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("never", "automatic"),
				},
			},
			"update_tokens_on_login": schema.StringAttribute{
				Description: "Controls whether Ory stores the upstream OAuth2 tokens of every login. \"never\" (the API default) keeps the tokens stored when the identity linked the provider. \"automatic\" stores the access token, the ID token, and the access token expiry of every login in the identity's OIDC credential, next to the unchanged initial tokens. Leave unset to use the Ory default (\"never\").",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("never", "automatic"),
				},
			},
			"front_channel_logout": schema.BoolAttribute{
				Description: "Enable OpenID Connect Front-Channel Logout for this provider. When true, a login issues a companion cookie that lets the provider end the resulting Ory session from its own sign-out page. Requires the provider to return the sid claim in the ID token. Leave unset to keep the Ory default (disabled).",
				Optional:    true,
			},
			"subject_source": schema.StringAttribute{
				Description: "Source of the subject identifier for a Microsoft provider. \"userinfo\" (the API default) takes the subject from the \"sub\" claim of the ID token. \"me\" takes it from the \"id\" field of https://graph.microsoft.com/v1.0/me. \"oid\" takes the Object ID. Changing this value on a provider that already has identities stops those users from matching their existing identity. Leave unset to use the Ory default (\"userinfo\").",
				Optional:    true,
				Validators:  []validator.String{stringvalidator.OneOf("userinfo", "me", "oid")},
			},
			"claims_source": schema.StringAttribute{
				Description: "Source of the claims for the \"generic\" provider type and for built-in types that use the generic OpenID Connect flow, such as \"google\" and \"line\". \"id_token\" (the Ory default) takes the claims from the ID token. \"userinfo\" calls the userinfo endpoint of the provider and takes the claims from the response. Do not set \"userinfo\" on an \"apple\" provider, because Apple has no userinfo endpoint and browser sign-in fails. Leave unset to use the Ory default (\"id_token\").",
				Optional:    true,
				Validators:  []validator.String{stringvalidator.OneOf("id_token", "userinfo")},
			},
			"requested_claims": schema.StringAttribute{
				Description: "JSON object that Ory sends to the provider as the OpenID Connect \"claims\" request parameter, for example jsonencode({ id_token = { email = null } }). It requests individual claims for the ID token or the userinfo response. Leave unset to send no claims parameter.",
				Optional:    true,
			},
		},
	}
}

func (r *SocialProviderResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
}

func (r *SocialProviderResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config SocialProviderResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// requested_claims must be a JSON object. The API accepts a string or an
	// array with HTTP 200 and silently drops it, which would show as drift on
	// every plan. JSON null decodes to a nil map, so it fails this check too.
	// See: https://github.com/ory/terraform-provider-ory/issues/430
	if !config.RequestedClaims.IsNull() && !config.RequestedClaims.IsUnknown() {
		var claims map[string]interface{}
		if err := json.Unmarshal([]byte(config.RequestedClaims.ValueString()), &claims); err != nil || claims == nil {
			resp.Diagnostics.AddAttributeError(
				path.Root("requested_claims"),
				"Invalid Attribute Value",
				"requested_claims must be a JSON object, for example jsonencode({ id_token = { email = null } }).",
			)
		}
	}

	// Ensure provider_type is specified and known, since it is required to build the API payload.
	if config.ProviderType.IsNull() {
		resp.Diagnostics.AddAttributeError(
			path.Root("provider_type"),
			"Missing Required Attribute",
			"provider_type must be specified.",
		)
		return
	}
	if config.ProviderType.IsUnknown() {
		// Cannot validate attribute combinations when provider_type is unknown.
		return
	}

	providerType := config.ProviderType.ValueString()

	// client_id is required for every provider type. It may be supplied either
	// via client_id (stored in state) or client_id_wo (write-only). The mutual
	// exclusion is enforced by ConflictsWith validators on the schema; here we
	// only require that at least one is set. IsNull is false for unknown values,
	// so an unknown value defers this check to apply time automatically.
	if config.ClientID.IsNull() && config.ClientIDWO.IsNull() {
		resp.Diagnostics.AddAttributeError(
			path.Root("client_id"),
			"Missing Required Attribute",
			"Either client_id or client_id_wo must be set.",
		)
	}

	// When any attribute value is unknown (e.g. sourced from a data source like
	// AWS Secrets Manager, or an ephemeral resource feeding a write-only field),
	// we cannot validate cross-field requirements yet. Unknown values will become
	// known at apply time, so we defer validation.
	// See: https://developer.hashicorp.com/terraform/plugin/framework/validation
	if config.ClientSecret.IsUnknown() ||
		config.ClientSecretWO.IsUnknown() ||
		config.AppleTeamID.IsUnknown() ||
		config.ApplePrivateKeyID.IsUnknown() ||
		config.ApplePrivateKey.IsUnknown() ||
		config.ApplePrivateKeyWO.IsUnknown() {
		return
	}

	// A secret may be provided either via the normal attribute or its write-only
	// (_wo) counterpart; treat either as "present" for the requirement checks.
	hasClientSecret := !config.ClientSecret.IsNull() || !config.ClientSecretWO.IsNull()
	hasAppleTeamID := !config.AppleTeamID.IsNull()
	hasApplePrivateKeyID := !config.ApplePrivateKeyID.IsNull()
	hasApplePrivateKey := !config.ApplePrivateKey.IsNull() || !config.ApplePrivateKeyWO.IsNull()
	hasAnyAppleField := hasAppleTeamID || hasApplePrivateKeyID || hasApplePrivateKey
	hasAllAppleFields := hasAppleTeamID && hasApplePrivateKeyID && hasApplePrivateKey

	// Validate that known values are not empty strings. client_id and
	// client_id_wo are not covered by the unknown-deferral block above, so guard
	// against unknown values here (an unknown value reports ValueString() == "").
	if !config.ClientID.IsNull() && !config.ClientID.IsUnknown() && config.ClientID.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("client_id"), "Invalid Attribute Value", "client_id must not be an empty string.")
	}
	if !config.ClientIDWO.IsNull() && !config.ClientIDWO.IsUnknown() && config.ClientIDWO.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("client_id_wo"), "Invalid Attribute Value", "client_id_wo must not be an empty string.")
	}
	if !config.ClientSecret.IsNull() && config.ClientSecret.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("client_secret"), "Invalid Attribute Value", "client_secret must not be an empty string.")
	}
	if !config.ClientSecretWO.IsNull() && config.ClientSecretWO.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("client_secret_wo"), "Invalid Attribute Value", "client_secret_wo must not be an empty string.")
	}
	if !config.ApplePrivateKeyWO.IsNull() && config.ApplePrivateKeyWO.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("apple_private_key_wo"), "Invalid Attribute Value", "apple_private_key_wo must not be an empty string.")
	}
	if hasAppleTeamID && config.AppleTeamID.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("apple_team_id"), "Invalid Attribute Value", "apple_team_id must not be an empty string.")
	}
	if hasApplePrivateKeyID && config.ApplePrivateKeyID.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("apple_private_key_id"), "Invalid Attribute Value", "apple_private_key_id must not be an empty string.")
	}
	if !config.ApplePrivateKey.IsNull() && config.ApplePrivateKey.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("apple_private_key"), "Invalid Attribute Value", "apple_private_key must not be an empty string.")
	}
	if !config.FedcmConfigURL.IsNull() && !config.FedcmConfigURL.IsUnknown() && config.FedcmConfigURL.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("fedcm_config_url"), "Invalid Attribute Value", "fedcm_config_url must not be an empty string.")
	}
	if !config.NetIDTokenOriginHeader.IsNull() && !config.NetIDTokenOriginHeader.IsUnknown() && config.NetIDTokenOriginHeader.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("net_id_token_origin_header"), "Invalid Attribute Value", "net_id_token_origin_header must not be an empty string.")
	}
	if !config.OrganizationID.IsNull() && !config.OrganizationID.IsUnknown() && config.OrganizationID.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("organization_id"), "Invalid Attribute Value", "organization_id must not be an empty string.")
	}

	if providerType == "apple" {
		// Apple: needs either client_secret OR all three Apple-specific fields
		if !hasClientSecret && !hasAllAppleFields {
			resp.Diagnostics.AddAttributeError(
				path.Root("client_secret"),
				"Missing Apple Provider Configuration",
				"Apple providers require either client_secret or all three Apple-specific attributes: apple_team_id, apple_private_key_id, and apple_private_key.",
			)
		}
		if hasAnyAppleField && !hasAllAppleFields {
			resp.Diagnostics.AddAttributeError(
				path.Root("apple_team_id"),
				"Incomplete Apple Provider Configuration",
				"When using Apple-specific attributes, all three must be set: apple_team_id, apple_private_key_id, and apple_private_key.",
			)
		}
	} else {
		// Non-Apple: client_secret is required
		if !hasClientSecret {
			resp.Diagnostics.AddAttributeError(
				path.Root("client_secret"),
				"Missing Required Attribute",
				fmt.Sprintf("client_secret is required for provider_type %q.", providerType),
			)
		}
		// Non-Apple: Apple-specific fields should not be set
		if hasAnyAppleField {
			resp.Diagnostics.AddAttributeError(
				path.Root("provider_type"),
				"Invalid Attribute Combination",
				"apple_team_id, apple_private_key_id, and apple_private_key are only valid when provider_type is \"apple\".",
			)
		}
	}
}

// defaultMapperURL returns the default Jsonnet mapper for common providers.
// This is a simple mapper that extracts email and subject from the claims.
// The base64-encoded Jsonnet maps claims to identity traits.
const defaultMapperURL = "base64://bG9jYWwgY2xhaW1zID0gc3RkLmV4dFZhcignY2xhaW1zJyk7CnsKICBpZGVudGl0eTogewogICAgdHJhaXRzOiB7CiAgICAgIGVtYWlsOiBjbGFpbXMuZW1haWwsCiAgICB9LAogIH0sCn0="

// buildProviderConfig builds the Ory provider config map. The clientID,
// clientSecret, and applePrivateKey arguments carry the resolved credential
// values (the write-only _wo value when set, otherwise the stateful attribute),
// since write-only values live only in the configuration and must be read from
// req.Config rather than the plan. See resolveCredentials.
func (r *SocialProviderResource) buildProviderConfig(ctx context.Context, plan *SocialProviderResourceModel, clientID, clientSecret, applePrivateKey types.String) map[string]interface{} {
	config := map[string]interface{}{
		"id":        plan.ProviderID.ValueString(),
		"provider":  plan.ProviderType.ValueString(),
		"client_id": clientID.ValueString(),
	}

	if !clientSecret.IsNull() && !clientSecret.IsUnknown() && clientSecret.ValueString() != "" {
		config["client_secret"] = clientSecret.ValueString()
	}
	if !plan.IssuerURL.IsNull() && !plan.IssuerURL.IsUnknown() {
		config["issuer_url"] = plan.IssuerURL.ValueString()
	}
	if !plan.Scope.IsNull() && !plan.Scope.IsUnknown() {
		var scope []string
		plan.Scope.ElementsAs(ctx, &scope, false)
		config["scope"] = scope
	}
	// mapper_url is required by the Ory API - use default if not provided
	if !plan.MapperURL.IsNull() && !plan.MapperURL.IsUnknown() && plan.MapperURL.ValueString() != "" {
		config["mapper_url"] = plan.MapperURL.ValueString()
	} else {
		config["mapper_url"] = defaultMapperURL
	}
	if !plan.AuthURL.IsNull() && !plan.AuthURL.IsUnknown() {
		config["auth_url"] = plan.AuthURL.ValueString()
	}
	if !plan.TokenURL.IsNull() && !plan.TokenURL.IsUnknown() {
		config["token_url"] = plan.TokenURL.ValueString()
	}
	if !plan.Tenant.IsNull() && !plan.Tenant.IsUnknown() {
		config["microsoft_tenant"] = plan.Tenant.ValueString()
	}

	// Auto-link — only send when explicitly set
	if !plan.AutoLink.IsNull() && !plan.AutoLink.IsUnknown() {
		config["auto_link"] = plan.AutoLink.ValueBool()
	}

	if !plan.Label.IsNull() && !plan.Label.IsUnknown() {
		config["label"] = plan.Label.ValueString()
	}

	// organization_id links the provider to a B2B SSO organization. Send it only
	// when set: Create and Update replace the whole provider object, so omitting
	// the key clears the link server-side, which is what removing the attribute
	// from configuration must do. The API rejects a non-UUID value with HTTP 400,
	// and an organization that does not exist with HTTP 500 and a foreign key
	// violation on project_revision_oidc_providers.
	// See: https://github.com/ory/terraform-provider-ory/issues/339
	if !plan.OrganizationID.IsNull() && !plan.OrganizationID.IsUnknown() && plan.OrganizationID.ValueString() != "" {
		config["organization_id"] = plan.OrganizationID.ValueString()
	}

	if !plan.AccountLinkingMode.IsNull() && !plan.AccountLinkingMode.IsUnknown() {
		config["account_linking_mode"] = plan.AccountLinkingMode.ValueString()
	}

	if !plan.AdditionalIDTokenAudiences.IsNull() && !plan.AdditionalIDTokenAudiences.IsUnknown() {
		var audiences []string
		plan.AdditionalIDTokenAudiences.ElementsAs(ctx, &audiences, false)
		config["additional_id_token_audiences"] = audiences
	}

	// AAL2 elevation lists — send only when the user configured a non-empty
	// list. Empty lists are skipped to match Read, which collapses missing and
	// empty arrays to null; sending [] would otherwise produce a perpetual diff
	// for users who explicitly write `aal2_acr_values = []`.
	if !plan.Aal2AcrValues.IsNull() && !plan.Aal2AcrValues.IsUnknown() {
		var values []string
		plan.Aal2AcrValues.ElementsAs(ctx, &values, false)
		if len(values) > 0 {
			config["aal2_acr_values"] = values
		}
	}
	if !plan.Aal2AmrValues.IsNull() && !plan.Aal2AmrValues.IsUnknown() {
		var values []string
		plan.Aal2AmrValues.ElementsAs(ctx, &values, false)
		if len(values) > 0 {
			config["aal2_amr_values"] = values
		}
	}

	if !plan.Pkce.IsNull() && !plan.Pkce.IsUnknown() {
		config["pkce"] = plan.Pkce.ValueString()
	}

	// update_identity_on_login — only send when set. Omitting it on the
	// full-object replace performed by Update lets the API fall back to its
	// default ("never"), which Read collapses to null.
	if !plan.UpdateIdentityOnLogin.IsNull() && !plan.UpdateIdentityOnLogin.IsUnknown() {
		config["update_identity_on_login"] = plan.UpdateIdentityOnLogin.ValueString()
	}

	// update_tokens_on_login follows the same rule: only send when set, so the
	// full-object replace clears it and the API falls back to "never".
	if !plan.UpdateTokensOnLogin.IsNull() && !plan.UpdateTokensOnLogin.IsUnknown() {
		config["update_tokens_on_login"] = plan.UpdateTokensOnLogin.ValueString()
	}

	// front_channel_logout — only send when set. The API stores true and false
	// alike and returns the key on read; omitting it on the full-object replace
	// performed by Update clears it server-side, which Read collapses to null.
	if !plan.FrontChannelLogout.IsNull() && !plan.FrontChannelLogout.IsUnknown() {
		config["front_channel_logout"] = plan.FrontChannelLogout.ValueBool()
	}
	if !plan.SubjectSource.IsNull() && !plan.SubjectSource.IsUnknown() {
		config["subject_source"] = plan.SubjectSource.ValueString()
	}

	// claims_source and requested_claims are sent only when set. Update replaces
	// the whole provider object, so before these attributes existed every update
	// dropped values set outside Terraform.
	// See: https://github.com/ory/terraform-provider-ory/issues/430
	if !plan.ClaimsSource.IsNull() && !plan.ClaimsSource.IsUnknown() {
		config["claims_source"] = plan.ClaimsSource.ValueString()
	}
	// ValidateConfig guarantees a JSON object, so the raw configured text is sent
	// as-is and the API stores the decoded object.
	if !plan.RequestedClaims.IsNull() && !plan.RequestedClaims.IsUnknown() {
		config["requested_claims"] = json.RawMessage(plan.RequestedClaims.ValueString())
	}

	// fedcm_config_url — only send when set to a non-empty value. Omitting it on
	// the full-object replace performed by Update clears it server-side.
	if !plan.FedcmConfigURL.IsNull() && !plan.FedcmConfigURL.IsUnknown() && plan.FedcmConfigURL.ValueString() != "" {
		config["fedcm_config_url"] = plan.FedcmConfigURL.ValueString()
	}

	// net_id_token_origin_header gets the same handling as fedcm_config_url.
	// Create and Update replace the whole provider object, so a value missing
	// here is wiped server-side on the next apply.
	// See: https://github.com/ory/terraform-provider-ory/issues/329
	if !plan.NetIDTokenOriginHeader.IsNull() && !plan.NetIDTokenOriginHeader.IsUnknown() && plan.NetIDTokenOriginHeader.ValueString() != "" {
		config["net_id_token_origin_header"] = plan.NetIDTokenOriginHeader.ValueString()
	}

	// Apple-specific fields — skip empty strings to avoid sending blank credentials
	if !plan.AppleTeamID.IsNull() && !plan.AppleTeamID.IsUnknown() && plan.AppleTeamID.ValueString() != "" {
		config["apple_team_id"] = plan.AppleTeamID.ValueString()
	}
	if !plan.ApplePrivateKeyID.IsNull() && !plan.ApplePrivateKeyID.IsUnknown() && plan.ApplePrivateKeyID.ValueString() != "" {
		config["apple_private_key_id"] = plan.ApplePrivateKeyID.ValueString()
	}
	if !applePrivateKey.IsNull() && !applePrivateKey.IsUnknown() && applePrivateKey.ValueString() != "" {
		config["apple_private_key"] = applePrivateKey.ValueString()
	}

	return config
}

// resolveCredentials returns the effective client_id, client_secret, and
// apple_private_key for an apply, preferring the write-only (_wo) value when the
// user supplied one. Write-only attribute values are nullified in the plan and
// state, so they must be read from the configuration (req.Config) at Create and
// Update time. Resolved values are used only to build the API payload; they are
// never written back into the model, so they never reach Terraform state.
func (r *SocialProviderResource) resolveCredentials(ctx context.Context, config tfsdk.Config, plan *SocialProviderResourceModel, diags *diag.Diagnostics) (clientID, clientSecret, applePrivateKey types.String) {
	clientID = plan.ClientID
	clientSecret = plan.ClientSecret
	applePrivateKey = plan.ApplePrivateKey

	var clientIDWO, clientSecretWO, applePrivateKeyWO types.String
	diags.Append(config.GetAttribute(ctx, path.Root("client_id_wo"), &clientIDWO)...)
	diags.Append(config.GetAttribute(ctx, path.Root("client_secret_wo"), &clientSecretWO)...)
	diags.Append(config.GetAttribute(ctx, path.Root("apple_private_key_wo"), &applePrivateKeyWO)...)

	if !clientIDWO.IsNull() && !clientIDWO.IsUnknown() {
		clientID = clientIDWO
	}
	if !clientSecretWO.IsNull() && !clientSecretWO.IsUnknown() {
		clientSecret = clientSecretWO
	}
	if !applePrivateKeyWO.IsNull() && !applePrivateKeyWO.IsUnknown() {
		applePrivateKey = applePrivateKeyWO
	}
	return clientID, clientSecret, applePrivateKey
}

func readOptionalString(provider map[string]interface{}, key string) types.String {
	if v, ok := provider[key].(string); ok && v != "" {
		return types.StringValue(v)
	}
	return types.StringNull()
}

// readJSONObject returns the JSON object the API reports for a key, or null
// when the key is absent or not an object. The API reports the object with
// sorted keys and normalized numbers, so the prior state text is kept when it
// encodes the same object; otherwise heredoc formatting in the configuration
// would show as drift on every plan. Without a matching prior value the object
// is encoded the way jsonencode() encodes it: compact, with sorted keys.
func readJSONObject(provider map[string]interface{}, key string, prior types.String) types.String {
	obj, ok := provider[key].(map[string]interface{})
	if !ok {
		return types.StringNull()
	}
	if !prior.IsNull() && !prior.IsUnknown() {
		var priorObj map[string]interface{}
		if json.Unmarshal([]byte(prior.ValueString()), &priorObj) == nil && reflect.DeepEqual(priorObj, obj) {
			return prior
		}
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return types.StringNull()
	}
	return types.StringValue(string(encoded))
}

// readStringList converts a JSON-decoded string array from the API into a
// types.List, returning null when the API omits the field or returns an empty
// array. Empty/null are treated identically so removing all entries from
// Terraform config matches the API's "missing" state on the next read.
func readStringList(ctx context.Context, diagnostics *diag.Diagnostics, raw interface{}) types.List {
	values, ok := raw.([]interface{})
	if !ok || len(values) == 0 {
		return types.ListNull(types.StringType)
	}
	strs := make([]string, 0, len(values))
	for _, v := range values {
		if s, ok := v.(string); ok {
			strs = append(strs, s)
		}
	}
	list, d := types.ListValueFrom(ctx, types.StringType, strs)
	diagnostics.Append(d...)
	if d.HasError() {
		return types.ListNull(types.StringType)
	}
	return list
}

// extractOIDCConfigFromProject navigates to the OIDC method config map.
func extractOIDCConfigFromProject(project *ory.Project) map[string]interface{} {
	if project.Services.Identity == nil {
		return nil
	}
	configMap := project.Services.Identity.Config
	if configMap == nil {
		return nil
	}
	selfservice, ok := configMap["selfservice"].(map[string]interface{})
	if !ok {
		return nil
	}
	methods, ok := selfservice["methods"].(map[string]interface{})
	if !ok {
		return nil
	}
	oidc, ok := methods["oidc"].(map[string]interface{})
	if !ok {
		return nil
	}
	oidcConfig, ok := oidc["config"].(map[string]interface{})
	if !ok {
		return nil
	}
	return oidcConfig
}

func extractProvidersFromProject(project *ory.Project) []map[string]interface{} {
	return providersFromOIDCConfig(extractOIDCConfigFromProject(project))
}

// providersFromOIDCConfig extracts the providers array from an OIDC config map.
func providersFromOIDCConfig(oidcConfig map[string]interface{}) []map[string]interface{} {
	if oidcConfig == nil {
		return []map[string]interface{}{}
	}
	providers, ok := oidcConfig["providers"].([]interface{})
	if !ok {
		return []map[string]interface{}{}
	}
	result := make([]map[string]interface{}, 0, len(providers))
	for _, p := range providers {
		if pm, ok := p.(map[string]interface{}); ok {
			result = append(result, pm)
		}
	}
	return result
}

// copyOIDCConfig returns a deep copy of the OIDC config map via a JSON
// round-trip so callers cannot accidentally mutate the cached project state.
// This data originates from JSON, so the round-trip is lossless and handles
// all container types without a hand-rolled recursive copy.
func copyOIDCConfig(oidcConfig map[string]interface{}) map[string]interface{} {
	if oidcConfig == nil {
		return nil
	}
	b, err := json.Marshal(oidcConfig)
	if err != nil {
		// Should never happen — the data was decoded from JSON.
		return oidcConfig
	}
	var cp map[string]interface{}
	if err := json.Unmarshal(b, &cp); err != nil {
		return oidcConfig
	}
	return cp
}

// getOIDCConfig returns the project's OIDC method config map, or nil when the
// project has no OIDC config yet.
func (r *SocialProviderResource) getOIDCConfig(ctx context.Context, projectID string) (map[string]interface{}, error) {
	// Prefer cached project state from a previous PatchProject call in this
	// Terraform run. This avoids reading stale data from the eventually-consistent
	// GetProject API, which is critical when the mutex serializes back-to-back
	// mutations — the second operation must see the first operation's result.
	if cached := r.client.GetCachedProject(projectID); cached != nil {
		return copyOIDCConfig(extractOIDCConfigFromProject(cached)), nil
	}
	project, err := r.client.GetProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("failed to get project %s: %w", projectID, err)
	}
	return extractOIDCConfigFromProject(project), nil
}

// getProviders returns just the provider list, for callers that do not need
// the surrounding OIDC config.
func (r *SocialProviderResource) getProviders(ctx context.Context, projectID string) ([]map[string]interface{}, error) {
	oidcConfig, err := r.getOIDCConfig(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return providersFromOIDCConfig(oidcConfig), nil
}

func (r *SocialProviderResource) findProviderIndex(providers []map[string]interface{}, providerID string) int {
	for i, p := range providers {
		if p["id"] == providerID {
			return i
		}
	}
	return -1
}

func (r *SocialProviderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan SocialProviderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	projectID := plan.ProjectID.ValueString()
	if projectID == "" {
		projectID = r.client.ProjectID()
	}

	clientID, clientSecret, applePrivateKey := r.resolveCredentials(ctx, req.Config, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	providerConfig := r.buildProviderConfig(ctx, &plan, clientID, clientSecret, applePrivateKey)

	// Serialize mutations to prevent concurrent read-modify-write races.
	mu := projectMutex(projectID)
	mu.Lock()
	defer mu.Unlock()

	// Get current OIDC config and providers
	oidcConfig, err := r.getOIDCConfig(ctx, projectID)
	if err != nil {
		resp.Diagnostics.AddError("Error Getting Providers", err.Error())
		return
	}
	providers := providersFromOIDCConfig(oidcConfig)

	var patches []ory.JsonPatch

	existingIndex := r.findProviderIndex(providers, plan.ProviderID.ValueString())
	if existingIndex >= 0 {
		// Replace existing
		patches = append(patches, ory.JsonPatch{
			Op:    "replace",
			Path:  fmt.Sprintf("/services/identity/config/selfservice/methods/oidc/config/providers/%d", existingIndex),
			Value: providerConfig,
		})
	} else if oidcConfig == nil {
		// No OIDC config exists yet — initialize the entire OIDC config structure
		newConfig := map[string]interface{}{
			"providers": []interface{}{providerConfig},
		}
		patches = append(patches, ory.JsonPatch{
			Op:   "add",
			Path: "/services/identity/config/selfservice/methods/oidc",
			Value: map[string]interface{}{
				"enabled": true,
				"config":  newConfig,
			},
		})
	} else {
		// OIDC config already exists — patch only the providers key so sibling
		// config keys (e.g. base_redirect_uri, possibly managed by
		// ory_project_config) are preserved. A JSON Patch "add" on an existing
		// object member replaces just that member (RFC 6902).
		if len(providers) == 0 {
			patches = append(patches,
				ory.JsonPatch{
					Op:    "add",
					Path:  "/services/identity/config/selfservice/methods/oidc/config/providers",
					Value: []interface{}{providerConfig},
				},
				ory.JsonPatch{
					Op:    "add",
					Path:  "/services/identity/config/selfservice/methods/oidc/enabled",
					Value: true,
				},
			)
		} else {
			// Add new provider to existing list
			patches = append(patches, ory.JsonPatch{
				Op:    "add",
				Path:  "/services/identity/config/selfservice/methods/oidc/config/providers/-",
				Value: providerConfig,
			})
		}
	}

	result, err := r.client.PatchProject(ctx, projectID, patches)
	if err != nil {
		resp.Diagnostics.AddError("Error Creating Social Provider", err.Error())
		return
	}

	project := result.GetProject()
	updatedProviders := extractProvidersFromProject(&project)
	if r.findProviderIndex(updatedProviders, plan.ProviderID.ValueString()) < 0 {
		resp.Diagnostics.AddError("Error Verifying Social Provider",
			fmt.Sprintf("Provider %q was not found in the PatchProject response", plan.ProviderID.ValueString()))
		return
	}

	plan.ID = plan.ProviderID
	plan.ProjectID = types.StringValue(projectID)

	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *SocialProviderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state SocialProviderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	projectID := state.ProjectID.ValueString()
	if projectID == "" {
		projectID = r.client.ProjectID()
	}

	// Validate we have a project ID
	if projectID == "" {
		resp.Diagnostics.AddError(
			"Missing Project ID",
			"Could not determine project ID. Set project_id in the resource or configure ORY_PROJECT_ID environment variable.",
		)
		return
	}

	providerID := state.ProviderID.ValueString()
	if providerID == "" {
		resp.Diagnostics.AddError(
			"Missing Provider ID",
			"provider_id is empty in state. This is a bug - please report it.",
		)
		return
	}

	var providers []map[string]interface{}
	var index = -1

	if cached := r.client.GetCachedProject(projectID); cached != nil {
		providers = extractProvidersFromProject(cached)
		index = r.findProviderIndex(providers, providerID)
	}

	if index < 0 {
		for attempt := 0; attempt < helpers.ReadRetryMaxAttempts; attempt++ {
			project, err := r.client.GetProject(ctx, projectID)
			if err != nil {
				resp.Diagnostics.AddError("Error Reading Social Provider",
					fmt.Sprintf("Failed to get providers for project %s: %v", projectID, err))
				return
			}
			providers = extractProvidersFromProject(project)

			index = r.findProviderIndex(providers, providerID)
			if index >= 0 {
				break
			}

			if attempt < helpers.ReadRetryMaxAttempts-1 {
				select {
				case <-ctx.Done():
					resp.State.RemoveResource(ctx)
					return
				case <-time.After(time.Duration(1<<attempt) * time.Second):
				}
			}
		}
	}

	if index < 0 {
		// Provider not found after retries - it may have been deleted outside of Terraform
		resp.State.RemoveResource(ctx)
		return
	}

	provider := providers[index]
	state.ProviderType = types.StringValue(fmt.Sprintf("%v", provider["provider"]))
	// Refresh client_id from the API only when it is already tracked in state.
	// When the provider is managed via the write-only client_id_wo, client_id is
	// null in state and must stay null — otherwise the API value would be written
	// to state and produce a perpetual diff against the (write-only) config.
	// ImportState seeds client_id so normal imports still round-trip it.
	if !state.ClientID.IsNull() {
		state.ClientID = types.StringValue(fmt.Sprintf("%v", provider["client_id"]))
	}
	// Don't read back client_secret for security - it's sensitive (and may be
	// supplied write-only via client_secret_wo, which is never stored).

	if issuer, ok := provider["issuer_url"].(string); ok {
		state.IssuerURL = types.StringValue(issuer)
	}

	// Read scope array
	if scope, ok := provider["scope"].([]interface{}); ok && len(scope) > 0 {
		scopeStrings := make([]string, 0, len(scope))
		for _, s := range scope {
			if str, ok := s.(string); ok {
				scopeStrings = append(scopeStrings, str)
			}
		}
		scopeList, diags := types.ListValueFrom(ctx, types.StringType, scopeStrings)
		resp.Diagnostics.Append(diags...)
		if !resp.Diagnostics.HasError() {
			state.Scope = scopeList
		}
	}

	// mapper_url is intentionally NOT read back from the API. Ory rewrites the
	// configured value (a base64://... blob or a hosted URL) into an opaque,
	// content-addressed GCS URL (https://storage.googleapis.com/.../<hash>.jsonnet).
	// Reading that transformed value into state makes it differ from the value in
	// configuration on every plan, producing a perpetual diff that repeatedly
	// replaces the whole provider object. Instead we preserve the configured value
	// already held in state (written by Create/Update). A genuine change to
	// mapper_url in configuration is still applied because Update writes the new
	// value to state; only the API's cosmetic rewrite is ignored.
	// See: https://github.com/ory/terraform-provider-ory/issues/278

	// Read auth_url for custom providers
	if authURL, ok := provider["auth_url"].(string); ok && authURL != "" {
		state.AuthURL = types.StringValue(authURL)
	}

	// Read token_url for custom providers
	if tokenURL, ok := provider["token_url"].(string); ok && tokenURL != "" {
		state.TokenURL = types.StringValue(tokenURL)
	}

	// Read microsoft_tenant for Azure providers
	if tenant, ok := provider["microsoft_tenant"].(string); ok && tenant != "" {
		state.Tenant = types.StringValue(tenant)
	}

	// auto_link is write-only — the API does not return it in responses.
	// Preserve the existing state value (same approach as client_secret).

	// Read label from API (returned on read)
	if label, ok := provider["label"].(string); ok && label != "" {
		state.Label = types.StringValue(label)
	} else {
		state.Label = types.StringNull()
	}

	// Read organization_id, which the API does return. It reports the key as JSON
	// null once the link is cleared, so a failed string assertion also has to null
	// the state value.
	if orgID, ok := provider["organization_id"].(string); ok && orgID != "" {
		state.OrganizationID = types.StringValue(orgID)
	} else {
		state.OrganizationID = types.StringNull()
	}

	// Read account_linking_mode from API (returned on read)
	if mode, ok := provider["account_linking_mode"].(string); ok && mode != "" {
		state.AccountLinkingMode = types.StringValue(mode)
	} else {
		state.AccountLinkingMode = types.StringNull()
	}

	// Read additional_id_token_audiences from API (returned on read)
	state.AdditionalIDTokenAudiences = readStringList(ctx, &resp.Diagnostics, provider["additional_id_token_audiences"])

	// Read AAL2 elevation lists, clearing state when the API omits them.
	state.Aal2AcrValues = readStringList(ctx, &resp.Diagnostics, provider["aal2_acr_values"])
	state.Aal2AmrValues = readStringList(ctx, &resp.Diagnostics, provider["aal2_amr_values"])

	if pkce, ok := provider["pkce"].(string); ok && pkce != "" {
		state.Pkce = types.StringValue(pkce)
	} else {
		state.Pkce = types.StringNull()
	}

	// Read update_identity_on_login from the API (returned on read), clearing
	// stale state when the API omits it (which it does only when the attribute
	// was never set; an explicit "never" round-trips as "never").
	if uiol, ok := provider["update_identity_on_login"].(string); ok && uiol != "" {
		state.UpdateIdentityOnLogin = types.StringValue(uiol)
	} else {
		state.UpdateIdentityOnLogin = types.StringNull()
	}

	// update_tokens_on_login round-trips the same way: an explicit "never" comes
	// back as "never", and the API omits the key only when it was never set.
	if utol, ok := provider["update_tokens_on_login"].(string); ok && utol != "" {
		state.UpdateTokensOnLogin = types.StringValue(utol)
	} else {
		state.UpdateTokensOnLogin = types.StringNull()
	}

	// Read front_channel_logout from the API (returned on read for both true and
	// false), clearing stale state when the API omits it, which it does only
	// when the attribute was never set.
	if fcl, ok := provider["front_channel_logout"].(bool); ok {
		state.FrontChannelLogout = types.BoolValue(fcl)
	} else {
		state.FrontChannelLogout = types.BoolNull()
	}
	state.SubjectSource = readOptionalString(provider, "subject_source")
	state.ClaimsSource = readOptionalString(provider, "claims_source")
	state.RequestedClaims = readJSONObject(provider, "requested_claims", state.RequestedClaims)

	// Read fedcm_config_url from the API (returned on read), clearing stale state
	// when the API omits it.
	if fedcmURL, ok := provider["fedcm_config_url"].(string); ok && fedcmURL != "" {
		state.FedcmConfigURL = types.StringValue(fedcmURL)
	} else {
		state.FedcmConfigURL = types.StringNull()
	}

	// Read net_id_token_origin_header from the API (returned on read), clearing
	// stale state when the API omits it.
	if originHeader, ok := provider["net_id_token_origin_header"].(string); ok && originHeader != "" {
		state.NetIDTokenOriginHeader = types.StringValue(originHeader)
	} else {
		state.NetIDTokenOriginHeader = types.StringNull()
	}

	// Read Apple-specific fields, clearing stale state when not returned by the API
	if teamID, ok := provider["apple_team_id"].(string); ok && teamID != "" {
		state.AppleTeamID = types.StringValue(teamID)
	} else {
		state.AppleTeamID = types.StringNull()
	}
	if keyID, ok := provider["apple_private_key_id"].(string); ok && keyID != "" {
		state.ApplePrivateKeyID = types.StringValue(keyID)
	} else {
		state.ApplePrivateKeyID = types.StringNull()
	}
	// Don't read back apple_private_key for security - it's sensitive

	// Always ensure ID and ProjectID are set in state
	state.ID = types.StringValue(providerID)
	state.ProjectID = types.StringValue(projectID)

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *SocialProviderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state SocialProviderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	projectID := plan.ProjectID.ValueString()
	if projectID == "" {
		projectID = r.client.ProjectID()
	}

	clientID, clientSecret, applePrivateKey := r.resolveCredentials(ctx, req.Config, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	providerConfig := r.buildProviderConfig(ctx, &plan, clientID, clientSecret, applePrivateKey)

	// If auto_link was previously set but is now removed from config,
	// explicitly send false to disable it server-side (auto_link is write-only
	// and has security implications, so removal should reliably disable it).
	if plan.AutoLink.IsNull() && !state.AutoLink.IsNull() {
		providerConfig["auto_link"] = false
	}

	// Serialize mutations to prevent concurrent read-modify-write races.
	mu := projectMutex(projectID)
	mu.Lock()
	defer mu.Unlock()

	oidcConfig, err := r.getOIDCConfig(ctx, projectID)
	if err != nil {
		resp.Diagnostics.AddError("Error Getting Providers", err.Error())
		return
	}
	providers := providersFromOIDCConfig(oidcConfig)

	index := r.findProviderIndex(providers, plan.ProviderID.ValueString())
	if index < 0 {
		resp.Diagnostics.AddError("Provider Not Found",
			fmt.Sprintf("Provider '%s' not found", plan.ProviderID.ValueString()))
		return
	}

	patches := []ory.JsonPatch{{
		Op:    "replace",
		Path:  fmt.Sprintf("/services/identity/config/selfservice/methods/oidc/config/providers/%d", index),
		Value: providerConfig,
	}}

	_, err = r.client.PatchProject(ctx, projectID, patches)
	if err != nil {
		resp.Diagnostics.AddError("Error Updating Social Provider", err.Error())
		return
	}

	plan.ID = plan.ProviderID
	plan.ProjectID = types.StringValue(projectID)

	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *SocialProviderResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state SocialProviderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	projectID := state.ProjectID.ValueString()
	if projectID == "" {
		projectID = r.client.ProjectID()
	}

	// Serialize mutations to prevent concurrent read-modify-write races.
	mu := projectMutex(projectID)
	mu.Lock()
	defer mu.Unlock()

	oidcConfig, err := r.getOIDCConfig(ctx, projectID)
	if err != nil {
		resp.Diagnostics.AddError("Error Getting Providers", err.Error())
		return
	}
	providers := providersFromOIDCConfig(oidcConfig)

	index := r.findProviderIndex(providers, state.ProviderID.ValueString())
	if index < 0 {
		return // Already deleted
	}

	var patches []ory.JsonPatch

	// If this is the last provider, disable the OIDC method and clear the
	// providers array to avoid leaving an invalid state with an empty list
	if len(providers) == 1 {
		// Patch enabled and providers individually instead of replacing the
		// whole OIDC method node, which would wipe sibling config keys such as
		// base_redirect_uri (possibly managed by ory_project_config). A JSON
		// Patch "add" on an existing object member replaces just that member
		// (RFC 6902).
		patches = append(patches,
			ory.JsonPatch{
				Op:    "add",
				Path:  "/services/identity/config/selfservice/methods/oidc/enabled",
				Value: false,
			},
			ory.JsonPatch{
				Op:    "add",
				Path:  "/services/identity/config/selfservice/methods/oidc/config/providers",
				Value: []interface{}{},
			},
		)
	} else {
		// Remove the specific provider by index
		patches = append(patches, ory.JsonPatch{
			Op:   "remove",
			Path: fmt.Sprintf("/services/identity/config/selfservice/methods/oidc/config/providers/%d", index),
		})
	}

	_, err = r.client.PatchProject(ctx, projectID, patches)
	if err != nil {
		resp.Diagnostics.AddError("Error Deleting Social Provider", err.Error())
		return
	}
}

func (r *SocialProviderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("provider_id"), req.ID)...)

	// Seed client_id from the API. Read only refreshes client_id when it is
	// already present in state (so providers managed via the write-only
	// client_id_wo keep it out of state). Without seeding it here, the
	// post-import refresh would leave client_id null for a normally-managed
	// provider. Best-effort: if the lookup fails, Read still recovers everything
	// except client_id, and the next apply reconciles it.
	projectID := r.client.ProjectID()
	if projectID == "" {
		return
	}
	providers, err := r.getProviders(ctx, projectID)
	if err != nil {
		return
	}
	index := r.findProviderIndex(providers, req.ID)
	if index < 0 {
		return
	}
	if clientID, ok := providers[index]["client_id"].(string); ok && clientID != "" {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("client_id"), clientID)...)
	}
}
