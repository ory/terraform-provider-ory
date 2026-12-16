package samlprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	ory "github.com/ory/client-go"

	"github.com/ory/terraform-provider-ory/internal/client"
	"github.com/ory/terraform-provider-ory/internal/helpers"
)

var (
	_ resource.Resource                   = &SAMLProviderResource{}
	_ resource.ResourceWithConfigure      = &SAMLProviderResource{}
	_ resource.ResourceWithImportState    = &SAMLProviderResource{}
	_ resource.ResourceWithValidateConfig = &SAMLProviderResource{}
	_ resource.ResourceWithModifyPlan     = &SAMLProviderResource{}
)

// projectMutexes serializes Create, Update, and Delete operations per project.
// The Ory API stores SAML providers as an array in the project config. All
// mutations use a read-modify-write pattern (read providers → build patch →
// PatchProject). Without serialization, concurrent operations read the same
// stale state and the last write wins, silently discarding the others.
// See: https://github.com/ory/terraform-provider-ory/issues/165
var projectMutexes sync.Map // map[projectID]*sync.Mutex

func projectMutex(projectID string) *sync.Mutex {
	v, _ := projectMutexes.LoadOrStore(projectID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func NewResource() resource.Resource {
	return &SAMLProviderResource{}
}

type SAMLProviderResource struct {
	client *client.OryClient
}

type SAMLProviderResourceModel struct {
	ID                        types.String `tfsdk:"id"`
	ProjectID                 types.String `tfsdk:"project_id"`
	ProviderID                types.String `tfsdk:"provider_id"`
	Label                     types.String `tfsdk:"label"`
	MapperURL                 types.String `tfsdk:"mapper_url"`
	RawIDPMetadataXML         types.String `tfsdk:"raw_idp_metadata_xml"`
	OrganizationID            types.String `tfsdk:"organization_id"`
	AudienceOverrideBaseURL   types.String `tfsdk:"audience_override_base_url"`
	ProxySAMLAudienceOverride types.String `tfsdk:"proxy_saml_audience_override"`
	IdPInitiatedLoginEnabled  types.Bool   `tfsdk:"idp_initiated_login_enabled"`
	SPEntityID                types.String `tfsdk:"sp_entity_id"`
	AdditionalACSURLs         types.List   `tfsdk:"additional_acs_urls"`
	PolisRouteKind            types.String `tfsdk:"polis_route_kind"`

	// Native engine settings.
	Engine                           types.String `tfsdk:"engine"`
	Binding                          types.String `tfsdk:"binding"`
	SignAuthnRequests                types.Bool   `tfsdk:"sign_authn_requests"`
	ForceAuthn                       types.Bool   `tfsdk:"force_authn"`
	RequireEncryptedAssertion        types.Bool   `tfsdk:"require_encrypted_assertion"`
	PolisCompatIgnoreEncryptedNameID types.Bool   `tfsdk:"polis_compat_ignore_encrypted_name_id"`
	AllowedNameIDFormats             types.List   `tfsdk:"allowed_name_id_formats"`
	AllowedSignatureAlgorithms       types.List   `tfsdk:"allowed_signature_algorithms"`
	AllowedDigestAlgorithms          types.List   `tfsdk:"allowed_digest_algorithms"`
	IDPMetadataURL                   types.String `tfsdk:"idp_metadata_url"`
	SPKey                            types.String `tfsdk:"sp_key"`
}

const (
	engineJackson = "jackson"
	engineNative  = "native"
)

// nativeOnlyAttributes returns the configured attributes that only the native
// engine supports. The API accepts them on the jackson engine with HTTP 200
// but drops them, so every plan would show them as a change.
func nativeOnlyAttributes(m *SAMLProviderResourceModel) []string {
	var names []string
	for _, a := range []struct {
		name  string
		value attr.Value
	}{
		{"binding", m.Binding},
		{"sign_authn_requests", m.SignAuthnRequests},
		{"force_authn", m.ForceAuthn},
		{"require_encrypted_assertion", m.RequireEncryptedAssertion},
		{"polis_compat_ignore_encrypted_name_id", m.PolisCompatIgnoreEncryptedNameID},
		{"allowed_name_id_formats", m.AllowedNameIDFormats},
		{"allowed_signature_algorithms", m.AllowedSignatureAlgorithms},
		{"allowed_digest_algorithms", m.AllowedDigestAlgorithms},
		{"idp_metadata_url", m.IDPMetadataURL},
		{"sp_key", m.SPKey},
	} {
		if !a.value.IsNull() && !a.value.IsUnknown() {
			names = append(names, a.name)
		}
	}
	return names
}

func (r *SAMLProviderResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_saml_provider"
}

func (r *SAMLProviderResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages an Ory Network SAML identity provider (Ory Polis).",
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
				Description: "Unique identifier for the SAML provider (used in ACS callback URLs).",
				Required:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"label": schema.StringAttribute{
				Description: "Human-readable label for the provider, displayed on the login button (e.g., \"Sign in with Corporate SSO\").",
				Optional:    true,
			},
			"mapper_url": schema.StringAttribute{
				Description: "Jsonnet mapper URL for mapping SAML attributes to identity traits. Accepts a URL (http/https) or a base64-encoded Jsonnet template prefixed with `base64://`. If not set, a default mapper that extracts email from claims will be used.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(mapperURLRegex, "must start with base64://, http://, or https://"),
				},
			},
			"raw_idp_metadata_xml": schema.StringAttribute{
				Description: "SAML IDP metadata XML. Accepts a URL (http/https) or a base64-encoded XML prefixed with `base64://`. The provider needs it to establish trust with the identity provider. Required unless `engine` is `native` and `idp_metadata_url` is set.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(mapperURLRegex, "must start with base64://, http://, or https://"),
				},
			},
			"organization_id": schema.StringAttribute{
				Description: "Organization ID to associate this SAML provider with (for B2B SSO).",
				Optional:    true,
			},
			"audience_override_base_url": schema.StringAttribute{
				Description: "Override the base URL used when computing the SAML SP audience (EntityID). Useful when running Ory behind a custom domain.",
				Optional:    true,
			},
			"proxy_saml_audience_override": schema.StringAttribute{
				Description: "Customer-controlled override of the SAML Audience (EntityID) sent to the identity provider.",
				Optional:    true,
			},
			"idp_initiated_login_enabled": schema.BoolAttribute{
				Description: "Enable IdP-initiated login for this provider. When true, users can start a login from the identity provider's app launcher, and the Polis connection's default redirect URL points at the Ory IdP-initiated login entry point instead of the SAML callback. Defaults to false.",
				Optional:    true,
			},
			// sp_entity_id has no UseStateForUnknown: a new or changed
			// proxy_saml_audience_override also changes it on the server.
			"sp_entity_id": schema.StringAttribute{
				Description: "SP entity ID of the provider, the audience that its IdP sends. Ory stores the project or organization default when it first saves the provider, and you can set your own value, such as a URN. Removing the attribute from the configuration keeps the stored value. A new or changed `proxy_saml_audience_override` also sets this value.",
				Optional:    true,
				Computed:    true,
			},
			"additional_acs_urls": schema.ListAttribute{
				Description: "Up to 10 further ACS URLs that the provider's SAML connection accepts as the Recipient, for example URLs of a proxy in front of Ory. They apply only to a provider on its own ACS URL route, where `polis_route_kind` is `own`. Set an empty list to remove the URLs. Removing the attribute from the configuration keeps the stored list.",
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				Validators: []validator.List{
					listvalidator.SizeAtMost(10),
				},
				PlanModifiers: []planmodifier.List{
					listplanmodifier.UseStateForUnknown(),
				},
			},
			"polis_route_kind": schema.StringAttribute{
				Description: "ACS URL route of the provider's SAML connection: `own` for the provider's own route, `/saml/api/oauth/saml/<provider_id>`, or `shared` for the route that the project's providers share. Ory sets it when it creates the connection. A new provider gets its own route while the project's Per-provider SAML ACS URLs setting is on. Null while Ory has stored no route.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"engine": schema.StringAttribute{
				Description: "SAML engine that serves the provider: `jackson`, the default, which is Ory Polis, or `native`, the native Ory Kratos SAML engine. The native engine needs `preview_enable_native_saml_engine` set to true in the project's `ory_project_config`. Attributes described as native engine only need `native`.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(engineJackson),
				Validators: []validator.String{
					stringvalidator.OneOf(engineJackson, engineNative),
				},
			},
			"binding": schema.StringAttribute{
				Description: "SAML binding that sends authentication requests to the IdP: `http-post` or `http-redirect`. Without a value, the native engine uses HTTP-Redirect when the IdP metadata lists it, and HTTP-POST otherwise. Native engine only.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("http-post", "http-redirect"),
				},
			},
			"sign_authn_requests": schema.BoolAttribute{
				Description: "Sign the SAML authentication requests sent to the IdP. Defaults to false. Native engine only.",
				Optional:    true,
			},
			"force_authn": schema.BoolAttribute{
				Description: "Ask the IdP to authenticate the user again, even if the user has a session at the IdP. Applies to logins that Ory starts, not to IdP-initiated logins. Defaults to false. Native engine only.",
				Optional:    true,
			},
			"require_encrypted_assertion": schema.BoolAttribute{
				Description: "Reject SAML responses whose assertion is not encrypted. Defaults to false. Native engine only.",
				Optional:    true,
			},
			"polis_compat_ignore_encrypted_name_id": schema.BoolAttribute{
				Description: "Leave an encrypted NameID unread and identify the user by the `id` attribute, the `nameidentifier` attribute or the email address, as Ory Polis does. Set it for a provider moved from Ory Polis whose IdP encrypts the NameID, so that its users keep their identities. Defaults to false. Native engine only.",
				Optional:    true,
			},
			"allowed_name_id_formats": schema.ListAttribute{
				Description: "NameID formats that the provider accepts from the IdP, such as `urn:oasis:names:tc:SAML:2.0:nameid-format:persistent`. Without a value or with an empty list, the engine defaults apply: persistent, emailAddress and unspecified. Native engine only.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"allowed_signature_algorithms": schema.ListAttribute{
				Description: "Signature algorithms that the provider accepts for signed SAML messages: `http://www.w3.org/2001/04/xmldsig-more#rsa-sha256`, `http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha256` or `http://www.w3.org/2000/09/xmldsig#rsa-sha1`. Without a value or with an empty list, every supported algorithm is accepted. Native engine only.",
				Optional:    true,
				ElementType: types.StringType,
				Validators: []validator.List{
					listvalidator.ValueStringsAre(stringvalidator.OneOf(
						"http://www.w3.org/2001/04/xmldsig-more#rsa-sha256",
						"http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha256",
						"http://www.w3.org/2000/09/xmldsig#rsa-sha1",
					)),
				},
			},
			"allowed_digest_algorithms": schema.ListAttribute{
				Description: "Digest algorithms that the provider accepts for signed SAML messages: `http://www.w3.org/2001/04/xmlenc#sha256` or `http://www.w3.org/2000/09/xmldsig#sha1`. Without a value or with an empty list, every supported algorithm is accepted. Native engine only.",
				Optional:    true,
				ElementType: types.StringType,
				Validators: []validator.List{
					listvalidator.ValueStringsAre(stringvalidator.OneOf(
						"http://www.w3.org/2001/04/xmlenc#sha256",
						"http://www.w3.org/2000/09/xmldsig#sha1",
					)),
				},
			},
			"idp_metadata_url": schema.StringAttribute{
				Description: "HTTPS URL of the IdP's SAML metadata. Ory Kratos fetches and refreshes it, so the IdP can rotate its signing certificate without a configuration change. Set it instead of `raw_idp_metadata_xml`. Ory checks that the host resolves when it saves the provider. Native engine only.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(httpsURLRegex, "must be an https:// URL"),
				},
			},
			"sp_key": schema.StringAttribute{
				Description: "Key pair that the provider signs authentication requests with and decrypts assertions with. Without a value, the provider uses the project's key pair. `builtin:polis_compat` selects the Ory Polis key pair, for an IdP that is set up with the Ory Polis certificate, such as a provider moved from Ory Polis. Native engine only.",
				Optional:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("builtin:polis_compat"),
				},
			},
		},
	}
}

