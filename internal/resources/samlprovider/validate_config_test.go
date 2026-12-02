package samlprovider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func tfStringValue(v types.String) tftypes.Value {
	if v.IsNull() {
		return tftypes.NewValue(tftypes.String, nil)
	}
	return tftypes.NewValue(tftypes.String, v.ValueString())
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
		"additional_acs_urls":          tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, nil),
		"polis_route_kind":             tftypes.NewValue(tftypes.String, nil),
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
