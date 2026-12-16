//go:build acceptance

package samlprovider_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	ory "github.com/ory/client-go"
	"github.com/stretchr/testify/require"

	"github.com/ory/terraform-provider-ory/internal/acctest"
)

// buildTestMetadataXML generates a minimal SAML 2.0 IDP metadata XML document
// containing a fresh self-signed signing certificate, encoded as base64://.
// Ory validates the metadata structure on PATCH, so a complete KeyDescriptor
// is required even for tests.
//
// Every call uses a new EntityID. Ory rejects an EntityID that another
// project already registered, and a deleted project keeps its registrations.
// With a fixed EntityID, one provider left behind by a deleted project fails
// every later run in every other project.
func buildTestMetadataXML(t *testing.T) string {
	t.Helper()

	entityID := "https://idp-" + strings.ToLower(rand.Text()) + ".example.com"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err, "failed to generate test signing key")
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "idp.example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err, "failed to create test certificate")
	certB64 := base64.StdEncoding.EncodeToString(certDER)

	metadata := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="%s">
  <IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol" WantAuthnRequestsSigned="false">
    <KeyDescriptor use="signing">
      <KeyInfo xmlns="http://www.w3.org/2000/09/xmldsig#">
        <X509Data>
          <X509Certificate>%s</X509Certificate>
        </X509Data>
      </KeyInfo>
    </KeyDescriptor>
    <NameIDFormat>urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress</NameIDFormat>
    <SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" Location="https://idp.example.com/sso"/>
    <SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="https://idp.example.com/sso"/>
  </IDPSSODescriptor>
</EntityDescriptor>`, entityID, certB64)

	// base64-encode the entire XML so the API accepts it as a `base64://` value.
	return "base64://" + base64.StdEncoding.EncodeToString([]byte(metadata))
}

// testMapperURL is a custom base64:// Jsonnet mapper. It must differ from the
// default mapper, because import reads the default mapper back as unset.
var testMapperURL = "base64://" + base64.StdEncoding.EncodeToString([]byte(`local claims = std.extVar('claims');
{
  identity: {
    traits: {
      email: claims.email,
      name: claims.name,
    },
  },
}`))

func TestAccSAMLProviderResource_basic(t *testing.T) {
	metadata := buildTestMetadataXML(t)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/basic.tf.tmpl", map[string]string{
					"MetadataXML": metadata,
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("ory_saml_provider.test", "id"),
					resource.TestCheckResourceAttr("ory_saml_provider.test", "provider_id", "test-saml"),
					resource.TestCheckResourceAttr("ory_saml_provider.test", "label", "Test SAML"),
				),
			},
			{
				Config: acctest.LoadTestConfig(t, "testdata/updated.tf.tmpl", map[string]string{
					"MetadataXML": metadata,
					"MapperURL":   testMapperURL,
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_saml_provider.test", "label", "Test SAML Updated"),
					resource.TestCheckResourceAttr("ory_saml_provider.test", "mapper_url", testMapperURL),
					resource.TestCheckResourceAttr("ory_saml_provider.test", "audience_override_base_url", "https://audience.example.com"),
					resource.TestCheckResourceAttr("ory_saml_provider.test", "proxy_saml_audience_override", "https://audience-override.example.com"),
				),
			},
			{
				ResourceName:      "ory_saml_provider.test",
				ImportState:       true,
				ImportStateId:     "test-saml",
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccSAMLProviderResource_idpInitiatedLogin toggles idp_initiated_login_enabled
// through create, update, and import. The API keeps the key only while it is
// true, so the false step checks that the provider holds false in state when
// the key is gone, and the final true step lets import verify the round trip.
func TestAccSAMLProviderResource_idpInitiatedLogin(t *testing.T) {
	metadata := buildTestMetadataXML(t)
	data := map[string]string{"MetadataXML": metadata}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/idp_initiated_login.tf.tmpl", data),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_saml_provider.test", "provider_id", "test-saml-idp-initiated"),
					resource.TestCheckResourceAttr("ory_saml_provider.test", "idp_initiated_login_enabled", "true"),
				),
			},
			{
				Config: acctest.LoadTestConfig(t, "testdata/idp_initiated_login_disabled.tf.tmpl", data),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_saml_provider.test", "idp_initiated_login_enabled", "false"),
				),
			},
			{
				Config: acctest.LoadTestConfig(t, "testdata/idp_initiated_login.tf.tmpl", data),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_saml_provider.test", "idp_initiated_login_enabled", "true"),
				),
			},
			{
				ResourceName:      "ory_saml_provider.test",
				ImportState:       true,
				ImportStateId:     "test-saml-idp-initiated",
				ImportStateVerify: true,
			},
		},
	})
}