func (r *SAMLProviderResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *SAMLProviderResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config SAMLProviderResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Reject empty strings so the plan doesn't silently diverge. Read collapses
	// empty API responses to null, but Create/Update would otherwise send "" for
	// required fields and drop it for optional ones — the resulting drift would
	// never converge across applies.
	rejectEmpty := func(attr string, v types.String) {
		if !v.IsNull() && !v.IsUnknown() && v.ValueString() == "" {
			resp.Diagnostics.AddAttributeError(
				path.Root(attr),
				"Invalid Attribute Value",
				fmt.Sprintf("%s must not be an empty string.", attr),
			)
		}
	}

	rejectEmpty("provider_id", config.ProviderID)
	rejectEmpty("raw_idp_metadata_xml", config.RawIDPMetadataXML)
	rejectEmpty("label", config.Label)
	rejectEmpty("organization_id", config.OrganizationID)
	rejectEmpty("audience_override_base_url", config.AudienceOverrideBaseURL)
	rejectEmpty("proxy_saml_audience_override", config.ProxySAMLAudienceOverride)

	// The checks below mirror the API's engine rules and need a known engine.
	// An unset engine is jackson, the default.
	if config.Engine.IsUnknown() {
		return
	}
	if config.Engine.ValueString() != engineNative {
		for _, name := range nativeOnlyAttributes(&config) {
			resp.Diagnostics.AddAttributeError(
				path.Root(name),
				"Attribute Needs the Native Engine",
				fmt.Sprintf("%s is only supported by the native SAML engine. Set engine to \"native\" or remove %s.", name, name),
			)
		}
		if config.RawIDPMetadataXML.IsNull() {
			resp.Diagnostics.AddAttributeError(
				path.Root("raw_idp_metadata_xml"),
				"Missing Attribute",
				"raw_idp_metadata_xml is required unless engine is \"native\" and idp_metadata_url is set.",
			)
		}
		return
	}
	if !config.RawIDPMetadataXML.IsUnknown() && !config.IDPMetadataURL.IsUnknown() &&
		config.RawIDPMetadataXML.IsNull() == config.IDPMetadataURL.IsNull() {
		resp.Diagnostics.AddAttributeError(
			path.Root("idp_metadata_url"),
			"Invalid Attribute Combination",
			"A provider on the native engine needs exactly one of raw_idp_metadata_xml or idp_metadata_url.",
		)
	}
	if !config.AdditionalACSURLs.IsNull() && !config.AdditionalACSURLs.IsUnknown() && len(config.AdditionalACSURLs.Elements()) > 0 {
		resp.Diagnostics.AddAttributeError(
			path.Root("additional_acs_urls"),
			"Attribute Needs the Jackson Engine",
			"additional_acs_urls is only supported by the jackson engine. Remove it or set it to an empty list.",
		)
	}
}

