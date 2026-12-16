package samlprovider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	ory "github.com/ory/client-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// samlTestProject wraps a selfservice methods map in an *ory.Project.
func samlTestProject(methods map[string]interface{}) *ory.Project {
	return &ory.Project{
		Services: ory.ProjectServices{
			Identity: &ory.ProjectServiceIdentity{
				Config: map[string]interface{}{
					"selfservice": map[string]interface{}{
						"methods": methods,
					},
				},
			},
		},
	}
}

// TestSAMLMethodPatches_ExistingNodeTargetsIndividualKeys is the regression for
// issue #332. When the SAML method node already exists, the patches must target
// its individual keys. A patch whose path is the method node itself replaces the
// whole object per RFC 6902, discarding every sibling key Ory keeps under it.
func TestSAMLMethodPatches_ExistingNodeTargetsIndividualKeys(t *testing.T) {
	patches := samlMethodPatches(true, false, []interface{}{})
	require.Len(t, patches, 2)

	for _, p := range patches {
		assert.NotEqualf(t, samlMethodPath, p.Path,
			"no patch may target the method node itself, it would discard sibling keys")
		assert.Equal(t, "add", p.Op, "an add on an existing member replaces just that member")
	}

	byPath := map[string]interface{}{}
	for _, p := range patches {
		byPath[p.Path] = p.Value
	}
	assert.Equal(t, false, byPath[samlMethodPath+"/enabled"])
	assert.Equal(t, []interface{}{}, byPath[samlMethodPath+"/config/providers"])
}

// TestSAMLMethodPatches_AbsentNodeIsWrittenWholesale verifies the one case where
// writing the whole node is correct: there is nothing under it to lose yet.
func TestSAMLMethodPatches_AbsentNodeIsWrittenWholesale(t *testing.T) {
	provider := map[string]interface{}{"id": "first"}
	patches := samlMethodPatches(false, true, []interface{}{provider})
	require.Len(t, patches, 1)

	assert.Equal(t, "add", patches[0].Op)
	assert.Equal(t, samlMethodPath, patches[0].Path)
	assert.Equal(t, map[string]interface{}{
		"enabled": true,
		"config": map[string]interface{}{
			"providers": []interface{}{provider},
		},
	}, patches[0].Value)
}

// TestSAMLMethodPatches_FirstProviderEnablesMethod covers the create side of the
// same defect: a project whose SAML method node exists with an empty providers
// array, which is the default state, must not have that node overwritten when the
// first provider is added.
func TestSAMLMethodPatches_FirstProviderEnablesMethod(t *testing.T) {
	provider := map[string]interface{}{"id": "first"}
	patches := samlMethodPatches(true, true, []interface{}{provider})
	require.Len(t, patches, 2)

	byPath := map[string]interface{}{}
	for _, p := range patches {
		require.NotEqual(t, samlMethodPath, p.Path)
		byPath[p.Path] = p.Value
	}
	assert.Equal(t, true, byPath[samlMethodPath+"/enabled"])
	assert.Equal(t, []interface{}{provider}, byPath[samlMethodPath+"/config/providers"])
}

// TestExtractSAMLConfigFromProject_DistinguishesAbsentFromEmpty verifies the
// signal Create branches on. An absent method node and a node holding an empty
// providers array both yield no providers, but only the first may be written
// wholesale, so the config map must be nil in one case and non-nil in the other.
func TestExtractSAMLConfigFromProject_DistinguishesAbsentFromEmpty(t *testing.T) {
	absent := samlTestProject(map[string]interface{}{})
	assert.Nil(t, extractSAMLConfigFromProject(absent), "an absent saml node must read as nil")
	assert.Empty(t, extractProvidersFromProject(absent))

	// The default shape on a real project: the node exists, providers is empty.
	empty := samlTestProject(map[string]interface{}{
		"saml": map[string]interface{}{
			"enabled": false,
			"config":  map[string]interface{}{"providers": []interface{}{}},
		},
	})
	assert.NotNil(t, extractSAMLConfigFromProject(empty), "an existing saml node must not read as nil")
	assert.Empty(t, extractProvidersFromProject(empty))
}

