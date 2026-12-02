package socialprovider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
)

// buildTestConfig creates a ValidateConfigRequest from a SocialProviderResourceModel.
func buildTestConfig(t *testing.T, model SocialProviderResourceModel) resource.ValidateConfigRequest {
	t.Helper()

	r := &SocialProviderResource{}
	ctx := context.Background()

	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)

	vals := map[string]tftypes.Value{
		"id":                            tftypes.NewValue(tftypes.String, nil),
		"project_id":                    tftypes.NewValue(tftypes.String, nil),
		"provider_id":                   tftypes.NewValue(tftypes.String, model.ProviderID.ValueString()),
		"provider_type":                 tfStringValue(model.ProviderType),
		"client_id":                     tfStringValue(model.ClientID),
		"client_id_wo":                  tfStringValue(model.ClientIDWO),
		"client_id_wo_version":          tfStringValue(model.ClientIDWOVersion),
		"client_secret":                 tfStringValue(model.ClientSecret),
		"client_secret_wo":              tfStringValue(model.ClientSecretWO),
		"client_secret_wo_version":      tfStringValue(model.ClientSecretWOVersion),
		"issuer_url":                    tftypes.NewValue(tftypes.String, nil),
		"scope":                         tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, nil),
		"mapper_url":                    tftypes.NewValue(tftypes.String, nil),
		"auth_url":                      tftypes.NewValue(tftypes.String, nil),
		"token_url":                     tftypes.NewValue(tftypes.String, nil),
		"tenant":                        tftypes.NewValue(tftypes.String, nil),
		"apple_team_id":                 tfStringValue(model.AppleTeamID),
		"apple_private_key_id":          tfStringValue(model.ApplePrivateKeyID),
		"apple_private_key":             tfStringValue(model.ApplePrivateKey),
		"apple_private_key_wo":          tfStringValue(model.ApplePrivateKeyWO),
		"apple_private_key_wo_version":  tfStringValue(model.ApplePrivateKeyWOVersion),
		"auto_link":                     tfBoolValue(model.AutoLink),
		"label":                         tfStringValue(model.Label),
		"organization_id":               tfStringValue(model.OrganizationID),
		"account_linking_mode":          tfStringValue(model.AccountLinkingMode),
		"additional_id_token_audiences": tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, nil),
		"aal2_acr_values":               tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, nil),
		"aal2_amr_values":               tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, nil),
		"pkce":                          tfStringValue(model.Pkce),
		"fedcm_config_url":              tfStringValue(model.FedcmConfigURL),
		"net_id_token_origin_header":    tfStringValue(model.NetIDTokenOriginHeader),
		"update_identity_on_login":      tfStringValue(model.UpdateIdentityOnLogin),
		"update_tokens_on_login":        tfStringValue(model.UpdateTokensOnLogin),
		"front_channel_logout":          tfBoolValue(model.FrontChannelLogout),
		"subject_source":                tfStringValue(model.SubjectSource),
		"claims_source":                 tfStringValue(model.ClaimsSource),
		"requested_claims":              tfStringValue(model.RequestedClaims),
	}

	objType := tftypes.Object{
		AttributeTypes: map[string]tftypes.Type{
			"id":                            tftypes.String,
			"project_id":                    tftypes.String,
			"provider_id":                   tftypes.String,
			"provider_type":                 tftypes.String,
			"client_id":                     tftypes.String,
			"client_id_wo":                  tftypes.String,
			"client_id_wo_version":          tftypes.String,
			"client_secret":                 tftypes.String,
			"client_secret_wo":              tftypes.String,
			"client_secret_wo_version":      tftypes.String,
			"issuer_url":                    tftypes.String,
			"scope":                         tftypes.List{ElementType: tftypes.String},
			"mapper_url":                    tftypes.String,
			"auth_url":                      tftypes.String,
			"token_url":                     tftypes.String,
			"tenant":                        tftypes.String,
			"apple_team_id":                 tftypes.String,
			"apple_private_key_id":          tftypes.String,
			"apple_private_key":             tftypes.String,
			"apple_private_key_wo":          tftypes.String,
			"apple_private_key_wo_version":  tftypes.String,
			"auto_link":                     tftypes.Bool,
			"label":                         tftypes.String,
			"organization_id":               tftypes.String,
			"account_linking_mode":          tftypes.String,
			"additional_id_token_audiences": tftypes.List{ElementType: tftypes.String},
			"aal2_acr_values":               tftypes.List{ElementType: tftypes.String},
			"aal2_amr_values":               tftypes.List{ElementType: tftypes.String},
			"pkce":                          tftypes.String,
			"fedcm_config_url":              tftypes.String,
			"net_id_token_origin_header":    tftypes.String,
			"update_identity_on_login":      tftypes.String,
			"update_tokens_on_login":        tftypes.String,
			"front_channel_logout":          tftypes.Bool,
			"subject_source":                tftypes.String,
			"claims_source":                 tftypes.String,
			"requested_claims":              tftypes.String,
		},
	}

	rawConfig := tftypes.NewValue(objType, vals)
	config := tfsdk.Config{
		Schema: schemaResp.Schema,
		Raw:    rawConfig,
	}

	return resource.ValidateConfigRequest{Config: config}
}