// ModifyPlan marks the values that Ory recomputes on an engine change as
// unknown. A move to the jackson engine creates the provider's SAML connection
// and its ACS URL route, and a move to the native engine removes the
// connection's additional ACS URLs. Without this, the prior state values
// planned by UseStateForUnknown would not match the values after the apply.
func (r *SAMLProviderResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var planned, prior types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("engine"), &planned)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("engine"), &prior)...)
	if resp.Diagnostics.HasError() || planned.Equal(prior) {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("polis_route_kind"), types.StringUnknown())...)
	var configured types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("additional_acs_urls"), &configured)...)
	if configured.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("additional_acs_urls"), types.ListUnknown(types.StringType))...)
	}
}

// defaultMapperURL returns the default Jsonnet mapper. Ory's SAML backend
// (Polis/Jackson) surfaces claims under the same `claims` variable used by
// OIDC mappers, so this matches the social_provider default.
const defaultMapperURL = "base64://bG9jYWwgY2xhaW1zID0gc3RkLmV4dFZhcignY2xhaW1zJyk7CnsKICBpZGVudGl0eTogewogICAgdHJhaXRzOiB7CiAgICAgIGVtYWlsOiBjbGFpbXMuZW1haWwsCiAgICB9LAogIH0sCn0="

func (r *SAMLProviderResource) buildProviderConfig(plan *SAMLProviderResourceModel) map[string]interface{} {
	config := map[string]interface{}{
		"id": plan.ProviderID.ValueString(),
	}

	if !plan.RawIDPMetadataXML.IsNull() && !plan.RawIDPMetadataXML.IsUnknown() && plan.RawIDPMetadataXML.ValueString() != "" {
		config["raw_idp_metadata_xml"] = plan.RawIDPMetadataXML.ValueString()
	}
	if !plan.Label.IsNull() && !plan.Label.IsUnknown() && plan.Label.ValueString() != "" {
		config["label"] = plan.Label.ValueString()
	}
	if !plan.MapperURL.IsNull() && !plan.MapperURL.IsUnknown() && plan.MapperURL.ValueString() != "" {
		config["mapper_url"] = plan.MapperURL.ValueString()
	} else {
		config["mapper_url"] = defaultMapperURL
	}
	if !plan.OrganizationID.IsNull() && !plan.OrganizationID.IsUnknown() && plan.OrganizationID.ValueString() != "" {
		config["organization_id"] = plan.OrganizationID.ValueString()
	}
	if !plan.AudienceOverrideBaseURL.IsNull() && !plan.AudienceOverrideBaseURL.IsUnknown() && plan.AudienceOverrideBaseURL.ValueString() != "" {
		config["audience_override_base_url"] = plan.AudienceOverrideBaseURL.ValueString()
	}
	if !plan.ProxySAMLAudienceOverride.IsNull() && !plan.ProxySAMLAudienceOverride.IsUnknown() && plan.ProxySAMLAudienceOverride.ValueString() != "" {
		config["proxy_saml_audience_override"] = plan.ProxySAMLAudienceOverride.ValueString()
	}
	if !plan.IdPInitiatedLoginEnabled.IsNull() && !plan.IdPInitiatedLoginEnabled.IsUnknown() {
		config["idp_initiated_login_enabled"] = plan.IdPInitiatedLoginEnabled.ValueBool()
	}
	// Ory keeps the stored sp_entity_id and additional_acs_urls when the entry
	// leaves them out, so only configured values are sent. An empty list
	// removes the stored URLs.
	if !plan.SPEntityID.IsNull() && !plan.SPEntityID.IsUnknown() && plan.SPEntityID.ValueString() != "" {
		config["sp_entity_id"] = plan.SPEntityID.ValueString()
	}
	if urls, ok := listStrings(plan.AdditionalACSURLs); ok {
		config["additional_acs_urls"] = urls
	}

	// Every save replaces the whole provider entry, and Ory resets each engine
	// setting that the entry leaves out, so only configured values are sent.
	for key, v := range map[string]types.String{
		"engine":           plan.Engine,
		"binding":          plan.Binding,
		"idp_metadata_url": plan.IDPMetadataURL,
		"sp_key":           plan.SPKey,
	} {
		if !v.IsNull() && !v.IsUnknown() {
			config[key] = v.ValueString()
		}
	}
	for key, v := range map[string]types.Bool{
		"sign_authn_requests":                   plan.SignAuthnRequests,
		"force_authn":                           plan.ForceAuthn,
		"require_encrypted_assertion":           plan.RequireEncryptedAssertion,
		"polis_compat_ignore_encrypted_name_id": plan.PolisCompatIgnoreEncryptedNameID,
	} {
		if !v.IsNull() && !v.IsUnknown() {
			config[key] = v.ValueBool()
		}
	}
	for key, v := range map[string]types.List{
		"allowed_name_id_formats":      plan.AllowedNameIDFormats,
		"allowed_signature_algorithms": plan.AllowedSignatureAlgorithms,
		"allowed_digest_algorithms":    plan.AllowedDigestAlgorithms,
	} {
		if values, ok := listStrings(v); ok {
			config[key] = values
		}
	}

	return config
}

