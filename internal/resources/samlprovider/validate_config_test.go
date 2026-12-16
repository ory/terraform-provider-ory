package samlprovider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func tfStringValue(v types.String) tftypes.Value {
	switch {
	case v.IsNull():
		return tftypes.NewValue(tftypes.String, nil)
	case v.IsUnknown():
		return tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	}
	return tftypes.NewValue(tftypes.String, v.ValueString())
}

func tfListValue(v types.List) tftypes.Value {
	typ := tftypes.List{ElementType: tftypes.String}
	if v.IsNull() {
		return tftypes.NewValue(typ, nil)
	}
	elems := make([]tftypes.Value, 0, len(v.Elements()))
	for _, e := range v.Elements() {
		elems = append(elems, tftypes.NewValue(tftypes.String, e.(types.String).ValueString()))
	}
	return tftypes.NewValue(typ, elems)
}

func tfBoolValue(v types.Bool) tftypes.Value {
	if v.IsNull() {
		return tftypes.NewValue(tftypes.Bool, nil)
	}
	return tftypes.NewValue(tftypes.Bool, v.ValueBool())
}

func buildTestConfig(t *testing.T, model SAMLProviderResourceModel) resource.ValidateConfigRequest {
	t.Helper()

	r := &SAMLProviderResource{}
	ctx := context.Background()

	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)

	vals := map[string]tftypes.Value{
		"id":                           tftypes.NewValue(tftypes.String, nil),
		"project_id":                   tftypes.NewValue(tftypes.String, nil),
		"provider_id":                  tfStringValue(model.ProviderID),
		"label":                        tfStringValue(model.Label),
		"mapper_url":                   tfStringValue(model.MapperURL),
		"raw_idp_metadata_xml":         tfStringValue(model.RawIDPMetadataXML),
		"organization_id":              tfStringValue(model.OrganizationID),
		"audience_override_base_url":   tfStringValue(model.AudienceOverrideBaseURL),
		"proxy_saml_audience_override": tfStringValue(model.ProxySAMLAudienceOverride),
		"idp_initiated_login_enabled":  tfBoolValue(model.IdPInitiatedLoginEnabled),
		"sp_entity_id":                 tftypes.NewValue(tftypes.String, nil),
		"additional_acs_urls":          tfListValue(model.AdditionalACSURLs),
		"polis_route_kind":             tftypes.NewValue(tftypes.String, nil),

		"engine":                                tfStringValue(model.Engine),
		"binding":                               tfStringValue(model.Binding),
		"sign_authn_requests":                   tfBoolValue(model.SignAuthnRequests),
		"force_authn":                           tfBoolValue(model.ForceAuthn),
		"require_encrypted_assertion":           tfBoolValue(model.RequireEncryptedAssertion),
		"polis_compat_ignore_encrypted_name_id": tfBoolValue(model.PolisCompatIgnoreEncryptedNameID),
		"allowed_name_id_formats":               tfListValue(model.AllowedNameIDFormats),
		"allowed_signature_algorithms":          tfListValue(model.AllowedSignatureAlgorithms),
		"allowed_digest_algorithms":             tfListValue(model.AllowedDigestAlgorithms),
		"idp_metadata_url":                      tfStringValue(model.IDPMetadataURL),
		"sp_key":                                tfStringValue(model.SPKey),
	}

	objType := tftypes.Object{
		AttributeTypes: map[string]tftypes.Type{
			"id":                           tftypes.String,
			"project_id":                   tftypes.String,
			"provider_id":                  tftypes.String,
			"label":                        tftypes.String,
			"mapper_url":                   tftypes.String,
			"raw_idp_metadata_xml":         tftypes.String,
			"organization_id":              tftypes.String,
			"audience_override_base_url":   tftypes.String,
			"proxy_saml_audience_override": tftypes.String,
			"idp_initiated_login_enabled":  tftypes.Bool,
			"sp_entity_id":                 tftypes.String,
			"additional_acs_urls":          tftypes.List{ElementType: tftypes.String},
			"polis_route_kind":             tftypes.String,

			"engine":                                tftypes.String,
			"binding":                               tftypes.String,
			"sign_authn_requests":                   tftypes.Bool,
			"force_authn":                           tftypes.Bool,
			"require_encrypted_assertion":           tftypes.Bool,
			"polis_compat_ignore_encrypted_name_id": tftypes.Bool,
			"allowed_name_id_formats":               tftypes.List{ElementType: tftypes.String},
			"allowed_signature_algorithms":          tftypes.List{ElementType: tftypes.String},
			"allowed_digest_algorithms":             tftypes.List{ElementType: tftypes.String},
			"idp_metadata_url":                      tftypes.String,
			"sp_key":                                tftypes.String,
		},
	}

	return resource.ValidateConfigRequest{
		Config: tfsdk.Config{
			Raw:    tftypes.NewValue(objType, vals),
			Schema: schemaResp.Schema,
		},
	}
}

func TestValidateConfig_EmptyProviderID(t *testing.T) {
	model := SAMLProviderResourceModel{
		ProviderID:        types.StringValue(""),
		RawIDPMetadataXML: types.StringValue("base64://abc"),
	}
	req := buildTestConfig(t, model)

	r := &SAMLProviderResource{}
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(context.Background(), req, &resp)

	require.True(t, resp.Diagnostics.HasError(), "expected validation error for empty provider_id")
}

func TestValidateConfig_EmptyMetadata(t *testing.T) {
	model := SAMLProviderResourceModel{
		ProviderID:        types.StringValue("saml"),
		RawIDPMetadataXML: types.StringValue(""),
	}
	req := buildTestConfig(t, model)

	r := &SAMLProviderResource{}
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(context.Background(), req, &resp)

	require.True(t, resp.Diagnostics.HasError(), "expected validation error for empty raw_idp_metadata_xml")
}