// tfBoolValue converts a types.Bool to a tftypes.Value, preserving null/unknown state.
func tfBoolValue(v types.Bool) tftypes.Value {
	if v.IsNull() {
		return tftypes.NewValue(tftypes.Bool, nil)
	}
	if v.IsUnknown() {
		return tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue)
	}
	return tftypes.NewValue(tftypes.Bool, v.ValueBool())
}

// tfStringValue converts a types.String to a tftypes.Value, preserving null/unknown state.
func tfStringValue(v types.String) tftypes.Value {
	if v.IsNull() {
		return tftypes.NewValue(tftypes.String, nil)
	}
	if v.IsUnknown() {
		return tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	}
	return tftypes.NewValue(tftypes.String, v.ValueString())
}

func TestValidateConfig_UnknownClientSecret_SkipsValidation(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:   types.StringValue("google"),
		ProviderType: types.StringValue("generic"),
		ClientID:     types.StringValue("my-client-id"),
		ClientSecret: types.StringUnknown(), // data source value — unknown at plan time
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "expected no errors for unknown client_secret: %v", resp.Diagnostics.Errors())
}

func TestValidateConfig_UnknownAppleFields_SkipsValidation(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:        types.StringValue("apple"),
		ProviderType:      types.StringValue("apple"),
		ClientID:          types.StringValue("com.example.app"),
		AppleTeamID:       types.StringUnknown(), // unknown from data source
		ApplePrivateKeyID: types.StringUnknown(),
		ApplePrivateKey:   types.StringUnknown(),
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "expected no errors for unknown apple fields: %v", resp.Diagnostics.Errors())
}

func TestValidateConfig_KnownClientSecret_Passes(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:   types.StringValue("google"),
		ProviderType: types.StringValue("generic"),
		ClientID:     types.StringValue("my-client-id"),
		ClientSecret: types.StringValue("my-secret"),
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "expected no errors for known client_secret: %v", resp.Diagnostics.Errors())
}

func TestValidateConfig_MissingClientSecret_Fails(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:   types.StringValue("google"),
		ProviderType: types.StringValue("generic"),
		ClientID:     types.StringValue("my-client-id"),
		// ClientSecret not set (null) — should fail
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.True(t, resp.Diagnostics.HasError(), "expected error for missing client_secret")
}

func TestValidateConfig_EmptyClientSecret_Fails(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:   types.StringValue("google"),
		ProviderType: types.StringValue("generic"),
		ClientID:     types.StringValue("my-client-id"),
		ClientSecret: types.StringValue(""), // empty string — should fail
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.True(t, resp.Diagnostics.HasError(), "expected error for empty client_secret")
}