// listStrings returns the elements of a known list. It reports false for a
// null or unknown list.
func listStrings(l types.List) ([]string, bool) {
	if l.IsNull() || l.IsUnknown() {
		return nil, false
	}
	values := make([]string, 0, len(l.Elements()))
	for _, e := range l.Elements() {
		if s, ok := e.(types.String); ok {
			values = append(values, s.ValueString())
		}
	}
	return values, true
}

// readString maps a string key of the provider entry to state. A missing or
// empty key reads as null.
func readString(provider map[string]interface{}, key string) types.String {
	if v, ok := provider[key].(string); ok && v != "" {
		return types.StringValue(v)
	}
	return types.StringNull()
}

// readBool maps a bool key of the provider entry to state. The native engine
// settings keep an explicit false, so only a missing key reads as null.
func readBool(provider map[string]interface{}, key string) types.Bool {
	if v, ok := provider[key].(bool); ok {
		return types.BoolValue(v)
	}
	return types.BoolNull()
}

// readStringList maps a list key of the provider entry to state. The API
// prunes an empty list, so a missing key keeps a known empty prior value and
// reads as null otherwise.
func readStringList(provider map[string]interface{}, key string, prior types.List) types.List {
	if raw, ok := provider[key].([]interface{}); ok && len(raw) > 0 {
		values := make([]attr.Value, 0, len(raw))
		for _, v := range raw {
			if s, ok := v.(string); ok {
				values = append(values, types.StringValue(s))
			}
		}
		return types.ListValueMust(types.StringType, values)
	}
	if !prior.IsNull() && !prior.IsUnknown() && len(prior.Elements()) == 0 {
		return prior
	}
	return types.ListNull(types.StringType)
}