// TestProvidersFromSAMLConfig covers the shapes the API can return.
func TestProvidersFromSAMLConfig(t *testing.T) {
	assert.Empty(t, providersFromSAMLConfig(nil))
	assert.Empty(t, providersFromSAMLConfig(map[string]interface{}{}))

	providers := providersFromSAMLConfig(map[string]interface{}{
		"providers": []interface{}{
			map[string]interface{}{"id": "one"},
			"not-an-object",
			map[string]interface{}{"id": "two"},
		},
	})
	require.Len(t, providers, 2, "non-object entries are skipped")
	assert.Equal(t, "one", providers[0]["id"])
	assert.Equal(t, "two", providers[1]["id"])
}

// TestCopySAMLConfig verifies the cached config is not shared with callers.
func TestCopySAMLConfig(t *testing.T) {
	original := map[string]interface{}{
		"providers": []interface{}{map[string]interface{}{"id": "one"}},
	}
	cp := copySAMLConfig(original)
	require.NotNil(t, cp)

	providers, _ := cp["providers"].([]interface{})
	require.Len(t, providers, 1)
	entry, _ := providers[0].(map[string]interface{})
	entry["id"] = "mutated"

	assert.Equal(t, "one",
		original["providers"].([]interface{})[0].(map[string]interface{})["id"],
		"mutating the copy must not reach the original")
}

// TestBuildProviderConfig_IdPInitiatedLoginEnabled checks that the flag is
// sent exactly when it is configured, in either value, and omitted otherwise.
func TestBuildProviderConfig_IdPInitiatedLoginEnabled(t *testing.T) {
	r := &SAMLProviderResource{}
	base := func() *SAMLProviderResourceModel {
		return &SAMLProviderResourceModel{
			ProviderID:        types.StringValue("corp"),
			RawIDPMetadataXML: types.StringValue("https://idp.example.com/metadata"),
		}
	}

	plan := base()
	_, present := r.buildProviderConfig(plan)["idp_initiated_login_enabled"]
	assert.False(t, present, "an unset flag must not be sent")

	plan = base()
	plan.IdPInitiatedLoginEnabled = types.BoolValue(true)
	assert.Equal(t, true, r.buildProviderConfig(plan)["idp_initiated_login_enabled"])

	plan = base()
	plan.IdPInitiatedLoginEnabled = types.BoolValue(false)
	assert.Equal(t, false, r.buildProviderConfig(plan)["idp_initiated_login_enabled"])
}

// TestReadIdPInitiatedLoginEnabled covers the API contract for the flag: the
// key is present only while it is true, so a missing key means false for a
// configured false, null for an unconfigured flag, and drift for a prior true.
func TestReadIdPInitiatedLoginEnabled(t *testing.T) {
	withKey := map[string]interface{}{"idp_initiated_login_enabled": true}
	withoutKey := map[string]interface{}{"id": "corp"}

	assert.Equal(t, types.BoolValue(true), readIdPInitiatedLoginEnabled(withKey, types.BoolNull()))
	assert.Equal(t, types.BoolValue(false), readIdPInitiatedLoginEnabled(withoutKey, types.BoolValue(false)))
	assert.Equal(t, types.BoolNull(), readIdPInitiatedLoginEnabled(withoutKey, types.BoolNull()))
	assert.Equal(t, types.BoolNull(), readIdPInitiatedLoginEnabled(withoutKey, types.BoolUnknown()))
	assert.Equal(t, types.BoolNull(), readIdPInitiatedLoginEnabled(withoutKey, types.BoolValue(true)), "a prior true with a missing key is drift")
}