// readSAMLMethodNode returns the selfservice.methods.saml node from the test
// project, read straight from the API rather than from Terraform state.
func readSAMLMethodNode(t *testing.T) map[string]interface{} {
	t.Helper()

	c, err := acctest.GetOryClient()
	require.NoError(t, err, "could not create client")

	project, err := c.GetProject(context.Background(), acctest.GetTestProject(t).ID)
	require.NoError(t, err, "could not get project")
	require.NotNil(t, project.Services.Identity, "project has no identity service")

	selfservice, _ := project.Services.Identity.Config["selfservice"].(map[string]interface{})
	methods, _ := selfservice["methods"].(map[string]interface{})
	node, _ := methods["saml"].(map[string]interface{})
	return node
}

// samlProviderIDs returns the provider ids stored in the SAML method node.
func samlProviderIDs(node map[string]interface{}) []string {
	config, _ := node["config"].(map[string]interface{})
	providers, _ := config["providers"].([]interface{})
	ids := make([]string, 0, len(providers))
	for _, p := range providers {
		pm, _ := p.(map[string]interface{})
		if id, ok := pm["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// TestAccSAMLProviderResource_deleteKeepsSiblingProviders is the regression test
// for issue #332. Both the first-provider create and the last-provider delete
// used to write the whole selfservice.methods.saml node, which replaces the
// object and discards every key not named in the literal (RFC 6902). The same
// defect on the OIDC node discarded config.base_redirect_uri, see
// TestAccSocialProviderResource_preservesProjectConfigBaseRedirectURI.
//
// Every assertion reads the API directly. Terraform state cannot see a node
// overwrite, because state only records what the provider believes it wrote.
func TestAccSAMLProviderResource_deleteKeepsSiblingProviders(t *testing.T) {
	metadata := buildTestMetadataXML(t)
	configData := map[string]string{"MetadataXML": metadata}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		// After the last provider goes, the method must be left disabled with an
		// empty providers array, and the node must still carry both keys.
		CheckDestroy: func(*terraform.State) error {
			node := readSAMLMethodNode(t)
			if node == nil {
				return fmt.Errorf("the saml method node was removed entirely, it should be left disabled")
			}
			if _, ok := node["enabled"]; !ok {
				return fmt.Errorf("the saml method node lost its enabled key: %v", node)
			}
			if enabled, _ := node["enabled"].(bool); enabled {
				return fmt.Errorf("the saml method is still enabled after the last provider was deleted")
			}
			if _, ok := node["config"]; !ok {
				return fmt.Errorf("the saml method node lost its config key: %v", node)
			}
			if ids := samlProviderIDs(node); len(ids) != 0 {
				return fmt.Errorf("providers remain after destroy: %v", ids)
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Two providers. The first create enables the method.
			{
				Config: acctest.LoadTestConfig(t, "testdata/two_providers.tf.tmpl", configData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_saml_provider.keep", "provider_id", "test-saml-keep"),
					resource.TestCheckResourceAttr("ory_saml_provider.remove", "provider_id", "test-saml-remove"),
					func(*terraform.State) error {
						node := readSAMLMethodNode(t)
						if enabled, _ := node["enabled"].(bool); !enabled {
							return fmt.Errorf("adding the first provider did not enable the saml method: %v", node)
						}
						ids := samlProviderIDs(node)
						if len(ids) != 2 {
							return fmt.Errorf("expected 2 providers server-side, got %v", ids)
						}
						return nil
					},
				),
			},
			// Remove one of the two. The survivor must still be there.
			{
				Config: acctest.LoadTestConfig(t, "testdata/one_provider.tf.tmpl", configData),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_saml_provider.keep", "provider_id", "test-saml-keep"),
					func(*terraform.State) error {
						ids := samlProviderIDs(readSAMLMethodNode(t))
						if len(ids) != 1 || ids[0] != "test-saml-keep" {
							return fmt.Errorf("expected only test-saml-keep server-side, got %v", ids)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestAccSAMLProviderResource_concurrentCreate verifies that multiple SAML
// providers created in a single apply (no depends_on) all persist correctly.
// This is the same read-modify-write race guarded against in social_provider
// (see https://github.com/ory/terraform-provider-ory/issues/165).
func TestAccSAMLProviderResource_concurrentCreate(t *testing.T) {
	metadata := buildTestMetadataXML(t)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.LoadTestConfig(t, "testdata/concurrent_create.tf.tmpl", map[string]string{
					"MetadataXML": metadata,
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ory_saml_provider.concurrent_one", "provider_id", "test-concurrent-saml-one"),
					resource.TestCheckResourceAttr("ory_saml_provider.concurrent_two", "provider_id", "test-concurrent-saml-two"),
					resource.TestCheckResourceAttr("ory_saml_provider.concurrent_three", "provider_id", "test-concurrent-saml-three"),
				),
			},
			{
				Config: acctest.LoadTestConfig(t, "testdata/concurrent_create.tf.tmpl", map[string]string{
					"MetadataXML": metadata,
				}),
				PlanOnly: true,
			},
		},
	})
}

// TestAccSAMLProviderResource_spEntityID covers sp_entity_id and the computed
// polis_route_kind. Ory fills the SP entity ID with the project default on the
// first save, keeps a configured value when the configuration drops it, and
// rejects additional_acs_urls on a provider on the shared ACS URL route. The
// acceptance project does not enable per-provider ACS URLs, so its providers
// are on the shared route. Every apply step also proves that a refresh and a
// new plan show no diff.
func TestAccSAMLProviderResource_spEntityID(t *testing.T) {
	const name = "ory_saml_provider.test"
	metadata := buildTestMetadataXML(t)
	config := func(spEntityID, additionalACSURLs string) string {
		return acctest.LoadTestConfig(t, "testdata/sp_entity_id.tf.tmpl", map[string]string{
			"MetadataXML": metadata, "SPEntityID": spEntityID, "AdditionalACSURLs": additionalACSURLs,
		})
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config("", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(name, "sp_entity_id", regexp.MustCompile(`^https://.+/self-service/methods/saml`)),
					resource.TestCheckResourceAttr(name, "polis_route_kind", "shared"),
					resource.TestCheckNoResourceAttr(name, "additional_acs_urls.#"),
				),
			},
			{
				Config: config("urn:tf:acc:sp-entity", ""),
				Check:  resource.TestCheckResourceAttr(name, "sp_entity_id", "urn:tf:acc:sp-entity"),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateId:     "test-saml-sp-entity",
				ImportStateVerify: true,
			},
			{
				Config:      config("urn:tf:acc:sp-entity", `["https://proxy.example.com/acs"]`),
				ExpectError: regexp.MustCompile(`only\s+apply\s+to\s+a\s+provider\s+with\s+its\s+own\s+ACS\s+URL\s+route`),
			},
			{
				Config: config("", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "sp_entity_id", "urn:tf:acc:sp-entity"),
					resource.TestCheckResourceAttr(name, "polis_route_kind", "shared"),
				),
			},
		},
	})
}

// TestAccSAMLProviderResource_additionalACSURLs covers additional_acs_urls on a
// provider on its own ACS URL route. That needs the per-provider ACS URL
// setting when Ory creates the provider's SAML connection, so the test enables
// it on a fresh project instead of changing the shared acceptance project. It
// sets two URLs, replaces them with one, sees the plan reject 11 URLs, and
// removes them with an empty list. Every apply step also proves that a refresh and
// a new plan show no diff.
func TestAccSAMLProviderResource_additionalACSURLs(t *testing.T) {
	acctest.RequireProjectTests(t)

	const name = "ory_saml_provider.test"
	metadata := buildTestMetadataXML(t)
	projectName := fmt.Sprintf("tf-acc-saml-acs-%d", time.Now().UnixNano())
	var projectID string
	config := func(additionalACSURLs string) string {
		return acctest.LoadTestConfig(t, "testdata/additional_acs_urls_fresh_project.tf.tmpl", map[string]string{
			"Name": projectName, "MetadataXML": metadata, "AdditionalACSURLs": additionalACSURLs,
		})
	}
	elevenURLs := make([]string, 11)
	for i := range elevenURLs {
		elevenURLs[i] = fmt.Sprintf(`"https://proxy%d.example.com/acs"`, i)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config(""),
				Check: func(s *terraform.State) error {
					rs, ok := s.RootModule().Resources["ory_project.saml"]
					if !ok || rs.Primary.ID == "" {
						return fmt.Errorf("ory_project.saml has no id")
					}
					projectID = rs.Primary.ID
					return nil
				},
			},
			{
				PreConfig: func() {
					c, err := acctest.GetOryClient()
					require.NoError(t, err)
					require.NoError(t, c.PatchProjectRevision(context.Background(), projectID, []ory.JsonPatch{{
						Op: "replace", Path: "/feature_flags/polis.per_provider_acs_url", Value: true,
					}}))
				},
				Config: config(`["https://proxy.example.com/acs", "https://proxy2.example.com/saml/acs"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "polis_route_kind", "own"),
					resource.TestCheckResourceAttr(name, "additional_acs_urls.#", "2"),
					resource.TestCheckResourceAttr(name, "additional_acs_urls.1", "https://proxy2.example.com/saml/acs"),
				),
			},
			{
				Config: config(`["https://proxy.example.com/acs"]`),
				Check:  resource.TestCheckResourceAttr(name, "additional_acs_urls.#", "1"),
			},
			{
				Config:      config("[" + strings.Join(elevenURLs, ", ") + "]"),
				ExpectError: regexp.MustCompile(`must\s+contain\s+at\s+most\s+10\s+elements`),
			},
			// The last step must be a valid configuration, because the
			// post-test destroy runs with it.
			{
				Config: config(`[]`),
				Check:  resource.TestCheckResourceAttr(name, "additional_acs_urls.#", "0"),
			},
		},
	})
}

// TestAccSAMLProviderResource_nativeEngine covers the native engine settings.
// A native provider needs the project's preview_enable_native_saml_engine
// flag, so the test runs on a fresh project instead of the shared acceptance
// project. It creates a native provider with every setting, moves it to
// idp_metadata_url with other values, switches it to the jackson engine in
// place and back. Every apply step also proves that a refresh and a new plan
// show no diff. Import reads the provider's default project, so it cannot reach the
// fresh project, and the manual CLI check covers it.
func TestAccSAMLProviderResource_nativeEngine(t *testing.T) {
	acctest.RequireProjectTests(t)

	const name = "ory_saml_provider.test"
	metadata := buildTestMetadataXML(t)
	projectName := fmt.Sprintf("tf-acc-saml-native-%d", time.Now().UnixNano())
	config := func(settings string) string {
		return acctest.LoadTestConfig(t, "testdata/native_engine_fresh_project.tf.tmpl", map[string]string{
			"Name": projectName, "Settings": settings,
		})
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.TestAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config(`
  engine                                = "native"
  raw_idp_metadata_xml                  = "` + metadata + `"
  binding                               = "http-post"
  sign_authn_requests                   = true
  force_authn                           = true
  require_encrypted_assertion           = false
  polis_compat_ignore_encrypted_name_id = true
  allowed_name_id_formats               = ["urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"]
  allowed_signature_algorithms          = ["http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"]
  allowed_digest_algorithms             = ["http://www.w3.org/2001/04/xmlenc#sha256"]
  sp_key                                = "builtin:polis_compat"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "engine", "native"),
					resource.TestCheckResourceAttr(name, "binding", "http-post"),
					resource.TestCheckResourceAttr(name, "sign_authn_requests", "true"),
					resource.TestCheckResourceAttr(name, "force_authn", "true"),
					resource.TestCheckResourceAttr(name, "require_encrypted_assertion", "false"),
					resource.TestCheckResourceAttr(name, "polis_compat_ignore_encrypted_name_id", "true"),
					resource.TestCheckResourceAttr(name, "allowed_name_id_formats.0", "urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"),
					resource.TestCheckResourceAttr(name, "allowed_signature_algorithms.0", "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"),
					resource.TestCheckResourceAttr(name, "allowed_digest_algorithms.0", "http://www.w3.org/2001/04/xmlenc#sha256"),
					resource.TestCheckResourceAttr(name, "sp_key", "builtin:polis_compat"),
					resource.TestMatchResourceAttr(name, "sp_entity_id", regexp.MustCompile(`/self-service/methods/saml`)),
					resource.TestCheckNoResourceAttr(name, "polis_route_kind"),
				),
			},
			{
				Config: config(`
  engine                       = "native"
  idp_metadata_url             = "https://example.com/saml/metadata"
  binding                      = "http-redirect"
  sign_authn_requests          = false
  allowed_name_id_formats      = []
  allowed_signature_algorithms = ["http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha256", "http://www.w3.org/2000/09/xmldsig#rsa-sha1"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "idp_metadata_url", "https://example.com/saml/metadata"),
					resource.TestCheckNoResourceAttr(name, "raw_idp_metadata_xml"),
					resource.TestCheckResourceAttr(name, "binding", "http-redirect"),
					resource.TestCheckResourceAttr(name, "sign_authn_requests", "false"),
					resource.TestCheckNoResourceAttr(name, "force_authn"),
					resource.TestCheckNoResourceAttr(name, "polis_compat_ignore_encrypted_name_id"),
					resource.TestCheckResourceAttr(name, "allowed_name_id_formats.#", "0"),
					resource.TestCheckResourceAttr(name, "allowed_signature_algorithms.#", "2"),
					resource.TestCheckNoResourceAttr(name, "allowed_digest_algorithms"),
					resource.TestCheckNoResourceAttr(name, "sp_key"),
				),
			},
			{
				Config: config(`
  raw_idp_metadata_xml = "` + metadata + `"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "engine", "jackson"),
					resource.TestCheckNoResourceAttr(name, "binding"),
					resource.TestCheckNoResourceAttr(name, "idp_metadata_url"),
					resource.TestCheckNoResourceAttr(name, "allowed_signature_algorithms"),
					resource.TestCheckResourceAttrSet(name, "polis_route_kind"),
				),
			},
			// The last step must be a valid configuration, because the
			// post-test destroy runs with it.
			{
				Config: config(`
  engine               = "native"
  raw_idp_metadata_xml = "` + metadata + `"
  sp_key               = "builtin:polis_compat"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "engine", "native"),
					resource.TestCheckResourceAttr(name, "sp_key", "builtin:polis_compat"),
				),
			},
		},
	})
}