// readPolisRouteKind reads the provider's ACS URL route from the normalized
// project revision, because the identity config does not report it. A failed
// read leaves the value null, so the next Read tries again.
func (r *SAMLProviderResource) readPolisRouteKind(ctx context.Context, projectID, providerID string, diags *diag.Diagnostics) types.String {
	revision, err := r.client.GetProjectNormalizedRevision(ctx, projectID)
	if err != nil {
		diags.AddWarning("Could Not Read polis_route_kind", err.Error())
		return types.StringNull()
	}
	providers, _ := revision["kratos_selfservice_methods_saml_config_providers"].([]interface{})
	for _, p := range providers {
		provider, _ := p.(map[string]interface{})
		if id, _ := provider["provider_id"].(string); id != providerID {
			continue
		}
		if kind, _ := provider["polis_route_kind"].(string); kind != "" {
			return types.StringValue(kind)
		}
	}
	return types.StringNull()
}

// setComputedAttributes fills the attributes that Ory computes, from the
// provider entry that the API returned and, for polis_route_kind, from the
// normalized revision when the model does not hold a route yet.
func (r *SAMLProviderResource) setComputedAttributes(ctx context.Context, projectID string, model *SAMLProviderResourceModel, provider map[string]interface{}, diags *diag.Diagnostics) {
	if id, ok := provider["sp_entity_id"].(string); ok && id != "" {
		model.SPEntityID = types.StringValue(id)
	} else {
		model.SPEntityID = types.StringNull()
	}
	model.AdditionalACSURLs = readStringList(provider, "additional_acs_urls", model.AdditionalACSURLs)
	if model.PolisRouteKind.IsNull() || model.PolisRouteKind.IsUnknown() {
		model.PolisRouteKind = r.readPolisRouteKind(ctx, projectID, model.ProviderID.ValueString(), diags)
	}
}