func TestValidateConfig_EmptyFedcmConfigURL_Fails(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:     types.StringValue("google"),
		ProviderType:   types.StringValue("generic"),
		ClientID:       types.StringValue("my-client-id"),
		ClientSecret:   types.StringValue("my-secret"),
		FedcmConfigURL: types.StringValue(""), // empty string — should fail
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.True(t, resp.Diagnostics.HasError(), "expected error for empty fedcm_config_url")
}

func TestValidateConfig_EmptyNetIDTokenOriginHeader_Fails(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:             types.StringValue("netid"),
		ProviderType:           types.StringValue("netid"),
		ClientID:               types.StringValue("my-client-id"),
		ClientSecret:           types.StringValue("my-secret"),
		NetIDTokenOriginHeader: types.StringValue(""), // empty string must fail
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.True(t, resp.Diagnostics.HasError(), "expected error for empty net_id_token_origin_header")
}

func TestValidateConfig_NetIDTokenOriginHeader_Passes(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:             types.StringValue("netid"),
		ProviderType:           types.StringValue("netid"),
		ClientID:               types.StringValue("my-client-id"),
		ClientSecret:           types.StringValue("my-secret"),
		NetIDTokenOriginHeader: types.StringValue("https://www.example.com"),
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "expected no errors for a valid net_id_token_origin_header: %v", resp.Diagnostics.Errors())
}

// An empty organization_id would be sent as "" and rejected by the API with
// HTTP 400, so reject it during validation instead.
func TestValidateConfig_EmptyOrganizationID_Fails(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:     types.StringValue("acme-sso"),
		ProviderType:   types.StringValue("generic"),
		ClientID:       types.StringValue("my-client-id"),
		ClientSecret:   types.StringValue("my-secret"),
		OrganizationID: types.StringValue(""), // empty string must fail
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.True(t, resp.Diagnostics.HasError(), "expected error for empty organization_id")
}

func TestValidateConfig_OrganizationID_Passes(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:     types.StringValue("acme-sso"),
		ProviderType:   types.StringValue("generic"),
		ClientID:       types.StringValue("my-client-id"),
		ClientSecret:   types.StringValue("my-secret"),
		OrganizationID: types.StringValue("64f12157-10fa-4a9b-899d-997cbc99fce3"),
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "expected no errors for a valid organization_id: %v", resp.Diagnostics.Errors())
}

func TestValidateConfig_WriteOnlyClientSecret_Passes(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	// A non-Apple provider with only the write-only client_secret_wo set must
	// satisfy the "client_secret is required" rule.
	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:     types.StringValue("google"),
		ProviderType:   types.StringValue("generic"),
		ClientID:       types.StringValue("my-client-id"),
		ClientSecretWO: types.StringValue("my-wo-secret"),
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "expected no errors for write-only client_secret_wo: %v", resp.Diagnostics.Errors())
}

func TestValidateConfig_WriteOnlyClientID_Passes(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	// client_id supplied only via the write-only client_id_wo satisfies the
	// "client_id is required" rule.
	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:   types.StringValue("google"),
		ProviderType: types.StringValue("generic"),
		ClientIDWO:   types.StringValue("my-wo-client-id"),
		ClientSecret: types.StringValue("my-secret"),
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "expected no errors for write-only client_id_wo: %v", resp.Diagnostics.Errors())
}

func TestValidateConfig_UnknownClientID_SkipsValidation(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	// client_id sourced from an unknown value (e.g. an ephemeral resource) must
	// not be rejected as an empty string at plan time.
	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:   types.StringValue("google"),
		ProviderType: types.StringValue("generic"),
		ClientID:     types.StringUnknown(),
		ClientSecret: types.StringValue("my-secret"),
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "expected no errors for unknown client_id: %v", resp.Diagnostics.Errors())
}