func TestValidateConfig_Valid(t *testing.T) {
	model := SAMLProviderResourceModel{
		ProviderID:        types.StringValue("saml"),
		RawIDPMetadataXML: types.StringValue("base64://abc"),
	}
	req := buildTestConfig(t, model)

	r := &SAMLProviderResource{}
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(context.Background(), req, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "unexpected validation error: %v", resp.Diagnostics)
}

func TestValidateConfig_EmptyOptionalFields(t *testing.T) {
	cases := map[string]SAMLProviderResourceModel{
		"label": {
			ProviderID:        types.StringValue("saml"),
			RawIDPMetadataXML: types.StringValue("base64://abc"),
			Label:             types.StringValue(""),
		},
		"organization_id": {
			ProviderID:        types.StringValue("saml"),
			RawIDPMetadataXML: types.StringValue("base64://abc"),
			OrganizationID:    types.StringValue(""),
		},
		"audience_override_base_url": {
			ProviderID:              types.StringValue("saml"),
			RawIDPMetadataXML:       types.StringValue("base64://abc"),
			AudienceOverrideBaseURL: types.StringValue(""),
		},
		"proxy_saml_audience_override": {
			ProviderID:                types.StringValue("saml"),
			RawIDPMetadataXML:         types.StringValue("base64://abc"),
			ProxySAMLAudienceOverride: types.StringValue(""),
		},
	}
	for name, model := range cases {
		t.Run(name, func(t *testing.T) {
			req := buildTestConfig(t, model)
			r := &SAMLProviderResource{}
			var resp resource.ValidateConfigResponse
			r.ValidateConfig(context.Background(), req, &resp)
			require.True(t, resp.Diagnostics.HasError(), "expected validation error for empty %s", name)
		})
	}
}

// TestValidateConfig_EngineRules covers the engine rules that ValidateConfig
// mirrors from the API. The API accepts native-only settings on the jackson
// engine with HTTP 200 and drops them, so the plan must reject them.
func TestValidateConfig_EngineRules(t *testing.T) {
	xml := types.StringValue("base64://abc")
	metadataURL := types.StringValue("https://idp.example.com/saml/metadata")
	native := types.StringValue("native")
	acsURLs := types.ListValueMust(types.StringType, []attr.Value{types.StringValue("https://proxy.example.com/acs")})

	cases := []struct {
		name    string
		model   SAMLProviderResourceModel
		errPath string
	}{
		{"jackson rejects binding", SAMLProviderResourceModel{RawIDPMetadataXML: xml, Binding: types.StringValue("http-post")}, "binding"},
		{"jackson rejects an explicit false", SAMLProviderResourceModel{RawIDPMetadataXML: xml, PolisCompatIgnoreEncryptedNameID: types.BoolValue(false)}, "polis_compat_ignore_encrypted_name_id"},
		{"jackson rejects an empty list", SAMLProviderResourceModel{RawIDPMetadataXML: xml, AllowedNameIDFormats: types.ListValueMust(types.StringType, nil)}, "allowed_name_id_formats"},
		{"jackson rejects idp_metadata_url", SAMLProviderResourceModel{RawIDPMetadataXML: xml, IDPMetadataURL: metadataURL}, "idp_metadata_url"},
		{"jackson rejects sp_key", SAMLProviderResourceModel{Engine: types.StringValue("jackson"), RawIDPMetadataXML: xml, SPKey: types.StringValue("builtin:polis_compat")}, "sp_key"},
		{"jackson needs raw_idp_metadata_xml", SAMLProviderResourceModel{Engine: types.StringValue("jackson")}, "raw_idp_metadata_xml"},
		{"native needs a metadata source", SAMLProviderResourceModel{Engine: native}, "idp_metadata_url"},
		{"native rejects two metadata sources", SAMLProviderResourceModel{Engine: native, RawIDPMetadataXML: xml, IDPMetadataURL: metadataURL}, "idp_metadata_url"},
		{"native rejects additional_acs_urls", SAMLProviderResourceModel{Engine: native, RawIDPMetadataXML: xml, AdditionalACSURLs: acsURLs}, "additional_acs_urls"},
		{"native accepts its settings", SAMLProviderResourceModel{
			Engine: native, IDPMetadataURL: metadataURL, Binding: types.StringValue("http-redirect"),
			SPKey: types.StringValue("builtin:polis_compat"), PolisCompatIgnoreEncryptedNameID: types.BoolValue(true),
			AdditionalACSURLs: types.ListValueMust(types.StringType, nil),
		}, ""},
		{"jackson accepts metadata XML only", SAMLProviderResourceModel{RawIDPMetadataXML: xml}, ""},
		{"an unknown engine skips the engine rules", SAMLProviderResourceModel{Engine: types.StringUnknown(), Binding: types.StringValue("http-post")}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.model.ProviderID = types.StringValue("corp-saml")
			r := &SAMLProviderResource{}
			var resp resource.ValidateConfigResponse
			r.ValidateConfig(context.Background(), buildTestConfig(t, tc.model), &resp)

			if tc.errPath == "" {
				assert.False(t, resp.Diagnostics.HasError(), "unexpected validation error: %v", resp.Diagnostics)
				return
			}
			require.True(t, resp.Diagnostics.HasError(), "expected a validation error on %s", tc.errPath)
			var paths []string
			for _, d := range resp.Diagnostics.Errors() {
				if withPath, ok := d.(diag.DiagnosticWithPath); ok {
					paths = append(paths, withPath.Path().String())
				}
			}
			assert.Equal(t, []string{tc.errPath}, paths)
		})
	}
}