// The API prunes an empty list, such as additional_acs_urls, so a missing key
// must keep a configured empty list and read as null otherwise.
func TestReadStringList(t *testing.T) {
	empty := types.ListValueMust(types.StringType, nil)
	stored := map[string]interface{}{"additional_acs_urls": []interface{}{"https://a.example.com/acs", "https://b.example.com/acs"}}

	got := readStringList(stored, "additional_acs_urls", types.ListNull(types.StringType))
	require.Len(t, got.Elements(), 2)
	assert.Equal(t, types.StringValue("https://b.example.com/acs"), got.Elements()[1])

	assert.True(t, readStringList(map[string]interface{}{}, "additional_acs_urls", empty).Equal(empty), "empty list kept")
	assert.True(t, readStringList(map[string]interface{}{}, "additional_acs_urls", types.ListNull(types.StringType)).IsNull(), "absent reads as null")
	assert.True(t, readStringList(map[string]interface{}{}, "additional_acs_urls", types.ListUnknown(types.StringType)).IsNull(), "unknown resolves to null")
}

// TestBuildProviderConfig_NativeEngine checks that the engine settings are sent
// exactly when they are configured. Ory resets every setting a save leaves
// out, so an unset attribute must not be sent, and a native provider with
// idp_metadata_url must not send an empty raw_idp_metadata_xml.
func TestBuildProviderConfig_NativeEngine(t *testing.T) {
	r := &SAMLProviderResource{}
	list := func(values ...string) types.List {
		elems := make([]attr.Value, 0, len(values))
		for _, v := range values {
			elems = append(elems, types.StringValue(v))
		}
		return types.ListValueMust(types.StringType, elems)
	}

	config := r.buildProviderConfig(&SAMLProviderResourceModel{
		ProviderID:                       types.StringValue("corp-native"),
		RawIDPMetadataXML:                types.StringNull(),
		IDPMetadataURL:                   types.StringValue("https://idp.example.com/saml/metadata"),
		Engine:                           types.StringValue("native"),
		Binding:                          types.StringValue("http-post"),
		SignAuthnRequests:                types.BoolValue(true),
		ForceAuthn:                       types.BoolValue(false),
		RequireEncryptedAssertion:        types.BoolValue(true),
		PolisCompatIgnoreEncryptedNameID: types.BoolValue(true),
		AllowedNameIDFormats:             list("urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"),
		AllowedSignatureAlgorithms:       list(),
		AllowedDigestAlgorithms:          types.ListNull(types.StringType),
		SPKey:                            types.StringValue("builtin:polis_compat"),
	})

	assert.NotContains(t, config, "raw_idp_metadata_xml")
	assert.Equal(t, "https://idp.example.com/saml/metadata", config["idp_metadata_url"])
	assert.Equal(t, "native", config["engine"])
	assert.Equal(t, "http-post", config["binding"])
	assert.Equal(t, true, config["sign_authn_requests"])
	assert.Equal(t, false, config["force_authn"], "an explicit false is sent")
	assert.Equal(t, true, config["require_encrypted_assertion"])
	assert.Equal(t, true, config["polis_compat_ignore_encrypted_name_id"])
	assert.Equal(t, []string{"urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"}, config["allowed_name_id_formats"])
	assert.Equal(t, []string{}, config["allowed_signature_algorithms"], "an empty list clears the stored list")
	assert.NotContains(t, config, "allowed_digest_algorithms")
	assert.Equal(t, "builtin:polis_compat", config["sp_key"])

	jackson := r.buildProviderConfig(&SAMLProviderResourceModel{
		ProviderID:        types.StringValue("corp-jackson"),
		RawIDPMetadataXML: types.StringValue("base64://abc"),
		Engine:            types.StringValue("jackson"),
	})
	assert.Equal(t, "base64://abc", jackson["raw_idp_metadata_xml"])
	assert.Equal(t, "jackson", jackson["engine"])
	for _, key := range []string{"binding", "sign_authn_requests", "force_authn", "require_encrypted_assertion",
		"polis_compat_ignore_encrypted_name_id", "allowed_name_id_formats", "allowed_signature_algorithms",
		"allowed_digest_algorithms", "idp_metadata_url", "sp_key"} {
		assert.NotContains(t, jackson, key)
	}
}