func TestValidateConfig_MissingClientID_Fails(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	// Neither client_id nor client_id_wo set — should fail.
	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:   types.StringValue("google"),
		ProviderType: types.StringValue("generic"),
		ClientSecret: types.StringValue("my-secret"),
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.True(t, resp.Diagnostics.HasError(), "expected error when neither client_id nor client_id_wo is set")
}

func TestValidateConfig_EmptyWriteOnlyClientSecret_Fails(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:     types.StringValue("google"),
		ProviderType:   types.StringValue("generic"),
		ClientID:       types.StringValue("my-client-id"),
		ClientSecretWO: types.StringValue(""), // empty string — should fail
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.True(t, resp.Diagnostics.HasError(), "expected error for empty client_secret_wo")
}

func TestValidateConfig_UnknownWriteOnlyClientSecret_SkipsValidation(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	// An ephemeral resource may produce an unknown value at plan time.
	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:     types.StringValue("google"),
		ProviderType:   types.StringValue("generic"),
		ClientID:       types.StringValue("my-client-id"),
		ClientSecretWO: types.StringUnknown(),
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "expected no errors for unknown client_secret_wo: %v", resp.Diagnostics.Errors())
}

func TestValidateConfig_AppleWithWriteOnlyPrivateKey_Passes(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	// Apple provider using the write-only apple_private_key_wo plus the other two
	// Apple fields must satisfy the "all three Apple fields" rule.
	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:        types.StringValue("apple"),
		ProviderType:      types.StringValue("apple"),
		ClientID:          types.StringValue("com.example.app"),
		AppleTeamID:       types.StringValue("KP76DQS54M"),
		ApplePrivateKeyID: types.StringValue("UX56C66723"),
		ApplePrivateKeyWO: types.StringValue("-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----"),
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "expected no errors for Apple with apple_private_key_wo: %v", resp.Diagnostics.Errors())
}

func TestValidateConfig_UnknownProviderType_SkipsValidation(t *testing.T) {
	r := &SocialProviderResource{}
	ctx := context.Background()

	req := buildTestConfig(t, SocialProviderResourceModel{
		ProviderID:   types.StringValue("google"),
		ProviderType: types.StringUnknown(), // unknown provider_type
		ClientID:     types.StringValue("my-client-id"),
		ClientSecret: types.StringValue("my-secret"),
	})
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(ctx, req, &resp)

	assert.False(t, resp.Diagnostics.HasError(), "expected no errors for unknown provider_type: %v", resp.Diagnostics.Errors())
}

// The API accepts a string or an array for requested_claims with HTTP 200 and
// drops it, so anything but a JSON object must fail validation.
// Regression test for https://github.com/ory/terraform-provider-ory/issues/430
func TestValidateConfig_RequestedClaims(t *testing.T) {
	tests := map[string]struct {
		value   types.String
		wantErr bool
	}{
		"object":       {value: types.StringValue(`{"id_token":{"email":null}}`)},
		"empty object": {value: types.StringValue(`{}`)},
		"unknown":      {value: types.StringUnknown()},
		"array":        {value: types.StringValue(`[]`), wantErr: true},
		"string":       {value: types.StringValue(`"x"`), wantErr: true},
		"json null":    {value: types.StringValue(`null`), wantErr: true},
		"invalid json": {value: types.StringValue(`{"id_token":`), wantErr: true},
	}
	r := &SocialProviderResource{}
	ctx := context.Background()
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			req := buildTestConfig(t, SocialProviderResourceModel{
				ProviderID:      types.StringValue("generic"),
				ProviderType:    types.StringValue("generic"),
				ClientID:        types.StringValue("my-client-id"),
				ClientSecret:    types.StringValue("my-secret"),
				RequestedClaims: tt.value,
			})
			var resp resource.ValidateConfigResponse
			r.ValidateConfig(ctx, req, &resp)

			assert.Equal(t, tt.wantErr, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		})
	}
}