// readIdPInitiatedLoginEnabled maps the provider entry's
// idp_initiated_login_enabled key to state. The API keeps the key only when it
// is true and prunes an explicit false, so a missing key reads as false when
// the prior state holds false (the user configured it) and as null otherwise.
// A prior true with a missing key reads as null, which surfaces the drift.
func readIdPInitiatedLoginEnabled(provider map[string]interface{}, prior types.Bool) types.Bool {
	if enabled, ok := provider["idp_initiated_login_enabled"].(bool); ok {
		return types.BoolValue(enabled)
	}
	if !prior.IsNull() && !prior.IsUnknown() && !prior.ValueBool() {
		return types.BoolValue(false)
	}
	return types.BoolNull()
}

// samlMethodPath is the config node that holds the whole SAML method
// configuration: its `enabled` flag and its `config` object.
const samlMethodPath = "/services/identity/config/selfservice/methods/saml"

// samlMethodPatches returns the patches that set the SAML method's enabled flag
// and its providers array. Both the first-provider create and the last-provider
// delete need this.
//
// When the method node is absent it is created in one operation, which loses
// nothing. When it already exists each key is patched on its own. A JSON Patch
// "add" or "replace" whose path is an object node replaces that whole object
// (RFC 6902), so writing the node wholesale silently discards every sibling key
// Ory keeps under it. ory_social_provider had the same defect on the OIDC node,
// where it discarded `config.base_redirect_uri` and `enable_auto_link_policy`.
// See https://github.com/ory/terraform-provider-ory/issues/332
func samlMethodPatches(nodeExists, enabled bool, providers []interface{}) []ory.JsonPatch {
	if !nodeExists {
		return []ory.JsonPatch{{
			Op:   "add",
			Path: samlMethodPath,
			Value: map[string]interface{}{
				"enabled": enabled,
				"config": map[string]interface{}{
					"providers": providers,
				},
			},
		}}
	}
	return []ory.JsonPatch{
		{
			Op:    "add",
			Path:  samlMethodPath + "/enabled",
			Value: enabled,
		},
		{
			Op:    "add",
			Path:  samlMethodPath + "/config/providers",
			Value: providers,
		},
	}
}

// extractSAMLConfigFromProject navigates to the SAML method config map.
func extractSAMLConfigFromProject(project *ory.Project) map[string]interface{} {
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
	saml, ok := methods["saml"].(map[string]interface{})
	if !ok {
		return nil
	}
	samlConfig, ok := saml["config"].(map[string]interface{})
	if !ok {
		return nil
	}
	return samlConfig
}

func extractProvidersFromProject(project *ory.Project) []map[string]interface{} {
	return providersFromSAMLConfig(extractSAMLConfigFromProject(project))
}

// providersFromSAMLConfig reads the providers array out of a SAML method config
// map. A nil map, which means the method node is absent, yields no providers.
func providersFromSAMLConfig(samlConfig map[string]interface{}) []map[string]interface{} {
	if samlConfig == nil {
		return []map[string]interface{}{}
	}
	providers, ok := samlConfig["providers"].([]interface{})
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

// copySAMLConfig returns a deep copy of the SAML method config via a JSON
// round-trip so callers cannot accidentally mutate the cached project state.
func copySAMLConfig(samlConfig map[string]interface{}) map[string]interface{} {
	b, err := json.Marshal(samlConfig)
	if err != nil {
		return samlConfig
	}
	var cp map[string]interface{}
	if err := json.Unmarshal(b, &cp); err != nil {
		return samlConfig
	}
	return cp
}

func (r *SAMLProviderResource) getProviders(ctx context.Context, projectID string) ([]map[string]interface{}, error) {
	samlConfig, err := r.getSAMLConfig(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return providersFromSAMLConfig(samlConfig), nil
}

// getSAMLConfig returns the SAML method config map, or nil when the method node
// is absent from the project config. Callers need that distinction: an absent
// node can be written wholesale, while an existing one must be patched key by
// key. See samlMethodPatches.
func (r *SAMLProviderResource) getSAMLConfig(ctx context.Context, projectID string) (map[string]interface{}, error) {
	if cached := r.client.GetCachedProject(projectID); cached != nil {
		samlConfig := extractSAMLConfigFromProject(cached)
		if samlConfig == nil {
			return nil, nil
		}
		return copySAMLConfig(samlConfig), nil
	}
	project, err := r.client.GetProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("failed to get project %s: %w", projectID, err)
	}
	return extractSAMLConfigFromProject(project), nil
}

func (r *SAMLProviderResource) findProviderIndex(providers []map[string]interface{}, providerID string) int {
	for i, p := range providers {
		if p["id"] == providerID {
			return i
		}
	}
	return -1
}

func (r *SAMLProviderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan SAMLProviderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	projectID := plan.ProjectID.ValueString()
	if projectID == "" {
		projectID = r.client.ProjectID()
	}

	providerConfig := r.buildProviderConfig(&plan)

	mu := projectMutex(projectID)
	mu.Lock()
	defer mu.Unlock()

	samlConfig, err := r.getSAMLConfig(ctx, projectID)
	if err != nil {
		resp.Diagnostics.AddError("Error Getting SAML Providers", err.Error())
		return
	}
	providers := providersFromSAMLConfig(samlConfig)

	var patches []ory.JsonPatch
	existingIndex := r.findProviderIndex(providers, plan.ProviderID.ValueString())

	switch {
	case existingIndex >= 0:
		// Replace existing
		patches = append(patches, ory.JsonPatch{
			Op:    "replace",
			Path:  fmt.Sprintf("%s/config/providers/%d", samlMethodPath, existingIndex),
			Value: providerConfig,
		})
	case len(providers) == 0:
		// Adding the first provider also enables the method. Patch the two keys
		// individually when the method node already exists so sibling keys under
		// it survive; only an absent node is written wholesale.
		patches = append(patches, samlMethodPatches(samlConfig != nil, true,
			[]interface{}{providerConfig})...)
	default:
		patches = append(patches, ory.JsonPatch{
			Op:    "add",
			Path:  samlMethodPath + "/config/providers/-",
			Value: providerConfig,
		})
	}

	result, err := r.client.PatchProject(ctx, projectID, patches)
	if err != nil {
		resp.Diagnostics.AddError("Error Creating SAML Provider", apiErrorDetail(err))
		return
	}

	project := result.GetProject()
	updatedProviders := extractProvidersFromProject(&project)
	createdIndex := r.findProviderIndex(updatedProviders, plan.ProviderID.ValueString())
	if createdIndex < 0 {
		resp.Diagnostics.AddError("Error Verifying SAML Provider",
			fmt.Sprintf("Provider %q was not found in the PatchProject response", plan.ProviderID.ValueString()))
		return
	}

	plan.ID = plan.ProviderID
	plan.ProjectID = types.StringValue(projectID)
	r.setComputedAttributes(ctx, projectID, &plan, updatedProviders[createdIndex], &resp.Diagnostics)

	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *SAMLProviderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state SAMLProviderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	projectID := state.ProjectID.ValueString()
	if projectID == "" {
		projectID = r.client.ProjectID()
	}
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
	index := -1

	if cached := r.client.GetCachedProject(projectID); cached != nil {
		providers = extractProvidersFromProject(cached)
		index = r.findProviderIndex(providers, providerID)
	}

	if index < 0 {
		for attempt := 0; attempt < helpers.ReadRetryMaxAttempts; attempt++ {
			project, err := r.client.GetProject(ctx, projectID)
			if err != nil {
				resp.Diagnostics.AddError("Error Reading SAML Provider",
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
					resp.Diagnostics.AddError(
						"Error Reading SAML Provider",
						fmt.Sprintf("read canceled while retrying project %s: %v", projectID, ctx.Err()),
					)
					return
				case <-time.After(time.Duration(1<<attempt) * time.Second):
				}
			}
		}
	}

	if index < 0 {
		resp.State.RemoveResource(ctx)
		return
	}

	provider := providers[index]

	if label, ok := provider["label"].(string); ok && label != "" {
		state.Label = types.StringValue(label)
	} else {
		state.Label = types.StringNull()
	}

	// The default mapper stays null so an unset mapper_url plans no change.
	if mapper, _ := provider["mapper_url"].(string); !state.MapperURL.IsNull() || !isDefaultMapper(mapper) {
		state.MapperURL = readContentURL(ctx, mapper, state.MapperURL)
	}
	metadataXML, _ := provider["raw_idp_metadata_xml"].(string)
	state.RawIDPMetadataXML = readContentURL(ctx, metadataXML, state.RawIDPMetadataXML)

	if orgID, ok := provider["organization_id"].(string); ok && orgID != "" {
		state.OrganizationID = types.StringValue(orgID)
	} else {
		state.OrganizationID = types.StringNull()
	}

	if audience, ok := provider["audience_override_base_url"].(string); ok && audience != "" {
		state.AudienceOverrideBaseURL = types.StringValue(audience)
	} else {
		state.AudienceOverrideBaseURL = types.StringNull()
	}

	if override, ok := provider["proxy_saml_audience_override"].(string); ok && override != "" {
		state.ProxySAMLAudienceOverride = types.StringValue(override)
	} else {
		state.ProxySAMLAudienceOverride = types.StringNull()
	}

	state.IdPInitiatedLoginEnabled = readIdPInitiatedLoginEnabled(provider, state.IdPInitiatedLoginEnabled)

	// The API reports an explicit jackson engine as a missing key.
	priorEngine := state.Engine
	state.Engine = readString(provider, "engine")
	if state.Engine.IsNull() {
		state.Engine = types.StringValue(engineJackson)
	}
	state.Binding = readString(provider, "binding")
	state.SignAuthnRequests = readBool(provider, "sign_authn_requests")
	state.ForceAuthn = readBool(provider, "force_authn")
	state.RequireEncryptedAssertion = readBool(provider, "require_encrypted_assertion")
	state.PolisCompatIgnoreEncryptedNameID = readBool(provider, "polis_compat_ignore_encrypted_name_id")
	state.AllowedNameIDFormats = readStringList(provider, "allowed_name_id_formats", state.AllowedNameIDFormats)
	state.AllowedSignatureAlgorithms = readStringList(provider, "allowed_signature_algorithms", state.AllowedSignatureAlgorithms)
	state.AllowedDigestAlgorithms = readStringList(provider, "allowed_digest_algorithms", state.AllowedDigestAlgorithms)
	state.IDPMetadataURL = readString(provider, "idp_metadata_url")
	state.SPKey = readString(provider, "sp_key")

	state.ID = types.StringValue(providerID)
	state.ProjectID = types.StringValue(projectID)
	// An engine change outside Terraform can move the ACS URL route, so the
	// route is read again instead of kept from state.
	if !state.Engine.Equal(priorEngine) {
		state.PolisRouteKind = types.StringNull()
	}
	r.setComputedAttributes(ctx, projectID, &state, provider, &resp.Diagnostics)

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *SAMLProviderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan SAMLProviderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	projectID := plan.ProjectID.ValueString()
	if projectID == "" {
		projectID = r.client.ProjectID()
	}

	providerConfig := r.buildProviderConfig(&plan)

	mu := projectMutex(projectID)
	mu.Lock()
	defer mu.Unlock()

	providers, err := r.getProviders(ctx, projectID)
	if err != nil {
		resp.Diagnostics.AddError("Error Getting SAML Providers", err.Error())
		return
	}

	index := r.findProviderIndex(providers, plan.ProviderID.ValueString())
	if index < 0 {
		resp.Diagnostics.AddError("SAML Provider Not Found",
			fmt.Sprintf("Provider '%s' not found", plan.ProviderID.ValueString()))
		return
	}

	patches := []ory.JsonPatch{{
		Op:    "replace",
		Path:  fmt.Sprintf("%s/config/providers/%d", samlMethodPath, index),
		Value: providerConfig,
	}}

	result, err := r.client.PatchProject(ctx, projectID, patches)
	if err != nil {
		resp.Diagnostics.AddError("Error Updating SAML Provider", apiErrorDetail(err))
		return
	}

	plan.ID = plan.ProviderID
	plan.ProjectID = types.StringValue(projectID)
	project := result.GetProject()
	updatedProviders := extractProvidersFromProject(&project)
	if i := r.findProviderIndex(updatedProviders, plan.ProviderID.ValueString()); i >= 0 {
		r.setComputedAttributes(ctx, projectID, &plan, updatedProviders[i], &resp.Diagnostics)
	} else if plan.SPEntityID.IsUnknown() {
		// The response always holds the provider; a missing entry leaves the
		// value for the next Read.
		plan.SPEntityID = types.StringNull()
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *SAMLProviderResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state SAMLProviderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	projectID := state.ProjectID.ValueString()
	if projectID == "" {
		projectID = r.client.ProjectID()
	}

	mu := projectMutex(projectID)
	mu.Lock()
	defer mu.Unlock()

	providers, err := r.getProviders(ctx, projectID)
	if err != nil {
		resp.Diagnostics.AddError("Error Getting SAML Providers", err.Error())
		return
	}

	index := r.findProviderIndex(providers, state.ProviderID.ValueString())
	if index < 0 {
		return
	}

	var patches []ory.JsonPatch

	// When removing the last provider, disable the method and clear the providers
	// array so we don't leave an `enabled: true` method with an empty list, which
	// Ory treats as an invalid configuration. The method node exists here, since
	// we just found a provider inside it, so both keys are patched individually
	// and sibling keys under the node survive.
	if len(providers) == 1 {
		patches = append(patches, samlMethodPatches(true, false, []interface{}{})...)
	} else {
		patches = append(patches, ory.JsonPatch{
			Op:   "remove",
			Path: fmt.Sprintf("%s/config/providers/%d", samlMethodPath, index),
		})
	}

	_, err = r.client.PatchProject(ctx, projectID, patches)
	if err != nil {
		resp.Diagnostics.AddError("Error Deleting SAML Provider", apiErrorDetail(err))
		return
	}
}

func (r *SAMLProviderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("provider_id"), req.ID)...)
}
