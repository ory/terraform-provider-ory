package projectconfig

import (
	"context"
	"fmt"
	"regexp"

	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	ory "github.com/ory/client-go"

	"github.com/ory/terraform-provider-ory/internal/client"
	"github.com/ory/terraform-provider-ory/internal/helpers"
)

var (
	_ resource.Resource                = &ProjectConfigResource{}
	_ resource.ResourceWithConfigure   = &ProjectConfigResource{}
	_ resource.ResourceWithImportState = &ProjectConfigResource{}
)

func NewResource() resource.Resource {
	return &ProjectConfigResource{}
}

type ProjectConfigResource struct {
	client *client.OryClient
}

type ProjectConfigResourceModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`

	// Keto/Permissions Namespaces
	KetoNamespaces types.List `tfsdk:"keto_namespaces"`

	// CORS (Public)
	CorsEnabled types.Bool `tfsdk:"cors_enabled"`
	CorsOrigins types.List `tfsdk:"cors_origins"`

	// CORS (Admin)
	CorsAdminEnabled types.Bool `tfsdk:"cors_admin_enabled"`
	CorsAdminOrigins types.List `tfsdk:"cors_admin_origins"`

	// Session
	SessionLifespan               types.String `tfsdk:"session_lifespan"`
	SessionEarliestPossibleExtend types.String `tfsdk:"session_earliest_possible_extend"`
	SessionCookieSameSite         types.String `tfsdk:"session_cookie_same_site"`
	SessionCookiePersistent       types.Bool   `tfsdk:"session_cookie_persistent"`

	// OAuth2/Hydra
	OAuth2AllowedTopLevelClaims        types.List `tfsdk:"oauth2_allowed_top_level_claims"`
	OAuth2MirrorTopLevelClaims         types.Bool `tfsdk:"oauth2_mirror_top_level_claims"`
	OAuth2PKCEEnforced                 types.Bool `tfsdk:"oauth2_pkce_enforced"`
	OAuth2PKCEEnforcedForPublicClients types.Bool `tfsdk:"oauth2_pkce_enforced_for_public_clients"`

	// URLs
	DefaultReturnURL  types.String `tfsdk:"default_return_url"`
	AllowedReturnURLs types.List   `tfsdk:"allowed_return_urls"`

	// SMTP Configuration
	SMTPConnectionURI          types.String `tfsdk:"smtp_connection_uri"`
	SMTPConnectionURIWO        types.String `tfsdk:"smtp_connection_uri_wo"`
	SMTPConnectionURIWOVersion types.String `tfsdk:"smtp_connection_uri_wo_version"`
	SMTPHeaders                types.Map    `tfsdk:"smtp_headers"`

	// MFA Policy
	MFAEnforcement           types.String `tfsdk:"mfa_enforcement"`
	WebAuthnRPOrigins        types.List   `tfsdk:"webauthn_rp_origins"`
	SessionWhoamiRequiredAAL types.String `tfsdk:"session_whoami_required_aal"`

	// Account Experience (Branding)
	AccountExperienceLocale types.String `tfsdk:"account_experience_default_locale"`

	// Session Tokenizer Templates
	SessionTokenizerTemplates types.Map `tfsdk:"session_tokenizer_templates"`

	// Session risk rules
	SessionWhoamiRules types.List `tfsdk:"session_whoami_rules"`

	// Courier HTTP Delivery
	CourierDeliveryStrategy          types.String `tfsdk:"courier_delivery_strategy"`
	CourierHTTPRequestConfig         types.Object `tfsdk:"courier_http_request_config"`
	CourierHTTPRequestConfigAuthType types.String `tfsdk:"courier_http_request_config_auth_type"`
	CourierHTTPRequestConfigMethod   types.String `tfsdk:"courier_http_request_config_method"`
	CourierChannels                  types.List   `tfsdk:"courier_channels"`

	// --- Phase 2: Auto-discovered from OpenAPI spec ---

	// OAuth2/Hydra additional
	OAuth2ClientCredentialsDefaultGrantAllowedScope   types.Bool   `tfsdk:"oauth2_client_credentials_default_grant_allowed_scope"`
	OAuth2ExcludeNotBeforeClaim                       types.Bool   `tfsdk:"oauth2_exclude_not_before_claim"`
	OAuth2GrantJWTIATOptional                         types.Bool   `tfsdk:"oauth2_grant_jwt_iat_optional"`
	OAuth2GrantJWTJTIOptional                         types.Bool   `tfsdk:"oauth2_grant_jwt_jti_optional"`
	OAuth2GrantJWTMaxTTL                              types.String `tfsdk:"oauth2_grant_jwt_max_ttl"`
	OAuth2GrantRefreshTokenRotationGracePeriod        types.String `tfsdk:"oauth2_grant_refresh_token_rotation_grace_period"`
	OAuth2RefreshTokenHook                            types.String `tfsdk:"oauth2_refresh_token_hook"`
	OAuth2TokenHook                                   types.String `tfsdk:"oauth2_token_hook"`
	OAuth2TokenHookAuth                               types.Object `tfsdk:"oauth2_token_hook_auth"`
	OIDCDynamicClientRegistrationEnabled              types.Bool   `tfsdk:"oidc_dynamic_client_registration_enabled"`
	OIDCSubjectIdentifiersPairwiseSalt                types.String `tfsdk:"oidc_subject_identifiers_pairwise_salt"`
	OAuth2UrlsPostLogoutRedirect                      types.String `tfsdk:"oauth2_urls_post_logout_redirect"`
	OAuth2UrlsRegistration                            types.String `tfsdk:"oauth2_urls_registration"`
	OAuth2WebfingerOIDCDiscoveryAuthURL               types.String `tfsdk:"oauth2_webfinger_oidc_discovery_auth_url"`
	OAuth2WebfingerOIDCDiscoveryClientRegistrationURL types.String `tfsdk:"oauth2_webfinger_oidc_discovery_client_registration_url"`
	OAuth2WebfingerOIDCDiscoveryJwksURL               types.String `tfsdk:"oauth2_webfinger_oidc_discovery_jwks_url"`
	OAuth2WebfingerOIDCDiscoveryTokenURL              types.String `tfsdk:"oauth2_webfinger_oidc_discovery_token_url"`
	OAuth2WebfingerOIDCDiscoveryUserinfoURL           types.String `tfsdk:"oauth2_webfinger_oidc_discovery_userinfo_url"`

	// Identity cookies
	CookiesSameSite types.String `tfsdk:"cookies_same_site"`

	// Courier individual fields (flat access to HTTP config)
	CourierHTTPRequestConfigAuthAPIKeyIn          types.String `tfsdk:"courier_http_request_config_auth_api_key_in"`
	CourierHTTPRequestConfigAuthAPIKeyName        types.String `tfsdk:"courier_http_request_config_auth_api_key_name"`
	CourierHTTPRequestConfigAuthAPIKeyValue       types.String `tfsdk:"courier_http_request_config_auth_api_key_value"`
	CourierHTTPRequestConfigAuthBasicAuthPassword types.String `tfsdk:"courier_http_request_config_auth_basic_auth_password"`
	CourierHTTPRequestConfigAuthBasicAuthUser     types.String `tfsdk:"courier_http_request_config_auth_basic_auth_user"`
	CourierHTTPRequestConfigBody                  types.String `tfsdk:"courier_http_request_config_body"`
	CourierHTTPRequestConfigURL                   types.String `tfsdk:"courier_http_request_config_url"`
	// courier_smtp_connection_uri is handled by SMTPConnectionURI above (sensitive, write-only)
	CourierSMTPLocalName types.String `tfsdk:"courier_smtp_local_name"`

	// Courier email/SMS templates: intentionally NOT exposed here.
	// Manage them with the dedicated `ory_email_template` resource, which
	// handles the required base64:// encoding and storage-URL drift detection.

	// Feature flags
	FeatureFlagsCacheableSessions                types.Bool   `tfsdk:"feature_flags_cacheable_sessions"`
	FeatureFlagsCacheableSessionsMaxAge          types.String `tfsdk:"feature_flags_cacheable_sessions_max_age"`
	FeatureFlagsChooseRecoveryAddress            types.Bool   `tfsdk:"feature_flags_choose_recovery_address"`
	FeatureFlagsFasterSessionExtend              types.Bool   `tfsdk:"feature_flags_faster_session_extend"`
	FeatureFlagsLegacyContinueWithVerificationUI types.Bool   `tfsdk:"feature_flags_legacy_continue_with_verification_ui"`
	FeatureFlagsLegacyOIDCRegistrationNodeGroup  types.Bool   `tfsdk:"feature_flags_legacy_oidc_registration_node_group"`
	FeatureFlagsLegacyRequireVerifiedLoginError  types.Bool   `tfsdk:"feature_flags_legacy_require_verified_login_error"`
	FeatureFlagsUseContinueWithTransitions       types.Bool   `tfsdk:"feature_flags_use_continue_with_transitions"`

	// OAuth2 provider URL
	OAuth2ProviderURL types.String `tfsdk:"oauth2_provider_url"`

	// Selfservice flow return URLs and additional settings
	SelfserviceDefaultBrowserReturnURL                               types.String `tfsdk:"selfservice_default_browser_return_url"`
	SelfserviceFlowsLoginAfterCodeDefaultBrowserReturnURL            types.String `tfsdk:"selfservice_flows_login_after_code_default_browser_return_url"`
	SelfserviceFlowsLoginAfterDefaultBrowserReturnURL                types.String `tfsdk:"selfservice_flows_login_after_default_browser_return_url"`
	SelfserviceFlowsLoginAfterLookupSecretDefaultBrowserReturnURL    types.String `tfsdk:"selfservice_flows_login_after_lookup_secret_default_browser_return_url"`
	SelfserviceFlowsLoginAfterOIDCDefaultBrowserReturnURL            types.String `tfsdk:"selfservice_flows_login_after_oidc_default_browser_return_url"`
	SelfserviceFlowsLoginAfterPasskeyDefaultBrowserReturnURL         types.String `tfsdk:"selfservice_flows_login_after_passkey_default_browser_return_url"`
	SelfserviceFlowsLoginAfterPasswordDefaultBrowserReturnURL        types.String `tfsdk:"selfservice_flows_login_after_password_default_browser_return_url"`
	SelfserviceFlowsLoginAfterTOTPDefaultBrowserReturnURL            types.String `tfsdk:"selfservice_flows_login_after_totp_default_browser_return_url"`
	SelfserviceFlowsLoginAfterWebAuthnDefaultBrowserReturnURL        types.String `tfsdk:"selfservice_flows_login_after_webauthn_default_browser_return_url"`
	SelfserviceFlowsLoginLifespan                                    types.String `tfsdk:"selfservice_flows_login_lifespan"`
	SelfserviceFlowsLogoutAfterDefaultBrowserReturnURL               types.String `tfsdk:"selfservice_flows_logout_after_default_browser_return_url"`
	SelfserviceFlowsRecoveryAfterDefaultBrowserReturnURL             types.String `tfsdk:"selfservice_flows_recovery_after_default_browser_return_url"`
	SelfserviceFlowsRecoveryLifespan                                 types.String `tfsdk:"selfservice_flows_recovery_lifespan"`
	SelfserviceFlowsRecoveryNotifyUnknownRecipients                  types.Bool   `tfsdk:"selfservice_flows_recovery_notify_unknown_recipients"`
	SelfserviceFlowsRecoveryUse                                      types.String `tfsdk:"selfservice_flows_recovery_use"`
	SelfserviceFlowsRegistrationAfterCodeDefaultBrowserReturnURL     types.String `tfsdk:"selfservice_flows_registration_after_code_default_browser_return_url"`
	SelfserviceFlowsRegistrationAfterDefaultBrowserReturnURL         types.String `tfsdk:"selfservice_flows_registration_after_default_browser_return_url"`
	SelfserviceFlowsRegistrationAfterOIDCDefaultBrowserReturnURL     types.String `tfsdk:"selfservice_flows_registration_after_oidc_default_browser_return_url"`
	SelfserviceFlowsRegistrationAfterPasskeyDefaultBrowserReturnURL  types.String `tfsdk:"selfservice_flows_registration_after_passkey_default_browser_return_url"`
	SelfserviceFlowsRegistrationAfterPasswordDefaultBrowserReturnURL types.String `tfsdk:"selfservice_flows_registration_after_password_default_browser_return_url"`
	SelfserviceFlowsRegistrationAfterWebAuthnDefaultBrowserReturnURL types.String `tfsdk:"selfservice_flows_registration_after_webauthn_default_browser_return_url"`
	SelfserviceFlowsRegistrationEnableLegacyOneStep                  types.Bool   `tfsdk:"selfservice_flows_registration_enable_legacy_one_step"`
	SelfserviceFlowsRegistrationLifespan                             types.String `tfsdk:"selfservice_flows_registration_lifespan"`
	SelfserviceFlowsRegistrationLoginHints                           types.Bool   `tfsdk:"selfservice_flows_registration_login_hints"`
	SelfserviceFlowsSettingsAfterDefaultBrowserReturnURL             types.String `tfsdk:"selfservice_flows_settings_after_default_browser_return_url"`
	SelfserviceFlowsSettingsAfterLookupSecretDefaultBrowserReturnURL types.String `tfsdk:"selfservice_flows_settings_after_lookup_secret_default_browser_return_url"`
	SelfserviceFlowsSettingsAfterOIDCDefaultBrowserReturnURL         types.String `tfsdk:"selfservice_flows_settings_after_oidc_default_browser_return_url"`
	SelfserviceFlowsSettingsAfterPasskeyDefaultBrowserReturnURL      types.String `tfsdk:"selfservice_flows_settings_after_passkey_default_browser_return_url"`
	SelfserviceFlowsSettingsAfterPasswordDefaultBrowserReturnURL     types.String `tfsdk:"selfservice_flows_settings_after_password_default_browser_return_url"`
	SelfserviceFlowsSettingsAfterProfileDefaultBrowserReturnURL      types.String `tfsdk:"selfservice_flows_settings_after_profile_default_browser_return_url"`
	SelfserviceFlowsSettingsAfterTOTPDefaultBrowserReturnURL         types.String `tfsdk:"selfservice_flows_settings_after_totp_default_browser_return_url"`
	SelfserviceFlowsSettingsAfterWebAuthnDefaultBrowserReturnURL     types.String `tfsdk:"selfservice_flows_settings_after_webauthn_default_browser_return_url"`
	SelfserviceFlowsVerificationAfterDefaultBrowserReturnURL         types.String `tfsdk:"selfservice_flows_verification_after_default_browser_return_url"`
	SelfserviceMethodsCodePasswordlessEnabled                        types.Bool   `tfsdk:"selfservice_methods_code_passwordless_enabled"`
	SelfserviceMethodsCodePasswordlessLoginFallbackEnabled           types.Bool   `tfsdk:"selfservice_methods_code_passwordless_login_fallback_enabled"`
	SelfserviceMethodsLinkConfigBaseURL                              types.String `tfsdk:"selfservice_methods_link_config_base_url"`
	SelfserviceMethodsLinkConfigLifespan                             types.String `tfsdk:"selfservice_methods_link_config_lifespan"`
	SelfserviceMethodsLinkEnabled                                    types.Bool   `tfsdk:"selfservice_methods_link_enabled"`
	SelfserviceMethodsOIDCConfigBaseRedirectURI                      types.String `tfsdk:"selfservice_methods_oidc_config_base_redirect_uri"`
	SelfserviceMethodsPasskeyConfigRPDisplayName                     types.String `tfsdk:"selfservice_methods_passkey_config_rp_display_name"`
	SelfserviceMethodsPasskeyConfigRPID                              types.String `tfsdk:"selfservice_methods_passkey_config_rp_id"`
	SelfserviceMethodsPasswordConfigIgnoreNetworkErrors              types.Bool   `tfsdk:"selfservice_methods_password_config_ignore_network_errors"`
	SelfserviceMethodsSAMLEnabled                                    types.Bool   `tfsdk:"selfservice_methods_saml_enabled"`
	SelfserviceMethodsWebAuthnConfigRPIcon                           types.String `tfsdk:"selfservice_methods_webauthn_config_rp_icon"`

	// Account Experience v2
	AccountExperienceEnabledLocales       types.List   `tfsdk:"account_experience_enabled_locales"`
	AccountExperienceFaviconDark          types.String `tfsdk:"account_experience_favicon_dark"`
	AccountExperienceFaviconLight         types.String `tfsdk:"account_experience_favicon_light"`
	AccountExperienceLocaleBehavior       types.String `tfsdk:"account_experience_locale_behavior"`
	AccountExperienceLogoDark             types.String `tfsdk:"account_experience_logo_dark"`
	AccountExperienceLogoLight            types.String `tfsdk:"account_experience_logo_light"`
	AccountExperienceThemeVariablesDark   types.Map    `tfsdk:"account_experience_theme_variables_dark"`
	AccountExperienceThemeVariablesLight  types.Map    `tfsdk:"account_experience_theme_variables_light"`
	DisableAccountExperienceWelcomeScreen types.Bool   `tfsdk:"disable_account_experience_welcome_screen"`
	EnableAXV2                            types.Bool   `tfsdk:"enable_ax_v2"`

	// CAPTCHA
	SelfserviceMethodsCaptchaConfigAllowedDomains     types.List   `tfsdk:"selfservice_methods_captcha_config_allowed_domains"`
	SelfserviceMethodsCaptchaConfigBYO                types.Bool   `tfsdk:"selfservice_methods_captcha_config_byo"`
	SelfserviceMethodsCaptchaConfigCFTurnstileSecret  types.String `tfsdk:"selfservice_methods_captcha_config_cf_turnstile_secret"`
	SelfserviceMethodsCaptchaConfigCFTurnstileSitekey types.String `tfsdk:"selfservice_methods_captcha_config_cf_turnstile_sitekey"`
	SelfserviceMethodsCaptchaConfigLegacyInjectNode   types.Bool   `tfsdk:"selfservice_methods_captcha_config_legacy_inject_node"`
	SelfserviceMethodsCaptchaEnabled                  types.Bool   `tfsdk:"selfservice_methods_captcha_enabled"`

	// Code max submissions
	SelfserviceMethodsCodeConfigMaxSubmissions types.Int64 `tfsdk:"selfservice_methods_code_config_max_submissions"`

	// Passkey origins
	SelfserviceMethodsPasskeyConfigRPOrigins types.List `tfsdk:"selfservice_methods_passkey_config_rp_origins"`

	// OAuth2 provider
	OAuth2ProviderHeaders          types.Map  `tfsdk:"oauth2_provider_headers"`
	OAuth2ProviderOverrideReturnTo types.Bool `tfsdk:"oauth2_provider_override_return_to"`

	// Identity secrets
	IdentitySecretsCipher     types.List `tfsdk:"identity_secrets_cipher"`
	IdentitySecretsCookie     types.List `tfsdk:"identity_secrets_cookie"`
	IdentitySecretsDefault    types.List `tfsdk:"identity_secrets_default"`
	IdentitySecretsPagination types.List `tfsdk:"identity_secrets_pagination"`

	// OAuth2 secrets
	OAuth2SecretsCookie     types.List `tfsdk:"oauth2_secrets_cookie"`
	OAuth2SecretsPagination types.List `tfsdk:"oauth2_secrets_pagination"`
	OAuth2SecretsSystem     types.List `tfsdk:"oauth2_secrets_system"`

	// OAuth2 OIDC
	OIDCDynamicClientRegistrationDefaultScope types.List `tfsdk:"oidc_dynamic_client_registration_default_scope"`
	OIDCSubjectIdentifiersSupportedTypes      types.List `tfsdk:"oidc_subject_identifiers_supported_types"`

	// OAuth2 webfinger
	OAuth2WebfingerJWKSBroadcastKeys            types.List `tfsdk:"oauth2_webfinger_jwks_broadcast_keys"`
	OAuth2WebfingerOIDCDiscoverySupportedClaims types.List `tfsdk:"oauth2_webfinger_oidc_discovery_supported_claims"`
	OAuth2WebfingerOIDCDiscoverySupportedScope  types.List `tfsdk:"oauth2_webfinger_oidc_discovery_supported_scope"`

	// Keto
	KetoNamespaceConfiguration types.String `tfsdk:"keto_namespace_configuration"`
	KetoSecretsPagination      types.List   `tfsdk:"keto_secrets_pagination"`

	// Security
	SecurityAccountEnumerationMitigate types.Bool `tfsdk:"security_account_enumeration_mitigate"`

	// Preview
	PreviewDefaultReadConsistencyLevel types.String `tfsdk:"preview_default_read_consistency_level"`

	// Feature flags

	// OAuth2 TTLs
	OAuth2TTLAccessToken         types.String `tfsdk:"oauth2_ttl_access_token"`
	OAuth2TTLRefreshToken        types.String `tfsdk:"oauth2_ttl_refresh_token"`
	OAuth2TTLAuthCode            types.String `tfsdk:"oauth2_ttl_auth_code"`
	OAuth2TTLIDToken             types.String `tfsdk:"oauth2_ttl_id_token"`
	OAuth2TTLLoginConsentRequest types.String `tfsdk:"oauth2_ttl_login_consent_request"`

	// OAuth2 Strategies
	OAuth2StrategiesAccessToken   types.String `tfsdk:"oauth2_strategies_access_token"`
	OAuth2StrategiesJWTScopeClaim types.String `tfsdk:"oauth2_strategies_jwt_scope_claim"`
	OAuth2StrategiesScope         types.String `tfsdk:"oauth2_strategies_scope"`

	// OAuth2 URLs
	OAuth2URLsConsent    types.String `tfsdk:"oauth2_urls_consent"`
	OAuth2URLsLogin      types.String `tfsdk:"oauth2_urls_login"`
	OAuth2URLsLogout     types.String `tfsdk:"oauth2_urls_logout"`
	OAuth2URLsError      types.String `tfsdk:"oauth2_urls_error"`
	OAuth2URLsSelfIssuer types.String `tfsdk:"oauth2_urls_self_issuer"`

	// OAuth2 Cookies
	OAuth2ServeCookiesSameSiteMode             types.String `tfsdk:"oauth2_serve_cookies_same_site_mode"`
	OAuth2ServeCookiesSameSiteLegacyWorkaround types.Bool   `tfsdk:"oauth2_serve_cookies_same_site_legacy_workaround"`

	// UI URLs
	SelfserviceFlowsLoginUIURL        types.String `tfsdk:"selfservice_flows_login_ui_url"`
	SelfserviceFlowsRegistrationUIURL types.String `tfsdk:"selfservice_flows_registration_ui_url"`
	SelfserviceFlowsRecoveryUIURL     types.String `tfsdk:"selfservice_flows_recovery_ui_url"`
	SelfserviceFlowsVerificationUIURL types.String `tfsdk:"selfservice_flows_verification_ui_url"`
	SelfserviceFlowsSettingsUIURL     types.String `tfsdk:"selfservice_flows_settings_ui_url"`
	SelfserviceFlowsErrorUIURL        types.String `tfsdk:"selfservice_flows_error_ui_url"`

	// Auth method enables
	SelfserviceMethodsPasswordEnabled          types.Bool `tfsdk:"selfservice_methods_password_enabled"`
	SelfserviceMethodsCodeEnabled              types.Bool `tfsdk:"selfservice_methods_code_enabled"`
	SelfserviceMethodsCodeMFAEnabled           types.Bool `tfsdk:"selfservice_methods_code_mfa_enabled"`
	SelfserviceMethodsOIDCEnabled              types.Bool `tfsdk:"selfservice_methods_oidc_enabled"`
	SelfserviceMethodsOIDCEnableAutoLinkPolicy types.Bool `tfsdk:"selfservice_methods_oidc_enable_auto_link_policy"`
	SelfserviceMethodsTOTPEnabled              types.Bool `tfsdk:"selfservice_methods_totp_enabled"`
	SelfserviceMethodsWebAuthnEnabled          types.Bool `tfsdk:"selfservice_methods_webauthn_enabled"`
	SelfserviceMethodsPasskeyEnabled           types.Bool `tfsdk:"selfservice_methods_passkey_enabled"`
	SelfserviceMethodsLookupSecretEnabled      types.Bool `tfsdk:"selfservice_methods_lookup_secret_enabled"`
	SelfserviceMethodsProfileEnabled           types.Bool `tfsdk:"selfservice_methods_profile_enabled"`

	// Code config
	SelfserviceMethodsCodeConfigLifespan                         types.String `tfsdk:"selfservice_methods_code_config_lifespan"`
	SelfserviceMethodsCodeConfigMissingCredentialFallbackEnabled types.Bool   `tfsdk:"selfservice_methods_code_config_missing_credential_fallback_enabled"`

	// Password config
	SelfserviceMethodsPasswordConfigMinPasswordLength                types.Int64 `tfsdk:"selfservice_methods_password_config_min_password_length"`
	SelfserviceMethodsPasswordConfigHaveIBeenPwnedEnabled            types.Bool  `tfsdk:"selfservice_methods_password_config_haveibeenpwned_enabled"`
	SelfserviceMethodsPasswordConfigMaxBreaches                      types.Int64 `tfsdk:"selfservice_methods_password_config_max_breaches"`
	SelfserviceMethodsPasswordConfigIdentifierSimilarityCheckEnabled types.Bool  `tfsdk:"selfservice_methods_password_config_identifier_similarity_check_enabled"`

	// Flow enables/settings
	SelfserviceFlowsRecoveryEnabled                     types.Bool   `tfsdk:"selfservice_flows_recovery_enabled"`
	SelfserviceFlowsVerificationEnabled                 types.Bool   `tfsdk:"selfservice_flows_verification_enabled"`
	SelfserviceFlowsRegistrationEnabled                 types.Bool   `tfsdk:"selfservice_flows_registration_enabled"`
	SelfserviceFlowsLoginStyle                          types.String `tfsdk:"selfservice_flows_login_style"`
	SelfserviceFlowsSettingsLifespan                    types.String `tfsdk:"selfservice_flows_settings_lifespan"`
	SelfserviceFlowsSettingsPrivilegedSessionMaxAge     types.String `tfsdk:"selfservice_flows_settings_privileged_session_max_age"`
	SelfserviceFlowsSettingsRequiredAAL                 types.String `tfsdk:"selfservice_flows_settings_required_aal"`
	SelfserviceFlowsVerificationUse                     types.String `tfsdk:"selfservice_flows_verification_use"`
	SelfserviceFlowsVerificationLifespan                types.String `tfsdk:"selfservice_flows_verification_lifespan"`
	SelfserviceFlowsVerificationNotifyUnknownRecipients types.Bool   `tfsdk:"selfservice_flows_verification_notify_unknown_recipients"`

	// SMTP
	CourierSMTPFromAddress types.String `tfsdk:"courier_smtp_from_address"`
	CourierSMTPFromName    types.String `tfsdk:"courier_smtp_from_name"`

	// MFA/WebAuthn/TOTP
	SelfserviceMethodsTOTPConfigIssuer            types.String `tfsdk:"selfservice_methods_totp_config_issuer"`
	SelfserviceMethodsWebAuthnConfigRPDisplayName types.String `tfsdk:"selfservice_methods_webauthn_config_rp_display_name"`
	SelfserviceMethodsWebAuthnConfigRPID          types.String `tfsdk:"selfservice_methods_webauthn_config_rp_id"`
	SelfserviceMethodsWebAuthnConfigPasswordless  types.Bool   `tfsdk:"selfservice_methods_webauthn_config_passwordless"`

	// Auto-discovered (review naming before release)
	OAuth2PreserveExtClaims types.Bool `tfsdk:"oauth2_preserve_ext_claims"`

	// Auto-discovered (review naming before release)
	AccountExperienceHideOryBranding      types.Bool `tfsdk:"account_experience_hide_ory_branding"`
	AccountExperienceHideRegistrationLink types.Bool `tfsdk:"account_experience_hide_registration_link"`

	// Auto-discovered (review naming before release)
	OAuth2GrantRefreshTokenRotationGraceReuseCount types.Int64  `tfsdk:"oauth2_grant_refresh_token_rotation_grace_reuse_count"`
	OAuth2TokenPrefix                              types.String `tfsdk:"oauth2_token_prefix"`

	// show_verification_ui hooks (custom: not in OpenAPI spec)
	// Each toggles the show_verification_ui hook within a specific flow's hooks array,
	// preserving any other hooks already configured.
	SelfserviceFlowsRegistrationAfterPasswordHookShowVerificationUI types.Bool `tfsdk:"selfservice_flows_registration_after_password_hook_show_verification_ui"`
	SelfserviceFlowsRegistrationAfterOIDCHookShowVerificationUI     types.Bool `tfsdk:"selfservice_flows_registration_after_oidc_hook_show_verification_ui"`
	SelfserviceFlowsRegistrationAfterPasskeyHookShowVerificationUI  types.Bool `tfsdk:"selfservice_flows_registration_after_passkey_hook_show_verification_ui"`
	SelfserviceFlowsRegistrationAfterWebAuthnHookShowVerificationUI types.Bool `tfsdk:"selfservice_flows_registration_after_webauthn_hook_show_verification_ui"`
	SelfserviceFlowsSettingsAfterProfileHookShowVerificationUI      types.Bool `tfsdk:"selfservice_flows_settings_after_profile_hook_show_verification_ui"`

	// session hook on password registration (custom: not in OpenAPI spec).
	// Toggles the session hook in registration.after.password.hooks, mirroring
	// the Ory Console "Enable sign in after registration" toggle.
	SelfserviceFlowsRegistrationAfterPasswordHookSession types.Bool `tfsdk:"selfservice_flows_registration_after_password_hook_session"`

	// Email verification hooks (custom: not in OpenAPI spec). These back the
	// three toggles on the Ory Console "Email verification" page.
	SelfserviceFlowsLoginAfterPasswordHookRequireVerifiedAddress types.Bool `tfsdk:"selfservice_flows_login_after_password_hook_require_verified_address"`
	SelfserviceFlowsLoginAfterOIDCHookRequireVerifiedAddress     types.Bool `tfsdk:"selfservice_flows_login_after_oidc_hook_require_verified_address"`
	SelfserviceFlowsLoginAfterPasskeyHookRequireVerifiedAddress  types.Bool `tfsdk:"selfservice_flows_login_after_passkey_hook_require_verified_address"`
	SelfserviceFlowsLoginAfterWebAuthnHookRequireVerifiedAddress types.Bool `tfsdk:"selfservice_flows_login_after_webauthn_hook_require_verified_address"`
	SelfserviceFlowsSettingsAfterProfileHookVerifyNewAddress     types.Bool `tfsdk:"selfservice_flows_settings_after_profile_hook_verify_new_address"`

	SelfserviceFlowsSettingsAfterProfileHookNotifyPreviousAddresses           types.Bool   `tfsdk:"selfservice_flows_settings_after_profile_hook_notify_previous_addresses"`
	SelfserviceFlowsSettingsAfterProfileHookNotifyPreviousAddressesRecipients types.String `tfsdk:"selfservice_flows_settings_after_profile_hook_notify_previous_addresses_recipients"`

	// Session revocation hooks (custom: not in OpenAPI spec). These back the
	// Ory Console toggles that revoke the other sessions of a user after a
	// password change and after recovery.
	SelfserviceFlowsSettingsAfterPasswordHookRevokeActiveSessions types.Bool `tfsdk:"selfservice_flows_settings_after_password_hook_revoke_active_sessions"`
	SelfserviceFlowsRecoveryAfterHookRevokeActiveSessions         types.Bool `tfsdk:"selfservice_flows_recovery_after_hook_revoke_active_sessions"`

	// Auto-discovered (review naming before release)
	SelfserviceMethodsDeviceauthnEnabled types.Bool `tfsdk:"selfservice_methods_deviceauthn_enabled"`

	// Auto-discovered (review naming before release)
	SelfserviceMethodsDeviceauthnConfigInsecureAllowRelaxedAttestation types.Bool `tfsdk:"selfservice_methods_deviceauthn_config_insecure_allow_relaxed_attestation"`

	// Auto-discovered (review naming before release)
	OAuth2GrantJWTOmitAssertionAudience              types.Bool `tfsdk:"oauth2_grant_jwt_omit_assertion_audience"`
	FeatureFlagsRefreshLoginChooseAddress            types.Bool `tfsdk:"feature_flags_refresh_login_choose_address"`
	SelfserviceMethodsDeviceauthnConfigAndroidAppIds types.List `tfsdk:"selfservice_methods_deviceauthn_config_android_app_ids"`
	SelfserviceMethodsDeviceauthnConfigIosAppIds     types.List `tfsdk:"selfservice_methods_deviceauthn_config_ios_app_ids"`

	// Auto-discovered (review naming before release)
	SelfserviceMethodsDeviceauthnConfigFirstFactor             types.Bool  `tfsdk:"selfservice_methods_deviceauthn_config_first_factor"`
	SelfserviceMethodsDeviceauthnConfigIosBiometricFirstFactor types.Bool  `tfsdk:"selfservice_methods_deviceauthn_config_ios_biometric_first_factor"`
	SelfserviceMethodsDeviceauthnConfigPinMaxAttempts          types.Int64 `tfsdk:"selfservice_methods_deviceauthn_config_pin_max_attempts"`

	// Auto-discovered (review naming before release)
	AccountExperienceContactURL                                               types.String `tfsdk:"account_experience_contact_url"`
	AccountExperiencePrivacyPolicyURL                                         types.String `tfsdk:"account_experience_privacy_policy_url"`
	AccountExperienceTermsOfServiceURL                                        types.String `tfsdk:"account_experience_terms_of_service_url"`
	OAuth2DeviceAuthorizationTokenPollingInterval                             types.String `tfsdk:"oauth2_device_authorization_token_polling_interval"`
	OAuth2DeviceAuthorizationUserCodeEntropyPreset                            types.String `tfsdk:"oauth2_device_authorization_user_code_entropy_preset"`
	OAuth2TTLDeviceUserCode                                                   types.String `tfsdk:"oauth2_ttl_device_user_code"`
	OAuth2UrlsDeviceSuccess                                                   types.String `tfsdk:"oauth2_urls_device_success"`
	OAuth2UrlsDeviceVerification                                              types.String `tfsdk:"oauth2_urls_device_verification"`
	OAuth2WebfingerOIDCDiscoveryDeviceAuthorizationURL                        types.String `tfsdk:"oauth2_webfinger_oidc_discovery_device_authorization_url"`
	KetoFeatureFlagsStrictMode                                                types.Bool   `tfsdk:"keto_feature_flags_strict_mode"`
	FeatureFlagsWebhookResponseDirectives                                     types.Bool   `tfsdk:"feature_flags_webhook_response_directives"`
	SelfserviceMethodsDeviceauthnConfigAndroidAllowExpiredFactoryCertificates types.Bool   `tfsdk:"selfservice_methods_deviceauthn_config_android_allow_expired_factory_certificates"`

	// Auto-discovered (review naming before release)

	// Added from spec v1.22.81
	PreviewEnableNativeSAMLEngine                                         types.Bool   `tfsdk:"preview_enable_native_saml_engine"`
	SecurityRestrictedOrigins                                             types.List   `tfsdk:"security_restricted_origins"`
	SelfserviceMethodsPasskeyConfigAttestationPreference                  types.String `tfsdk:"selfservice_methods_passkey_config_attestation_preference"`
	SelfserviceMethodsPasskeyConfigAuthenticatorSelectionAttachment       types.String `tfsdk:"selfservice_methods_passkey_config_authenticator_selection_attachment"`
	SelfserviceMethodsPasskeyConfigAuthenticatorSelectionResidentKey      types.String `tfsdk:"selfservice_methods_passkey_config_authenticator_selection_resident_key"`
	SelfserviceMethodsPasskeyConfigAuthenticatorSelectionUserVerification types.String `tfsdk:"selfservice_methods_passkey_config_authenticator_selection_user_verification"`
	SelfserviceMethodsPasskeyConfigTimeoutsLogin                          types.String `tfsdk:"selfservice_methods_passkey_config_timeouts_login"`
	SelfserviceMethodsPasskeyConfigTimeoutsRegistration                   types.String `tfsdk:"selfservice_methods_passkey_config_timeouts_registration"`

	// Added from spec v1.22.84
	SelfserviceMethodsCodeConfigAlphabet types.String `tfsdk:"selfservice_methods_code_config_alphabet"`
	SelfserviceMethodsCodeConfigLength   types.Int64  `tfsdk:"selfservice_methods_code_config_length"`

	// Added from spec v1.22.87
	OIDCDynamicClientRegistrationDefaultAudience types.List `tfsdk:"oidc_dynamic_client_registration_default_audience"`

	// Added from spec v1.22.89
	SelfserviceFlowsLoginBruteForceProtectionEnabled                             types.Bool   `tfsdk:"selfservice_flows_login_brute_force_protection_enabled"`
	SelfserviceFlowsLoginBruteForceProtectionIdentifierExponentialBackoffInitial types.String `tfsdk:"selfservice_flows_login_brute_force_protection_identifier_exponential_backoff_initial"`
	SelfserviceFlowsLoginBruteForceProtectionIdentifierExponentialBackoffMax     types.String `tfsdk:"selfservice_flows_login_brute_force_protection_identifier_exponential_backoff_max"`
	SelfserviceFlowsLoginBruteForceProtectionIdentifierMaxFailures               types.Int64  `tfsdk:"selfservice_flows_login_brute_force_protection_identifier_max_failures"`
	SelfserviceFlowsLoginBruteForceProtectionIdentifierWindow                    types.String `tfsdk:"selfservice_flows_login_brute_force_protection_identifier_window"`
	SelfserviceFlowsLoginBruteForceProtectionIPExponentialBackoffInitial         types.String `tfsdk:"selfservice_flows_login_brute_force_protection_ip_exponential_backoff_initial"`
	SelfserviceFlowsLoginBruteForceProtectionIPExponentialBackoffMax             types.String `tfsdk:"selfservice_flows_login_brute_force_protection_ip_exponential_backoff_max"`
	SelfserviceFlowsLoginBruteForceProtectionIPMaxFailures                       types.Int64  `tfsdk:"selfservice_flows_login_brute_force_protection_ip_max_failures"`
	SelfserviceFlowsLoginBruteForceProtectionIPWindow                            types.String `tfsdk:"selfservice_flows_login_brute_force_protection_ip_window"`

	// Added from spec v1.22.94
	AccountExperienceIndexRouteMode        types.String `tfsdk:"account_experience_index_route_mode"`
	AccountExperienceIndexRouteRedirectURL types.String `tfsdk:"account_experience_index_route_redirect_url"`
	AccountExperienceShowLastUsedMethod    types.Bool   `tfsdk:"account_experience_show_last_used_method"`

	// Added from spec v1.22.95
	OAuth2ClientIDMetadataDocumentAllowedURLPatterns types.List   `tfsdk:"oauth2_client_id_metadata_document_allowed_url_patterns"`
	OAuth2ClientIDMetadataDocumentAudience           types.List   `tfsdk:"oauth2_client_id_metadata_document_audience"`
	OAuth2ClientIDMetadataDocumentMode               types.String `tfsdk:"oauth2_client_id_metadata_document_mode"`
	OAuth2ClientIDMetadataDocumentScope              types.List   `tfsdk:"oauth2_client_id_metadata_document_scope"`

	// Added from spec v1.22.97
	SelfserviceMethodsPasswordConfigHaveIBeenPwnedOnLogin types.Bool `tfsdk:"selfservice_methods_password_config_haveibeenpwned_on_login"`

	// Added from spec v1.22.101
	SelfserviceMethodsCodePasswordlessVia types.String `tfsdk:"selfservice_methods_code_passwordless_via"`
	SelfserviceMethodsCodeMFAVia          types.String `tfsdk:"selfservice_methods_code_mfa_via"`

	// Added from spec v1.22.103
	SelfserviceMethodsPasskeyConfigAAL2 types.String `tfsdk:"selfservice_methods_passkey_config_aal2"`

	// Added from spec v1.22.106
	SelfserviceFlowsLoginBruteForceProtectionSecondFactorExponentialBackoffInitial types.String `tfsdk:"selfservice_flows_login_brute_force_protection_second_factor_exponential_backoff_initial"`
	SelfserviceFlowsLoginBruteForceProtectionSecondFactorExponentialBackoffMax     types.String `tfsdk:"selfservice_flows_login_brute_force_protection_second_factor_exponential_backoff_max"`
	SelfserviceFlowsLoginBruteForceProtectionSecondFactorMaxFailures               types.Int64  `tfsdk:"selfservice_flows_login_brute_force_protection_second_factor_max_failures"`
	SelfserviceFlowsLoginBruteForceProtectionSecondFactorWindow                    types.String `tfsdk:"selfservice_flows_login_brute_force_protection_second_factor_window"`

	// OAuth2 feature flags (not spec properties, explicit patch_path in mappings.yaml)
	OAuth2FeatureFlagsResourceIndicatorsEnabled types.Bool `tfsdk:"oauth2_feature_flags_resource_indicators_enabled"`
	OAuth2FeatureFlagsStrictClientAssertions    types.Bool `tfsdk:"oauth2_feature_flags_strict_client_assertions"`
	OAuth2FeatureFlagsTokenHookClaimReplacement types.Bool `tfsdk:"oauth2_feature_flags_token_hook_claim_replacement"`
}

// --- Nested model types for session tokenizer templates and courier HTTP ---

type SessionTokenizerTemplateModel struct {
	TTL              types.String `tfsdk:"ttl"`
	JWKSURL          types.String `tfsdk:"jwks_url"`
	JWKSURLWO        types.String `tfsdk:"jwks_url_wo"`
	JWKSURLWOVersion types.String `tfsdk:"jwks_url_wo_version"`
	ClaimsMapperURL  types.String `tfsdk:"claims_mapper_url"`
	SubjectSource    types.String `tfsdk:"subject_source"`
}

type SessionWhoamiRuleModel struct {
	ID        types.String `tfsdk:"id"`
	Condition types.String `tfsdk:"condition"`
	Action    types.String `tfsdk:"action"`
}

type CourierHTTPAuthModel struct {
	Type     types.String `tfsdk:"type"`
	User     types.String `tfsdk:"user"`
	Password types.String `tfsdk:"password"`
	Name     types.String `tfsdk:"name"`
	Value    types.String `tfsdk:"value"`
	In       types.String `tfsdk:"in"`
}

type CourierHTTPRequestConfigModel struct {
	URL     types.String `tfsdk:"url"`
	Method  types.String `tfsdk:"method"`
	Headers types.Map    `tfsdk:"headers"`
	Body    types.String `tfsdk:"body"`
	Auth    types.Object `tfsdk:"auth"`
}

type CourierChannelModel struct {
	ID            types.String `tfsdk:"id"`
	RequestConfig types.Object `tfsdk:"request_config"`
}

type OAuth2TokenHookAuthModel struct {
	Type  types.String `tfsdk:"type"`
	Name  types.String `tfsdk:"name"`
	Value types.String `tfsdk:"value"`
	In    types.String `tfsdk:"in"`
}

// Shared attr.Type maps for constructing types.Object / types.Map / types.List values.
var (
	tokenizerTemplateAttrTypes = map[string]attr.Type{
		"ttl":                 types.StringType,
		"jwks_url":            types.StringType,
		"jwks_url_wo":         types.StringType,
		"jwks_url_wo_version": types.StringType,
		"claims_mapper_url":   types.StringType,
		"subject_source":      types.StringType,
	}

	sessionWhoamiRuleAttrTypes = map[string]attr.Type{
		"id":        types.StringType,
		"condition": types.StringType,
		"action":    types.StringType,
	}

	courierHTTPAuthAttrTypes = map[string]attr.Type{
		"type":     types.StringType,
		"user":     types.StringType,
		"password": types.StringType,
		"name":     types.StringType,
		"value":    types.StringType,
		"in":       types.StringType,
	}

	courierHTTPRequestConfigAttrTypes = map[string]attr.Type{
		"url":     types.StringType,
		"method":  types.StringType,
		"headers": types.MapType{ElemType: types.StringType},
		"body":    types.StringType,
		"auth":    types.ObjectType{AttrTypes: courierHTTPAuthAttrTypes},
	}

	courierChannelAttrTypes = map[string]attr.Type{
		"id":             types.StringType,
		"request_config": types.ObjectType{AttrTypes: courierHTTPRequestConfigAttrTypes},
	}

	oauth2TokenHookAuthAttrTypes = map[string]attr.Type{
		"type":  types.StringType,
		"name":  types.StringType,
		"value": types.StringType,
		"in":    types.StringType,
	}
)

func (r *ProjectConfigResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_config"
}

const projectConfigMarkdownDescription = `
Configures an Ory Network project's settings.

This resource manages the configuration of an Ory Network project, including authentication methods,
password policies, session settings, CORS, and more.

## Example Usage

` + "```hcl" + `
resource "ory_project_config" "main" {
  cors_enabled                                            = true
  cors_origins                                            = ["https://app.example.com"]
  selfservice_methods_password_config_min_password_length = 10
  session_lifespan                                        = "720h" # 30 days
}
` + "```" + `

## Import

Import using the project ID:

` + "```shell" + `
terraform import ory_project_config.main <project-id>
` + "```" + `

Either form leaves cors_enabled null unless it is selected. Its provider default of false then applies on the next plan, and applying that plan disables public CORS on a project that has it enabled. Set cors_enabled in your configuration, or select it on import. The provider warns about this on import; the field-selection form only does so when public CORS is currently enabled.

### Import selected settings without an apply

A project-ID-only import leaves configuration fields unset. To read existing values into state during import, append a comma-separated list of attributes:

` + "`" + `` + "`" + `` + "`" + `shell
terraform import ory_project_config.main '<project-id>:session_lifespan,cors_enabled'
` + "`" + `` + "`" + `` + "`" + `

Declare the selected attributes with their current live values:

` + "`" + `` + "`" + `` + "`" + `hcl
resource "ory_project_config" "main" {
  project_id       = "<project-id>"
  session_lifespan = "20m0s"
  cors_enabled     = false
}
` + "`" + `` + "`" + `` + "`" + `

Only the listed fields enter state. Import uses reads only. An unset or unreadable selected value fails the whole import.

Select readable, non-sensitive strings, booleans, integers, lists of strings, or maps of strings, including the hook toggles such as ` + "`" + `selfservice_flows_registration_after_password_hook_session` + "`" + `, which read as true when the hook is present and false when it is absent. Nested objects, secrets, allowed_return_urls, and the courier HTTP request body are not supported by this import form. The server appends its own entries to allowed_return_urls and the provider filters them against your configuration, so there is no live baseline to adopt. The courier body reader returns a storage URL without recovering the inline payload.

Run a normal plan after import. It can still propose changes for configured fields omitted from the selection, provider defaults, or differences from the live values. Import does not improve the resource's existing drift coverage.

### Avoiding "Forces Replacement" After Import

After importing, if Terraform shows ` + "`project_id forces replacement`" + `, ensure your configuration matches:

**Option 1: Explicit project_id**
` + "```hcl" + `
resource "ory_project_config" "main" {
  project_id = "the-exact-project-id-you-imported"
  # ... other settings
}
` + "```" + `

**Option 2: Use provider default** (recommended)
` + "```hcl" + `
provider "ory" {
  project_id = "the-exact-project-id-you-imported"
}

resource "ory_project_config" "main" {
  # project_id inherits from provider
  # ... other settings
}
` + "```" + `

## Notes

- Project config cannot be deleted - it always exists for a project
- Deleting this resource from Terraform state does not reset the project configuration
- The ` + "`project_id`" + ` attribute forces replacement if changed (you cannot move config to a different project)
`

func (r *ProjectConfigResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	// Start with generated simple attributes
	attrs := simpleSchemaAttributes()

	// Add custom/complex attributes that can't be generated
	attrs["id"] = schema.StringAttribute{
		Description: "Resource ID (same as project_id).",
		Computed:    true,
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.UseStateForUnknown(),
		},
	}
	attrs["project_id"] = schema.StringAttribute{
		Description: "Project ID to configure. If not set, uses provider's project_id.",
		Optional:    true,
		Computed:    true,
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.UseStateForUnknown(),
			stringplanmodifier.RequiresReplace(),
		},
	}
	// Write-only companions for smtp_connection_uri (Terraform 1.11+ write-only
	// arguments). These are hand-written rather than codegen'd because write-only
	// values must be read from the configuration (req.Config) at apply time, not
	// from the plan model the codegen patch tables iterate over.
	attrs["smtp_connection_uri_wo"] = schema.StringAttribute{
		Description: "Write-only equivalent of smtp_connection_uri (Terraform 1.11+ write-only argument): the SMTP connection URI is sent to Ory but never stored in Terraform state or plan. Use this to source the value from an ephemeral resource such as a Vault secret. Because write-only values are not persisted, Terraform cannot detect when the value changes on its own — change smtp_connection_uri_wo_version to rotate it. Mutually exclusive with smtp_connection_uri.",
		Optional:    true,
		WriteOnly:   true,
		Sensitive:   true,
		Validators: []validator.String{
			stringvalidator.ConflictsWith(path.MatchRoot("smtp_connection_uri")),
		},
	}
	attrs["smtp_connection_uri_wo_version"] = schema.StringAttribute{
		Description: "Version trigger for smtp_connection_uri_wo. Change this value whenever the write-only smtp_connection_uri_wo changes so Terraform sends the new value to Ory (write-only values are not stored in state and cannot be diffed). Has no effect unless smtp_connection_uri_wo is set.",
		Optional:    true,
		Validators: []validator.String{
			stringvalidator.AlsoRequires(path.MatchRoot("smtp_connection_uri_wo")),
		},
	}

	// --- Hand-written attributes (not in mappings.yaml) ---
	// These require custom logic that the codegen can't express:
	//   CORS (4):                   project-level /cors_* paths (not /services/*/config/)
	//   keto_namespaces:            transforms name list to [{name,id}] objects
	//   default_return_url:         remove-on-empty (empty string sends "remove" patch)
	//   allowed_return_urls:        remove-on-empty (empty list sends "remove" patch)
	//   mfa_enforcement:            maps string to AAL enum
	//   session_tokenizer_templates: nested object schema
	//   session_whoami_rules:       ordered list of nested objects
	//   courier_channels:           nested objects with sub-config
	//   courier_http_request_config: nested object (url/method/headers/body/auth)
	//   account_experience images (4): data URI upload + storage-URL drift detection

	for name, attr := range accountExperienceImageSchemaAttrs() {
		attrs[name] = attr
	}

	attrs["keto_namespaces"] = schema.ListAttribute{
		Description: "List of Keto namespace names to configure for Ory Permissions. " +
			"Namespaces define the types of resources in your permission model (e.g., 'documents', 'folders'). " +
			"Each namespace name must be unique.",
		Optional:    true,
		ElementType: types.StringType,
	}
	attrs["cors_enabled"] = schema.BoolAttribute{
		Description: "Enable CORS for the public API.",
		Optional:    true,
		Computed:    true,
		Default:     booldefault.StaticBool(false),
	}
	attrs["cors_origins"] = schema.ListAttribute{
		Description: "Allowed CORS origins.",
		Optional:    true,
		ElementType: types.StringType,
	}
	attrs["cors_admin_enabled"] = schema.BoolAttribute{
		Description: "Enable CORS for the admin API.",
		Optional:    true,
	}
	attrs["cors_admin_origins"] = schema.ListAttribute{
		Description: "Allowed CORS origins for the admin API.",
		Optional:    true,
		ElementType: types.StringType,
	}
	attrs["default_return_url"] = schema.StringAttribute{
		Description: "Default URL to redirect after flows.",
		Optional:    true,
	}
	attrs["allowed_return_urls"] = schema.ListAttribute{
		Description: "List of allowed return URLs.",
		Optional:    true,
		ElementType: types.StringType,
	}
	attrs["mfa_enforcement"] = schema.StringAttribute{
		Description: "MFA enforcement level: 'none', 'optional', or 'required'.",
		Optional:    true,
	}

	// Session Tokenizer Templates
	attrs["session_tokenizer_templates"] = schema.MapNestedAttribute{
		Description: "JWT tokenizer templates for the /sessions/whoami endpoint. " +
			"Each key is a template name, and the value configures how JWTs are generated.",
		Optional: true,
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				"ttl": schema.StringAttribute{
					Description: "Token time-to-live duration (e.g., '1h', '30m'). Default: '1m'.",
					Optional:    true,
					Validators: []validator.String{
						stringvalidator.RegexMatches(
							regexp.MustCompile(`^[0-9]+(ns|us|ms|s|m|h)$`),
							"must be a valid Go duration (e.g., '1h', '30m', '10s')",
						),
					},
				},
				"jwks_url": schema.StringAttribute{
					Description: "JWKS URL for signing tokens. Must use base64:// scheme (e.g., 'base64://eyJrZXlzIjpbXX0='). " +
						"The JWKS holds the private signing key, and Terraform stores this value in state and plan files. " +
						"Set exactly one of jwks_url or jwks_url_wo.",
					Optional:  true,
					Sensitive: true,
					Validators: []validator.String{
						base64JWKSValidator{},
						stringvalidator.ExactlyOneOf(path.MatchRelative().AtParent().AtName("jwks_url"), path.MatchRelative().AtParent().AtName("jwks_url_wo")),
					},
				},
				// Write-only companions for jwks_url. They need Terraform 1.11 or
				// later. Create and Update read jwks_url_wo from req.Config in
				// addWriteOnlyTokenizerKeys.
				"jwks_url_wo": schema.StringAttribute{
					Description: "Write-only equivalent of jwks_url. Requires Terraform 1.11 or later. " +
						"The provider sends the JWKS to Ory, and Terraform never stores it in state or plan files. Must use base64:// scheme. " +
						"Terraform cannot detect changes to a write-only value, so change jwks_url_wo_version to send a new key. " +
						"Set exactly one of jwks_url or jwks_url_wo.",
					Optional:   true,
					WriteOnly:  true,
					Sensitive:  true,
					Validators: []validator.String{base64JWKSValidator{}},
				},
				"jwks_url_wo_version": schema.StringAttribute{
					Description: "Version trigger for jwks_url_wo. Change this value when jwks_url_wo changes, so Terraform sends the new key to Ory. Requires jwks_url_wo.",
					Optional:    true,
					Validators: []validator.String{
						stringvalidator.AlsoRequires(path.MatchRelative().AtParent().AtName("jwks_url_wo")),
					},
				},
				"claims_mapper_url": schema.StringAttribute{
					Description: "Jsonnet claims mapper URL. Supports base64:// and https:// schemes.",
					Optional:    true,
				},
				"subject_source": schema.StringAttribute{
					Description: "Subject source for the JWT: 'id' (default) or 'external_id'.",
					Optional:    true,
					Validators: []validator.String{
						stringvalidator.OneOf("id", "external_id"),
					},
				},
			},
		},
	}

	// Session risk rules: session.whoami.rules, kratos_session_whoami_rules in
	// the normalized API. The validators mirror the Kratos config schema.
	attrs["session_whoami_rules"] = schema.ListNestedAttribute{
		Description: "Session risk rules. Ory evaluates every rule when it checks a session, for example on `/sessions/whoami`. " +
			"When several rules match, the strongest action wins. Takes up to 5 rules. " +
			"Requires the `kratos_session_risk_rules` feature of the Enterprise plan. " +
			"Set to `[]` to remove all rules. Removing the attribute stops managing the rules and leaves them in place.",
		Optional: true,
		Validators: []validator.List{
			listvalidator.SizeAtMost(5),
		},
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				"id": schema.StringAttribute{
					Description: "The rule ID. Ory uses it in logs, events, and error messages. " +
						"Use 1 to 64 lowercase letters, digits, hyphens, and underscores, and start with a letter or digit. Each rule needs a unique ID.",
					Required: true,
					Validators: []validator.String{
						stringvalidator.RegexMatches(
							regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`),
							"must be 1 to 64 lowercase letters, digits, hyphens, or underscores, starting with a letter or digit",
						),
					},
				},
				"condition": schema.StringAttribute{
					Description: "A CEL expression over `session` and `request` that evaluates to a bool, for example `'ory:vpn' in request.ip_labels`. " +
						"Use 1 to 512 characters. Ory compiles the expression on apply and rejects an invalid one.",
					Required: true,
					Validators: []validator.String{
						stringvalidator.UTF8LengthBetween(1, 512),
					},
				},
				"action": schema.StringAttribute{
					Description: "The action when the condition matches. `require_aal2` requires a second factor for the rest of the session. `revoke` revokes the session.",
					Required:    true,
					Validators: []validator.String{
						stringvalidator.OneOf("require_aal2", "revoke"),
					},
				},
			},
		},
	}

	// show_verification_ui hooks: toggle the show_verification_ui hook in
	// flow-specific hook arrays. The Ory API stores these as a list of
	// {"hook": "..."} objects, so the provider performs a read-modify-write
	// to preserve any other hooks (for example, `session` or `organization`).
	attrs["selfservice_flows_registration_after_password_hook_show_verification_ui"] = schema.BoolAttribute{
		Description: "Enable the `show_verification_ui` hook after a successful password registration. " +
			"When true, users are redirected to the verification UI after registering with email + password. " +
			"Existing hooks at this path (e.g., `session`, `organization`) are preserved.",
		Optional: true,
	}
	attrs["selfservice_flows_registration_after_oidc_hook_show_verification_ui"] = schema.BoolAttribute{
		Description: "Enable the `show_verification_ui` hook after a successful OIDC (social) registration. " +
			"When true, users are redirected to the verification UI after registering via a social provider. " +
			"Existing hooks at this path (e.g., `session`, `organization`) are preserved.",
		Optional: true,
	}
	attrs["selfservice_flows_registration_after_passkey_hook_show_verification_ui"] = schema.BoolAttribute{
		Description: "Enable the `show_verification_ui` hook after a successful passkey registration. " +
			"When true, users are redirected to the verification UI after registering with a passkey. " +
			"Ory always signs users in after a passkey registration, so the `session` hook at this path is preserved.",
		Optional: true,
	}
	attrs["selfservice_flows_registration_after_webauthn_hook_show_verification_ui"] = schema.BoolAttribute{
		Description: "Enable the `show_verification_ui` hook after a successful WebAuthn registration. " +
			"When true, users are redirected to the verification UI after registering with a passwordless WebAuthn credential. " +
			"Mirrors the Ory Console \"Show verification screen after WebAuthN registration\" toggle. " +
			"Existing hooks at this path, such as `session`, are preserved.",
		Optional: true,
	}
	attrs["selfservice_flows_settings_after_profile_hook_show_verification_ui"] = schema.BoolAttribute{
		Description: "Enable the `show_verification_ui` hook after a successful profile settings update. " +
			"When true, users are redirected to the verification UI after updating their profile (e.g., changing their email). " +
			"Existing hooks at this path (e.g., `organization`) are preserved.",
		Optional: true,
	}

	// OAuth2 Token Hook Authentication
	// The Ory API stores oauth2.token_hook as an object {url, auth} where auth
	// describes how Ory authenticates with the configured webhook. Currently
	// the API only supports api_key authentication (header or cookie).
	attrs["oauth2_token_hook_auth"] = schema.SingleNestedAttribute{
		Description: "Authentication configuration for the OAuth2 token hook (see `oauth2_token_hook`). " +
			"Currently only `api_key` authentication is supported.",
		Optional: true,
		Attributes: map[string]schema.Attribute{
			"type": schema.StringAttribute{
				Description: "Authentication type. Currently only `api_key` is supported.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("api_key"),
				},
			},
			"name": schema.StringAttribute{
				Description: "Header or cookie name carrying the API key (e.g. `X-Api-Key`).",
				Required:    true,
			},
			"value": schema.StringAttribute{
				Description: "API key value sent to the token hook.",
				Required:    true,
				Sensitive:   true,
			},
			"in": schema.StringAttribute{
				Description: "Where to send the API key: `header` or `cookie`.",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("header", "cookie"),
				},
			},
		},
	}

	// session hook: mirrors the Ory Console "Enable sign in after registration"
	// toggle. OIDC, WebAuthn and Passkey flows always issue a session on
	// registration, so the console only exposes this for the password flow.
	attrs["selfservice_flows_registration_after_password_hook_session"] = schema.BoolAttribute{
		Description: "Enable the `session` hook after a successful password registration, " +
			"automatically signing the user in. Mirrors the Ory Console " +
			"\"Enable sign in after registration\" toggle. " +
			"Existing hooks at this path (e.g., `organization`) are preserved.",
		Optional: true,
	}

	// Email verification hooks: the three toggles on the Ory Console
	// "Email verification" page. Like the hooks above, each one is an entry in
	// a flow's hooks array rather than a scalar config property.
	attrs["selfservice_flows_login_after_password_hook_require_verified_address"] = schema.BoolAttribute{
		Description: "Enable the `require_verified_address` hook after a password login, " +
			"blocking sign-in until the identity has a verified address. Mirrors the Ory Console " +
			"\"Require verified address for login\" toggle. " +
			"Use `feature_flags_legacy_require_verified_login_error` to control how the failure is " +
			"reported, not whether the check runs. " +
			"Existing hooks at this path (e.g., `organization`) are preserved.",
		Optional: true,
	}
	attrs["selfservice_flows_login_after_oidc_hook_require_verified_address"] = schema.BoolAttribute{
		Description: "Enable the `require_verified_address` hook after an OIDC (social) login, " +
			"blocking sign-in until the identity has a verified address. The Ory Console " +
			"\"Require verified address for login\" toggle only writes the password flow, so set this " +
			"attribute as well to cover social logins. " +
			"Existing hooks at this path (e.g., `organization`) are preserved.",
		Optional: true,
	}
	attrs["selfservice_flows_login_after_passkey_hook_require_verified_address"] = schema.BoolAttribute{
		Description: "Enable the `require_verified_address` hook after a passkey login, " +
			"blocking sign-in until the identity has a verified address. The Ory Console " +
			"\"Require verified address for login\" toggle only writes the password flow, so set this " +
			"attribute as well to cover passkey logins. Keep " +
			"`feature_flags_legacy_require_verified_login_error` at false, its default: while it is true, " +
			"Ory runs the check for the password method only. " +
			"Existing hooks at this path, such as `organization`, are preserved.",
		Optional: true,
	}
	attrs["selfservice_flows_login_after_webauthn_hook_require_verified_address"] = schema.BoolAttribute{
		Description: "Enable the `require_verified_address` hook after a WebAuthn login, " +
			"blocking sign-in until the identity has a verified address. The Ory Console " +
			"\"Require verified address for login\" toggle only writes the password flow, so set this " +
			"attribute as well to cover passwordless WebAuthn logins. Keep " +
			"`feature_flags_legacy_require_verified_login_error` at false, its default: while it is true, " +
			"Ory runs the check for the password method only. " +
			"Existing hooks at this path, such as `organization`, are preserved.",
		Optional: true,
	}
	attrs["selfservice_flows_settings_after_profile_hook_verify_new_address"] = schema.BoolAttribute{
		Description: "Enable the `verify_new_address` hook after a profile settings update, " +
			"requiring verification of an address the user just added or changed. Mirrors the Ory Console " +
			"\"Verify new addresses\" toggle. Distinct from " +
			"`selfservice_flows_settings_after_profile_hook_show_verification_ui`, which only controls the " +
			"redirect to the verification UI. " +
			"Existing hooks at this path (e.g., `organization`) are preserved.",
		Optional: true,
	}
	attrs["selfservice_flows_settings_after_profile_hook_notify_previous_addresses"] = schema.BoolAttribute{
		Description: "Enable the `notify_previous_addresses` hook after a profile settings update, " +
			"emailing the identity's previous addresses when its verified addresses change. Mirrors the Ory Console " +
			"\"Notify previous addresses\" toggle. " +
			"Existing hooks at this path (e.g., `organization`) are preserved.",
		Optional: true,
	}
	attrs["selfservice_flows_settings_after_profile_hook_notify_previous_addresses_recipients"] = schema.StringAttribute{
		Description: "Which previous addresses the `notify_previous_addresses` hook notifies: " +
			"`removed` for addresses that no longer exist after the change, `all_verified` for every address " +
			"verified before the change, or `all` for every address on the identity before the change. " +
			"Requires `selfservice_flows_settings_after_profile_hook_notify_previous_addresses` to be set. " +
			"Leave this attribute out to let Ory apply its own default of `removed`. Note that removing it " +
			"after a scope was already applied stops managing the scope rather than resetting it.",
		Optional: true,
		Validators: []validator.String{
			stringvalidator.OneOf("removed", "all_verified", "all"),
			stringvalidator.AlsoRequires(path.MatchRoot("selfservice_flows_settings_after_profile_hook_notify_previous_addresses")),
		},
	}

	// Session revocation hooks: Ory Network adds both to new projects.
	// Projects created earlier have neither until they are turned on.
	attrs["selfservice_flows_settings_after_password_hook_revoke_active_sessions"] = schema.BoolAttribute{
		Description: "Enable the `revoke_active_sessions` hook after a password change in the settings flow. " +
			"The hook revokes all other sessions of the user, and the session that changed the password stays active. " +
			"Mirrors the Ory Console \"Revoke other sessions after password change\" toggle. " +
			"Ory Network enables this hook on new projects. " +
			"Existing hooks at this path, such as web hooks from `ory_action`, are preserved. " +
			"Ory runs the flow-wide `selfservice.flows.settings.after.hooks` only while this password list is empty, " +
			"so turning the hook on stops those flow-wide hooks after a password change.",
		Optional: true,
	}
	attrs["selfservice_flows_recovery_after_hook_revoke_active_sessions"] = schema.BoolAttribute{
		Description: "Enable the `revoke_active_sessions` hook after a successful account recovery. " +
			"The hook revokes all other sessions of the user, and the session that the recovery created stays active. " +
			"Mirrors the Ory Console \"Revoke other sessions after recovery\" toggle. " +
			"Ory Network enables this hook on new projects. " +
			"Existing hooks at this path, such as web hooks from `ory_action`, are preserved.",
		Optional: true,
	}

	// Courier HTTP Delivery
	attrs["courier_http_request_config"] = courierHTTPRequestConfigSchemaAttr(
		"HTTP request configuration for courier message delivery (used when courier_delivery_strategy is 'http').",
	)
	attrs["courier_channels"] = schema.ListNestedAttribute{
		Description: "Per-channel courier delivery configurations (e.g., SMS via Twilio). " +
			"Each channel overrides the default delivery for a specific message channel.",
		Optional: true,
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				"id": schema.StringAttribute{
					Description: "Channel identifier (e.g., 'sms').",
					Required:    true,
				},
				"request_config": courierHTTPRequestConfigSchemaAttr(
					"HTTP request configuration for this channel.",
				),
			},
		},
	}

	resp.Schema = schema.Schema{
		Description:         "Configures an Ory Network project's settings.",
		MarkdownDescription: projectConfigMarkdownDescription,
		Attributes:          attrs,
	}
}

func courierHTTPAuthSchemaAttrs() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"type": schema.StringAttribute{
			Description: "Authentication type: 'basic_auth' or 'api_key'.",
			Required:    true,
			Validators: []validator.String{
				stringvalidator.OneOf("basic_auth", "api_key"),
			},
		},
		"user": schema.StringAttribute{
			Description: "Username for basic_auth.",
			Optional:    true,
		},
		"password": schema.StringAttribute{
			Description: "Password for basic_auth.",
			Optional:    true,
			Sensitive:   true,
		},
		"name": schema.StringAttribute{
			Description: "Header/cookie/query parameter name for api_key auth.",
			Optional:    true,
		},
		"value": schema.StringAttribute{
			Description: "API key value for api_key auth.",
			Optional:    true,
			Sensitive:   true,
		},
		"in": schema.StringAttribute{
			Description: "Where to send the API key: 'header', 'cookie', or 'query'.",
			Optional:    true,
			Validators: []validator.String{
				stringvalidator.OneOf("header", "cookie", "query"),
			},
		},
	}
}

func courierHTTPRequestConfigSchemaAttr(description string) schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Description: description,
		Optional:    true,
		Attributes: map[string]schema.Attribute{
			"url": schema.StringAttribute{
				Description: "Target URL for the HTTP request.",
				Required:    true,
			},
			"method": schema.StringAttribute{
				Description: "HTTP method (e.g., 'POST', 'PUT').",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.OneOf("POST", "PUT", "PATCH", "GET"),
				},
			},
			"headers": schema.MapAttribute{
				Description: "Additional HTTP headers to include.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"body": schema.StringAttribute{
				Description: "Request body template. Supports base64:// scheme for Jsonnet templates.",
				Optional:    true,
			},
			"auth": schema.SingleNestedAttribute{
				Description: "Authentication configuration for the HTTP request.",
				Optional:    true,
				Attributes:  courierHTTPAuthSchemaAttrs(),
			},
		},
	}
}

func (r *ProjectConfigResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// appendWriteOnlySMTPPatch appends a patch for the SMTP connection URI when it is
// supplied via the write-only smtp_connection_uri_wo attribute. Write-only values
// live only in the configuration (nullified in the plan and state), so they are
// read from req.Config rather than the plan model that buildPatches iterates over,
// and are never written back into state. smtp_connection_uri and
// smtp_connection_uri_wo are mutually exclusive, so at most one patch targets the
// connection_uri path.
func (r *ProjectConfigResource) appendWriteOnlySMTPPatch(ctx context.Context, config tfsdk.Config, patches []ory.JsonPatch, diags *diag.Diagnostics) []ory.JsonPatch {
	var uriWO types.String
	diags.Append(config.GetAttribute(ctx, path.Root("smtp_connection_uri_wo"), &uriWO)...)
	if diags.HasError() || uriWO.IsNull() || uriWO.IsUnknown() {
		return patches
	}
	return append(patches, ory.JsonPatch{
		Op:    "replace",
		Path:  "/services/identity/config/courier/smtp/connection_uri",
		Value: uriWO.ValueString(),
	})
}

const tokenizerTemplatesPath = "/services/identity/config/session/whoami/tokenizer/templates"

// base64JWKSValidator requires the base64:// scheme on a tokenizer JWKS.
// stringvalidator.RegexMatches repeats the value in its error, and this value
// holds a private signing key, so the error names only the attribute.
type base64JWKSValidator struct{}

func (base64JWKSValidator) Description(context.Context) string {
	return "must start with 'base64://'"
}

func (v base64JWKSValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v base64JWKSValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || strings.HasPrefix(req.ConfigValue.ValueString(), "base64://") {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid Attribute Value",
		fmt.Sprintf("Attribute %s %s. The value is not shown because it holds a private key.", req.Path, v.Description(ctx)))
}

// addWriteOnlyTokenizerKeys copies each template's jwks_url_wo from the
// configuration into the tokenizer templates patch. buildPatches builds that
// patch from the plan, where write-only values are null. The patch replaces the
// whole templates map, and the API rejects a template without a jwks_url, so
// the key goes out on every apply. It never reaches state.
func addWriteOnlyTokenizerKeys(ctx context.Context, config tfsdk.Config, patches []ory.JsonPatch, diags *diag.Diagnostics) {
	var configured types.Map
	diags.Append(config.GetAttribute(ctx, path.Root("session_tokenizer_templates"), &configured)...)
	if diags.HasError() || configured.IsNull() || configured.IsUnknown() {
		return
	}
	var templates map[string]SessionTokenizerTemplateModel
	diags.Append(configured.ElementsAs(ctx, &templates, false)...)
	if diags.HasError() {
		return
	}
	for _, p := range patches {
		entries, ok := p.Value.(map[string]interface{})
		if p.Path != tokenizerTemplatesPath || !ok {
			continue
		}
		for name, tmpl := range templates {
			entry, ok := entries[name].(map[string]interface{})
			if ok && !tmpl.JWKSURLWO.IsNull() && !tmpl.JWKSURLWO.IsUnknown() {
				entry["jwks_url"] = tmpl.JWKSURLWO.ValueString()
			}
		}
	}
}

// =============================================================================
// buildPatches — uses generated tables for simple attrs + custom logic
// =============================================================================

func (r *ProjectConfigResource) buildPatches(ctx context.Context, plan *ProjectConfigResourceModel) []ory.JsonPatch {
	var patches []ory.JsonPatch

	// --- Generated simple attribute patches ---
	for _, e := range simpleStringPatchEntries(plan) {
		field := e.Field
		if !field.IsNull() && !field.IsUnknown() {
			patches = append(patches, ory.JsonPatch{
				Op:    "replace",
				Path:  e.Path,
				Value: field.ValueString(),
			})
		}
	}
	for _, e := range simpleBoolPatchEntries(plan) {
		field := e.Field
		if !field.IsNull() && !field.IsUnknown() {
			var value interface{} = field.ValueBool()
			if e.Enum != nil {
				// The config key stores a string enum; a raw bool would be
				// accepted but normalized to the false variant.
				if field.ValueBool() {
					value = e.Enum.True
				} else {
					value = e.Enum.False
				}
			}
			patches = append(patches, ory.JsonPatch{
				Op:    "replace",
				Path:  e.Path,
				Value: value,
			})
		}
	}
	for _, e := range simpleInt64PatchEntries(plan) {
		field := e.Field
		if !field.IsNull() && !field.IsUnknown() {
			patches = append(patches, ory.JsonPatch{
				Op:    "replace",
				Path:  e.Path,
				Value: field.ValueInt64(),
			})
		}
	}
	for _, e := range simpleListStringPatchEntries(plan) {
		field := e.Field
		if !field.IsNull() && !field.IsUnknown() {
			var vals []string
			field.ElementsAs(ctx, &vals, false)
			patches = append(patches, ory.JsonPatch{
				Op:    "replace",
				Path:  e.Path,
				Value: vals,
			})
		}
	}
	for _, e := range simpleMapStringPatchEntries(plan) {
		field := e.Field
		if !field.IsNull() && !field.IsUnknown() {
			var vals map[string]string
			field.ElementsAs(ctx, &vals, false)
			patches = append(patches, ory.JsonPatch{
				Op:    "replace",
				Path:  e.Path,
				Value: vals,
			})
		}
	}

	// --- Custom patches for complex types ---

	// Account experience images (logo/favicon): stored at *_url config keys,
	// written as data URIs. See account_experience.go.
	patches = append(patches, accountExperienceImagePatches(plan)...)

	// Both OPL and the namespace list replace the same member. The schema
	// rejects configuring both, so at most one whole-member patch is sent.
	if !plan.KetoNamespaceConfiguration.IsNull() && !plan.KetoNamespaceConfiguration.IsUnknown() {
		patches = append(patches, ory.JsonPatch{
			Op:   "add",
			Path: "/services/permission/config/namespaces",
			Value: map[string]interface{}{
				"location": plan.KetoNamespaceConfiguration.ValueString(),
			},
		})
	} else if !plan.KetoNamespaces.IsNull() && !plan.KetoNamespaces.IsUnknown() {
		var namespaceNames []string
		plan.KetoNamespaces.ElementsAs(ctx, &namespaceNames, false)
		namespaces := make([]map[string]interface{}, len(namespaceNames))
		for i, name := range namespaceNames {
			namespaces[i] = map[string]interface{}{
				"name": name,
				"id":   i + 1,
			}
		}
		patches = append(patches, ory.JsonPatch{
			Op:    "add",
			Path:  "/services/permission/config/namespaces",
			Value: namespaces,
		})
	}

	// CORS
	if !plan.CorsEnabled.IsNull() && !plan.CorsEnabled.IsUnknown() {
		patches = append(patches, ory.JsonPatch{
			Op:    "replace",
			Path:  "/cors_public/enabled",
			Value: plan.CorsEnabled.ValueBool(),
		})
	}
	if !plan.CorsOrigins.IsNull() && !plan.CorsOrigins.IsUnknown() {
		var origins []string
		plan.CorsOrigins.ElementsAs(ctx, &origins, false)
		patches = append(patches, ory.JsonPatch{
			Op:    "replace",
			Path:  "/cors_public/origins",
			Value: origins,
		})
	}
	if !plan.CorsAdminEnabled.IsNull() && !plan.CorsAdminEnabled.IsUnknown() {
		patches = append(patches, ory.JsonPatch{
			Op:    "replace",
			Path:  "/cors_admin/enabled",
			Value: plan.CorsAdminEnabled.ValueBool(),
		})
	}
	if !plan.CorsAdminOrigins.IsNull() && !plan.CorsAdminOrigins.IsUnknown() {
		var origins []string
		plan.CorsAdminOrigins.ElementsAs(ctx, &origins, false)
		patches = append(patches, ory.JsonPatch{
			Op:    "replace",
			Path:  "/cors_admin/origins",
			Value: origins,
		})
	}

	// URLs with remove-on-empty semantics
	if !plan.DefaultReturnURL.IsNull() && !plan.DefaultReturnURL.IsUnknown() {
		if plan.DefaultReturnURL.ValueString() == "" {
			patches = append(patches, ory.JsonPatch{
				Op:   "remove",
				Path: "/services/identity/config/selfservice/default_browser_return_url",
			})
		} else {
			patches = append(patches, ory.JsonPatch{
				Op:    "replace",
				Path:  "/services/identity/config/selfservice/default_browser_return_url",
				Value: plan.DefaultReturnURL.ValueString(),
			})
		}
	}
	if !plan.AllowedReturnURLs.IsNull() && !plan.AllowedReturnURLs.IsUnknown() {
		var urls []string
		plan.AllowedReturnURLs.ElementsAs(ctx, &urls, false)
		if len(urls) == 0 {
			patches = append(patches, ory.JsonPatch{
				Op:   "remove",
				Path: "/services/identity/config/selfservice/allowed_return_urls",
			})
		} else {
			patches = append(patches, ory.JsonPatch{
				Op:    "replace",
				Path:  "/services/identity/config/selfservice/allowed_return_urls",
				Value: urls,
			})
		}
	}

	// MFA enforcement (special mapping)
	if !plan.MFAEnforcement.IsNull() && !plan.MFAEnforcement.IsUnknown() {
		enforcement := plan.MFAEnforcement.ValueString()
		if enforcement == "required" {
			patches = append(patches, ory.JsonPatch{
				Op:    "replace",
				Path:  "/services/identity/config/selfservice/flows/settings/required_aal",
				Value: "aal2",
			})
		}
	}

	// Session Tokenizer Templates
	if !plan.SessionTokenizerTemplates.IsNull() && !plan.SessionTokenizerTemplates.IsUnknown() {
		var templates map[string]SessionTokenizerTemplateModel
		plan.SessionTokenizerTemplates.ElementsAs(ctx, &templates, false)
		templatesMap := make(map[string]interface{}, len(templates))
		for name, tmpl := range templates {
			entry := map[string]interface{}{}
			if !tmpl.TTL.IsNull() && !tmpl.TTL.IsUnknown() {
				entry["ttl"] = tmpl.TTL.ValueString()
			}
			if !tmpl.JWKSURL.IsNull() && !tmpl.JWKSURL.IsUnknown() {
				entry["jwks_url"] = tmpl.JWKSURL.ValueString()
			}
			if !tmpl.ClaimsMapperURL.IsNull() && !tmpl.ClaimsMapperURL.IsUnknown() {
				entry["claims_mapper_url"] = tmpl.ClaimsMapperURL.ValueString()
			}
			if !tmpl.SubjectSource.IsNull() && !tmpl.SubjectSource.IsUnknown() {
				entry["subject_source"] = tmpl.SubjectSource.ValueString()
			}
			templatesMap[name] = entry
		}
		patches = append(patches, ory.JsonPatch{
			Op:    "add",
			Path:  tokenizerTemplatesPath,
			Value: templatesMap,
		})
	}

	// Session risk rules: the configured list replaces the stored one in order.
	// "add" works whether or not the key exists, and the API drops an empty
	// list, which removes every rule.
	if !plan.SessionWhoamiRules.IsNull() && !plan.SessionWhoamiRules.IsUnknown() {
		var rules []SessionWhoamiRuleModel
		plan.SessionWhoamiRules.ElementsAs(ctx, &rules, false)
		value := make([]map[string]interface{}, 0, len(rules))
		for _, rule := range rules {
			value = append(value, map[string]interface{}{
				"id":        rule.ID.ValueString(),
				"condition": rule.Condition.ValueString(),
				"action":    rule.Action.ValueString(),
			})
		}
		patches = append(patches, ory.JsonPatch{
			Op:    "add",
			Path:  "/services/identity/config/session/whoami/rules",
			Value: value,
		})
	}

	// OAuth2 Token Hook Auth — replaces /oauth2/token_hook/auth with the
	// nested {type, config: {...}} structure expected by the API.
	if !plan.OAuth2TokenHookAuth.IsNull() && !plan.OAuth2TokenHookAuth.IsUnknown() {
		var auth OAuth2TokenHookAuthModel
		plan.OAuth2TokenHookAuth.As(ctx, &auth, basetypes.ObjectAsOptions{})
		patches = append(patches, ory.JsonPatch{
			Op:    "replace",
			Path:  "/services/oauth2/config/oauth2/token_hook/auth",
			Value: buildOAuth2TokenHookAuthMap(&auth),
		})
	}

	// Courier HTTP Request Config
	if !plan.CourierHTTPRequestConfig.IsNull() && !plan.CourierHTTPRequestConfig.IsUnknown() {
		var reqConfig CourierHTTPRequestConfigModel
		plan.CourierHTTPRequestConfig.As(ctx, &reqConfig, basetypes.ObjectAsOptions{})
		patches = append(patches, ory.JsonPatch{
			Op:    "replace",
			Path:  "/services/identity/config/courier/http/request_config",
			Value: buildHTTPRequestConfigMap(ctx, &reqConfig),
		})
	}

	// Courier Channels
	if !plan.CourierChannels.IsNull() && !plan.CourierChannels.IsUnknown() {
		var channels []CourierChannelModel
		plan.CourierChannels.ElementsAs(ctx, &channels, false)
		channelsList := make([]map[string]interface{}, 0, len(channels))
		for _, ch := range channels {
			chMap := map[string]interface{}{
				"id": ch.ID.ValueString(),
			}
			if !ch.RequestConfig.IsNull() && !ch.RequestConfig.IsUnknown() {
				var reqConfig CourierHTTPRequestConfigModel
				ch.RequestConfig.As(ctx, &reqConfig, basetypes.ObjectAsOptions{})
				chMap["request_config"] = buildHTTPRequestConfigMap(ctx, &reqConfig)
			}
			channelsList = append(channelsList, chMap)
		}
		patches = append(patches, ory.JsonPatch{
			Op:    "replace",
			Path:  "/services/identity/config/courier/channels",
			Value: channelsList,
		})
	}

	return patches
}

// hookEntry describes one boolean hook attribute: the field on the model, the
// identity-config path whose hooks array it controls, the hook name within
// that array, and a setter that writes the read-back value into state.
//
// Most hooks are bare `{"hook": "<name>"}` entries. A hook that carries
// settings also populates Config and SetConfig, which write and read back the
// entry's "config" object.
type hookEntry struct {
	Field    types.Bool
	PathKeys []string // path under /services/identity/config, ending at the parent of "hooks"
	HookName string
	Set      func(state *ProjectConfigResourceModel, value types.Bool)

	// Config is written under the hook entry's "config" key. A nil or empty
	// map leaves whatever config the hook already has untouched, matching how
	// the rest of the resource treats unconfigured attributes.
	Config map[string]interface{}
	// SetConfig writes a config object read back from the API into state. Nil
	// for hooks that carry no config.
	SetConfig func(state *ProjectConfigResourceModel, config map[string]interface{})
}

// The order of this slice is part of the provider's contract: Kratos runs a
// flow's hooks in list order, and buildHookPatches prepends each hook as it is
// added, so entries sharing a path end up in reverse order of their appearance
// here. See TestBuildHookPatches_MergedProfileHookOrderIsStable.
//
// hookEntries returns every hook attribute the provider exposes. Adding a new
// hook toggle is a matter of appending one entry here, declaring the model
// field, and registering the schema attribute.
// buildRevisionPatches returns the JSON Patch operations that must target the
// normalized project revision endpoint instead of the project document. These
// attributes are top-level revision columns (see revisionBoolPatchEntries); a
// document patch cannot reach them.
func buildRevisionPatches(plan *ProjectConfigResourceModel) []ory.JsonPatch {
	var patches []ory.JsonPatch
	for _, e := range revisionBoolPatchEntries(plan) {
		if !e.Field.IsNull() && !e.Field.IsUnknown() {
			patches = append(patches, ory.JsonPatch{
				Op:    "replace",
				Path:  e.Path,
				Value: e.Field.ValueBool(),
			})
		}
	}
	return patches
}

// applyRevisionPatches applies the revision-level patches for the plan, if
// any. It runs after the document patch so the patch lands on the revision
// that patch created.
func (r *ProjectConfigResource) applyRevisionPatches(ctx context.Context, projectID string, plan *ProjectConfigResourceModel, diags *diag.Diagnostics) {
	patches := buildRevisionPatches(plan)
	if len(patches) == 0 {
		return
	}
	if err := r.client.PatchProjectRevision(ctx, projectID, patches); err != nil {
		diags.AddError("Error Applying Project Revision Config", err.Error())
	}
}

// readRevisionProperties refreshes attributes that live on the normalized
// project revision rather than in the project document (see
// revisionBoolReadEntries). The extra API call is made only when state tracks
// at least one such attribute. A failed fetch keeps the state values: a
// transient read error must not null tracked attributes into phantom drift.
func (r *ProjectConfigResource) readRevisionProperties(ctx context.Context, projectID string, state *ProjectConfigResourceModel) {
	entries := revisionBoolReadEntries(state)
	tracked := false
	for _, e := range entries {
		if !e.Field.IsNull() {
			tracked = true
			break
		}
	}
	if !tracked {
		return
	}

	revision, err := r.client.GetProjectNormalizedRevision(ctx, projectID)
	if err != nil {
		tflog.Warn(ctx, "Could not read normalized project revision; keeping state values", map[string]interface{}{
			"project_id": projectID,
			"error":      err.Error(),
		})
		return
	}
	for _, e := range entries {
		if e.Field.IsNull() {
			continue
		}
		if v, ok := getNestedBool(revision, e.Keys...); ok {
			*e.Field = types.BoolValue(v)
		} else {
			*e.Field = types.BoolNull()
		}
	}
}

func hookEntries(plan *ProjectConfigResourceModel) []hookEntry {
	return []hookEntry{
		{
			Field:    plan.SelfserviceFlowsRegistrationAfterPasswordHookShowVerificationUI,
			PathKeys: []string{"selfservice", "flows", "registration", "after", "password"},
			HookName: "show_verification_ui",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsRegistrationAfterPasswordHookShowVerificationUI = v
			},
		},
		{
			Field:    plan.SelfserviceFlowsRegistrationAfterOIDCHookShowVerificationUI,
			PathKeys: []string{"selfservice", "flows", "registration", "after", "oidc"},
			HookName: "show_verification_ui",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsRegistrationAfterOIDCHookShowVerificationUI = v
			},
		},
		{
			Field:    plan.SelfserviceFlowsRegistrationAfterPasskeyHookShowVerificationUI,
			PathKeys: []string{"selfservice", "flows", "registration", "after", "passkey"},
			HookName: "show_verification_ui",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsRegistrationAfterPasskeyHookShowVerificationUI = v
			},
		},
		{
			Field:    plan.SelfserviceFlowsRegistrationAfterWebAuthnHookShowVerificationUI,
			PathKeys: []string{"selfservice", "flows", "registration", "after", "webauthn"},
			HookName: "show_verification_ui",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsRegistrationAfterWebAuthnHookShowVerificationUI = v
			},
		},
		{
			Field:    plan.SelfserviceFlowsSettingsAfterProfileHookShowVerificationUI,
			PathKeys: []string{"selfservice", "flows", "settings", "after", "profile"},
			HookName: "show_verification_ui",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsSettingsAfterProfileHookShowVerificationUI = v
			},
		},
		{
			Field:    plan.SelfserviceFlowsRegistrationAfterPasswordHookSession,
			PathKeys: []string{"selfservice", "flows", "registration", "after", "password"},
			HookName: "session",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsRegistrationAfterPasswordHookSession = v
			},
		},
		{
			// The Ory Console writes this hook to the password login flow only.
			// The config schema also allows it on the OIDC flow, exposed below.
			Field:    plan.SelfserviceFlowsLoginAfterPasswordHookRequireVerifiedAddress,
			PathKeys: []string{"selfservice", "flows", "login", "after", "password"},
			HookName: "require_verified_address",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsLoginAfterPasswordHookRequireVerifiedAddress = v
			},
		},
		{
			Field:    plan.SelfserviceFlowsLoginAfterOIDCHookRequireVerifiedAddress,
			PathKeys: []string{"selfservice", "flows", "login", "after", "oidc"},
			HookName: "require_verified_address",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsLoginAfterOIDCHookRequireVerifiedAddress = v
			},
		},
		{
			Field:    plan.SelfserviceFlowsLoginAfterPasskeyHookRequireVerifiedAddress,
			PathKeys: []string{"selfservice", "flows", "login", "after", "passkey"},
			HookName: "require_verified_address",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsLoginAfterPasskeyHookRequireVerifiedAddress = v
			},
		},
		{
			Field:    plan.SelfserviceFlowsLoginAfterWebAuthnHookRequireVerifiedAddress,
			PathKeys: []string{"selfservice", "flows", "login", "after", "webauthn"},
			HookName: "require_verified_address",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsLoginAfterWebAuthnHookRequireVerifiedAddress = v
			},
		},
		{
			Field:    plan.SelfserviceFlowsSettingsAfterProfileHookVerifyNewAddress,
			PathKeys: []string{"selfservice", "flows", "settings", "after", "profile"},
			HookName: "verify_new_address",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsSettingsAfterProfileHookVerifyNewAddress = v
			},
		},
		{
			Field:    plan.SelfserviceFlowsSettingsAfterProfileHookNotifyPreviousAddresses,
			PathKeys: []string{"selfservice", "flows", "settings", "after", "profile"},
			HookName: "notify_previous_addresses",
			Config:   notifyPreviousAddressesConfig(plan),
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsSettingsAfterProfileHookNotifyPreviousAddresses = v
			},
			SetConfig: func(s *ProjectConfigResourceModel, config map[string]interface{}) {
				// Only refresh a recipient scope the practitioner tracks, so an
				// unset attribute does not start showing drift.
				if s.SelfserviceFlowsSettingsAfterProfileHookNotifyPreviousAddressesRecipients.IsNull() {
					return
				}
				recipients, _ := config["recipients"].(string)
				if recipients == "" {
					// The hook is present without an explicit scope, so Ory
					// applies its default.
					recipients = notifyPreviousAddressesDefaultRecipients
				}
				s.SelfserviceFlowsSettingsAfterProfileHookNotifyPreviousAddressesRecipients = types.StringValue(recipients)
			},
		},
		{
			Field:    plan.SelfserviceFlowsSettingsAfterPasswordHookRevokeActiveSessions,
			PathKeys: []string{"selfservice", "flows", "settings", "after", "password"},
			HookName: "revoke_active_sessions",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsSettingsAfterPasswordHookRevokeActiveSessions = v
			},
		},
		{
			// The recovery flow has no per-method hook lists.
			Field:    plan.SelfserviceFlowsRecoveryAfterHookRevokeActiveSessions,
			PathKeys: []string{"selfservice", "flows", "recovery", "after"},
			HookName: "revoke_active_sessions",
			Set: func(s *ProjectConfigResourceModel, v types.Bool) {
				s.SelfserviceFlowsRecoveryAfterHookRevokeActiveSessions = v
			},
		},
	}
}

// notifyPreviousAddressesDefaultRecipients is the recipient scope Ory applies
// when the notify_previous_addresses hook carries no config.
const notifyPreviousAddressesDefaultRecipients = "removed"

// projectStateDeleted is the state Ory reports for a project that has been
// deleted. The delete is soft: the project keeps answering GetProject with 200
// and this state, rather than starting to 404.
const projectStateDeleted = "deleted"

// notifyPreviousAddressesConfig builds the config object for the
// notify_previous_addresses hook entry, or nil when no scope is configured.
func notifyPreviousAddressesConfig(plan *ProjectConfigResourceModel) map[string]interface{} {
	recipients := plan.SelfserviceFlowsSettingsAfterProfileHookNotifyPreviousAddressesRecipients
	if recipients.IsNull() || recipients.IsUnknown() {
		return nil
	}
	return map[string]interface{}{"recipients": recipients.ValueString()}
}

// buildHookPatches reconciles every configured hook attribute by merging the
// desired state with whatever hooks already exist on the project (for example
// `organization`, which the Ory Console adds by default and that we must
// preserve).
//
// When currentProject is nil, no merge target is available and the function
// returns an empty patch list.
func buildHookPatches(plan *ProjectConfigResourceModel, currentProject *ory.Project) []ory.JsonPatch {
	var patches []ory.JsonPatch
	if currentProject == nil || currentProject.Services.Identity == nil {
		return patches
	}
	identityConfig := currentProject.Services.Identity.Config

	// Multiple entries can share the same hooks-array path (e.g. the password
	// registration flow has both show_verification_ui and session toggles).
	// We accumulate per-path edits in order, then emit one patch per path so
	// the final array reflects all toggles consistently.
	type accum struct {
		pathKeys []string
		hooks    []map[string]interface{}
	}
	accumulators := map[string]*accum{}
	order := []string{}

	for _, e := range hookEntries(plan) {
		if e.Field.IsNull() || e.Field.IsUnknown() {
			continue
		}
		pathKey := strings.Join(e.PathKeys, "/")
		acc, ok := accumulators[pathKey]
		if !ok {
			// An unreadable list is replaced wholesale; the API never
			// stores one, so there is nothing to preserve in it.
			hooks, _ := readHookList(identityConfig, e.PathKeys)
			acc = &accum{
				pathKeys: e.PathKeys,
				hooks:    hooks,
			}
			accumulators[pathKey] = acc
			order = append(order, pathKey)
		}
		acc.hooks = setHookPresent(acc.hooks, e.HookName, e.Field.ValueBool(), e.Config)
	}

	for _, pathKey := range order {
		acc := accumulators[pathKey]
		patches = append(patches, ory.JsonPatch{
			Op:    "replace",
			Path:  "/services/identity/config/" + pathKey + "/hooks",
			Value: acc.hooks,
		})
	}
	return patches
}

// readHookList extracts the hooks list at the given path from the identity
// config map. A missing path or array reads as an empty list. The second
// result is false when the path holds a value that is not a list: nothing
// can be read from it, and callers must not mistake that for "no hooks".
func readHookList(identityConfig map[string]interface{}, pathKeys []string) ([]map[string]interface{}, bool) {
	keys := append([]string{}, pathKeys...)
	keys = append(keys, "hooks")
	raw := getNestedValue(identityConfig, keys...)
	if raw == nil {
		return nil, true
	}
	arr, ok := raw.([]interface{})
	if !ok {
		return nil, false
	}
	hooks := make([]map[string]interface{}, 0, len(arr))
	for _, item := range arr {
		if m, ok := item.(map[string]interface{}); ok {
			hooks = append(hooks, m)
		}
	}
	return hooks, true
}

// setHookPresent returns a copy of hooks with the given hook name either
// prepended (if present == true and missing) or removed (if present == false).
// A prepended hook goes after a rules hook, so the rules hook stays first.
// Other hook entries are preserved in their original order.
//
// A non-empty config replaces the config of the matching entry, so a change to
// a hook's settings applies without removing and re-adding the hook. An empty
// config leaves an existing entry untouched.
func setHookPresent(hooks []map[string]interface{}, hookName string, present bool, config map[string]interface{}) []map[string]interface{} {
	filtered := make([]map[string]interface{}, 0, len(hooks)+1)
	alreadyPresent := false
	for _, h := range hooks {
		name, _ := h["hook"].(string)
		if name == hookName {
			alreadyPresent = true
			if !present {
				continue
			}
			if len(config) > 0 {
				h = hookMap(hookName, config)
			}
		}
		filtered = append(filtered, h)
	}
	if present && !alreadyPresent {
		// Prepended rather than appended: require_verified_address must run
		// before any other hook on its flow, and the Ory Console orders it the
		// same way. A rules hook (ory_rules_hook) stays ahead of it: the hooks
		// before a rules hook have already run when a rule blocks the flow, so
		// revoke_active_sessions in front of it would revoke sessions anyway.
		// IndexFunc returns -1 without a rules hook, which prepends.
		at := slices.IndexFunc(filtered, func(h map[string]interface{}) bool {
			name, _ := h["hook"].(string)
			return name == "rules"
		}) + 1
		filtered = slices.Insert(filtered, at, hookMap(hookName, config))
	}
	return filtered
}

// hookMap builds a single hooks-array entry, omitting the "config" key when
// the hook carries no settings.
func hookMap(hookName string, config map[string]interface{}) map[string]interface{} {
	entry := map[string]interface{}{"hook": hookName}
	if len(config) > 0 {
		entry["config"] = config
	}
	return entry
}

// hookListContains reports whether the hooks list at the given path includes
// the named hook. The second result is false when the list is unreadable.
func hookListContains(identityConfig map[string]interface{}, pathKeys []string, hookName string) (bool, bool) {
	hooks, ok := readHookList(identityConfig, pathKeys)
	for _, h := range hooks {
		if name, _ := h["hook"].(string); name == hookName {
			return true, ok
		}
	}
	return false, ok
}

// readHookConfig returns the "config" object of the named hook at the given
// path, or nil when the hook is absent or carries no config. Ory omits the key
// entirely when a hook runs with its defaults.
func readHookConfig(identityConfig map[string]interface{}, pathKeys []string, hookName string) map[string]interface{} {
	hooks, _ := readHookList(identityConfig, pathKeys)
	for _, h := range hooks {
		if name, _ := h["hook"].(string); name != hookName {
			continue
		}
		config, _ := h["config"].(map[string]interface{})
		return config
	}
	return nil
}

// patchProject sends patches together with the hook merges of the plan. The
// hook lists are shared with ory_action and ory_rules_hook, so the merge is
// built inside PatchProjectWith from the revision that the patch applies to.
// A merge built from an earlier read would replace a whole hook list and drop
// a hook that another resource added in the same apply.
func (r *ProjectConfigResource) patchProject(ctx context.Context, projectID string, plan *ProjectConfigResourceModel, patches []ory.JsonPatch) error {
	if !needsHookPrefetch(plan) {
		if len(patches) == 0 {
			return nil
		}
		_, err := r.client.PatchProject(ctx, projectID, patches)
		return err
	}
	_, err := r.client.PatchProjectWith(ctx, projectID, func(project *ory.Project) ([]ory.JsonPatch, error) {
		return append(slices.Clone(patches), buildHookPatches(plan, project)...), nil
	})
	return err
}

// needsHookPrefetch reports whether any hook attribute is set in the plan, in
// which case the caller must fetch the current project state before building
// patches so that other hooks already present (e.g. `organization`) are
// preserved.
func needsHookPrefetch(plan *ProjectConfigResourceModel) bool {
	for _, e := range hookEntries(plan) {
		if !e.Field.IsNull() && !e.Field.IsUnknown() {
			return true
		}
	}
	return false
}

func buildHTTPRequestConfigMap(ctx context.Context, cfg *CourierHTTPRequestConfigModel) map[string]interface{} {
	result := map[string]interface{}{
		"url":    cfg.URL.ValueString(),
		"method": cfg.Method.ValueString(),
	}
	if !cfg.Body.IsNull() && !cfg.Body.IsUnknown() {
		result["body"] = cfg.Body.ValueString()
	}
	if !cfg.Headers.IsNull() && !cfg.Headers.IsUnknown() {
		var headers map[string]string
		cfg.Headers.ElementsAs(ctx, &headers, false)
		result["headers"] = headers
	}
	if !cfg.Auth.IsNull() && !cfg.Auth.IsUnknown() {
		var auth CourierHTTPAuthModel
		cfg.Auth.As(ctx, &auth, basetypes.ObjectAsOptions{})
		result["auth"] = buildAuthConfigMap(&auth)
	}
	return result
}

// removeURLOnlyTokenHookPatch drops any `replace /oauth2/token_hook/url` patch
// from the slice. Used when the caller is about to issue a higher-level patch
// against the parent `/oauth2/token_hook` path — keeping the sub-path patch
// would either be redundant or trigger schema validation against the partially
// rewritten object.
func removeURLOnlyTokenHookPatch(patches []ory.JsonPatch) []ory.JsonPatch {
	filtered := patches[:0]
	for _, p := range patches {
		if p.Path == "/services/oauth2/config/oauth2/token_hook/url" {
			continue
		}
		filtered = append(filtered, p)
	}
	return filtered
}

func buildOAuth2TokenHookAuthMap(auth *OAuth2TokenHookAuthModel) map[string]interface{} {
	config := map[string]interface{}{}
	if !auth.Name.IsNull() && !auth.Name.IsUnknown() {
		config["name"] = auth.Name.ValueString()
	}
	if !auth.Value.IsNull() && !auth.Value.IsUnknown() {
		config["value"] = auth.Value.ValueString()
	}
	if !auth.In.IsNull() && !auth.In.IsUnknown() {
		config["in"] = auth.In.ValueString()
	}
	return map[string]interface{}{
		"type":   auth.Type.ValueString(),
		"config": config,
	}
}

func buildAuthConfigMap(auth *CourierHTTPAuthModel) map[string]interface{} {
	authType := auth.Type.ValueString()
	config := map[string]interface{}{}
	switch authType {
	case "basic_auth":
		if !auth.User.IsNull() && !auth.User.IsUnknown() {
			config["user"] = auth.User.ValueString()
		}
		if !auth.Password.IsNull() && !auth.Password.IsUnknown() {
			config["password"] = auth.Password.ValueString()
		}
	case "api_key":
		if !auth.Name.IsNull() && !auth.Name.IsUnknown() {
			config["name"] = auth.Name.ValueString()
		}
		if !auth.Value.IsNull() && !auth.Value.IsUnknown() {
			config["value"] = auth.Value.ValueString()
		}
		if !auth.In.IsNull() && !auth.In.IsUnknown() {
			config["in"] = auth.In.ValueString()
		}
	}
	return map[string]interface{}{
		"type":   authType,
		"config": config,
	}
}

// =============================================================================
// CRUD operations
// =============================================================================

func (r *ProjectConfigResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ProjectConfigResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	projectID := helpers.ResolveProjectID(plan.ProjectID, r.client.ProjectID(), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(r.checkKetoStrictModeWritable(ctx, projectID, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	patches := r.buildPatches(ctx, &plan)
	patches = r.appendWriteOnlySMTPPatch(ctx, req.Config, patches, &resp.Diagnostics)
	addWriteOnlyTokenizerKeys(ctx, req.Config, patches, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Debug(ctx, "Building project config patches", map[string]interface{}{
		"project_id":  projectID,
		"patch_count": len(patches),
	})

	if err := r.patchProject(ctx, projectID, &plan, patches); err != nil {
		resp.Diagnostics.AddError("Error Applying Project Config", err.Error())
		return
	}
	if len(patches) > 0 {
		tflog.Debug(ctx, "Successfully applied project config patches", map[string]interface{}{
			"project_id":  projectID,
			"patch_count": len(patches),
		})
	}

	r.applyRevisionPatches(ctx, projectID, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = types.StringValue(projectID)
	plan.ProjectID = types.StringValue(projectID)

	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *ProjectConfigResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	r.read(ctx, req, resp)
}

func (r *ProjectConfigResource) read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) *ory.Project {
	var state ProjectConfigResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return nil
	}

	projectID := helpers.ResolveProjectID(state.ProjectID, r.client.ProjectID(), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return nil
	}

	var project *ory.Project
	if cached := r.client.GetCachedProject(projectID); cached != nil {
		project = cached
	} else {
		var err error
		project, err = r.client.GetProject(ctx, projectID)
		if err != nil {
			if client.IsNotFoundStatus(err) {
				// The config is not an object of its own: it lives inside the
				// project. A purged project takes its config with it, so drop the
				// resource from state rather than failing every plan.
				resp.State.RemoveResource(ctx)
				return nil
			}
			resp.Diagnostics.AddError("Error Reading Project Config",
				"Could not read project "+projectID+": "+err.Error())
			return nil
		}
	}

	// Deleting a project through the console is a soft delete: GetProject keeps
	// answering 200 and only the state field changes, so the 404 above never
	// fires for the case operators actually hit. A deleted project's config is
	// gone with it, so drop the resource rather than reporting no changes.
	if project.GetState() == projectStateDeleted {
		resp.State.RemoveResource(ctx)
		return nil
	}

	for _, block := range missingResponseBlocks(project, &state) {
		detail := fmt.Sprintf("The API response for project %s omits %s, but state holds values read from it. The provider cannot verify those values. Retry the command. If the error persists, report the project ID to Ory support. To plan against prior state in the meantime, run terraform plan -refresh=false. This skips checking remote changes.", project.Id, block)
		if block == "cors_public" || block == "cors_public.enabled" {
			detail += " Keep cors_enabled in the configuration. Removing it can apply the default of false and disable public CORS on the next apply."
		}
		resp.Diagnostics.AddError("Project Config Read Incomplete", detail)
	}
	if resp.Diagnostics.HasError() {
		return nil
	}

	r.readProjectConfig(ctx, project, &state)

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return nil
	}
	return project
}

// =============================================================================
// readProjectConfig — uses generated tables + custom read logic
// =============================================================================

func (r *ProjectConfigResource) readProjectConfig(ctx context.Context, project *ory.Project, state *ProjectConfigResourceModel) {
	// --- Generated simple attribute reads ---
	readSimpleFields(ctx, project, state)

	// Top-level revision columns are absent from the project document and are
	// read from the normalized revision endpoint instead.
	r.readRevisionProperties(ctx, project.Id, state)

	// --- Custom reads for complex types ---

	// Account experience images (logo/favicon): the API returns a
	// content-addressed storage URL; match it against the data URI in state
	// by hash to avoid perpetual diffs. See account_experience.go.
	readAccountExperienceImages(project, state)

	// CORS (Public) — uses project struct, not config map
	if project.CorsPublic != nil {
		if !state.CorsEnabled.IsNull() {
			if project.CorsPublic.Enabled != nil {
				state.CorsEnabled = types.BoolValue(*project.CorsPublic.Enabled)
			}
		}
		if !state.CorsOrigins.IsNull() {
			if len(project.CorsPublic.Origins) > 0 {
				originsList, diags := types.ListValueFrom(ctx, types.StringType, project.CorsPublic.Origins)
				if !diags.HasError() {
					state.CorsOrigins = originsList
				}
			}
		}
	}

	// CORS (Admin)
	if project.CorsAdmin != nil {
		if !state.CorsAdminEnabled.IsNull() {
			if project.CorsAdmin.Enabled != nil {
				state.CorsAdminEnabled = types.BoolValue(*project.CorsAdmin.Enabled)
			}
		}
		if !state.CorsAdminOrigins.IsNull() {
			if len(project.CorsAdmin.Origins) > 0 {
				originsList, diags := types.ListValueFrom(ctx, types.StringType, project.CorsAdmin.Origins)
				if !diags.HasError() {
					state.CorsAdminOrigins = originsList
				}
			}
		}
	}

	// Identity service custom reads
	if project.Services.Identity != nil {
		identityConfig := project.Services.Identity.Config

		// URLs with special behavior
		if !state.DefaultReturnURL.IsNull() {
			if state.DefaultReturnURL.IsUnknown() || state.DefaultReturnURL.ValueString() != "" {
				if v, ok := getNestedString(identityConfig, "selfservice", "default_browser_return_url"); ok {
					state.DefaultReturnURL = types.StringValue(v)
				}
			} else if v, ok := getNestedString(identityConfig, "selfservice", "default_browser_return_url"); ok && v != "" {
				tflog.Warn(ctx, "API returned non-empty default_browser_return_url after remove patch; preserving empty state value", map[string]interface{}{
					"api_value": v,
				})
			}
		}
		if !state.AllowedReturnURLs.IsNull() {
			if len(state.AllowedReturnURLs.Elements()) == 0 {
				if v := getNestedValue(identityConfig, "selfservice", "allowed_return_urls"); v != nil {
					if apiURLs, ok := v.([]interface{}); ok && len(apiURLs) > 0 {
						tflog.Warn(ctx, "API returned non-empty allowed_return_urls after remove patch; preserving empty state value", map[string]interface{}{
							"api_url_count": len(apiURLs),
						})
					}
				}
			} else if v := getNestedValue(identityConfig, "selfservice", "allowed_return_urls"); v != nil {
				if apiURLs, ok := v.([]interface{}); ok && len(apiURLs) > 0 {
					apiSet := make(map[string]struct{}, len(apiURLs))
					for _, u := range apiURLs {
						if s, ok := u.(string); ok {
							apiSet[s] = struct{}{}
						}
					}
					var stateURLs []string
					state.AllowedReturnURLs.ElementsAs(ctx, &stateURLs, false)
					filtered := make([]string, 0, len(stateURLs))
					for _, u := range stateURLs {
						if _, exists := apiSet[u]; exists {
							filtered = append(filtered, u)
						}
					}
					urlsList, diags := types.ListValueFrom(ctx, types.StringType, filtered)
					if !diags.HasError() {
						state.AllowedReturnURLs = urlsList
					}
				}
			}
		}

		// Session Tokenizer Templates
		if !state.SessionTokenizerTemplates.IsNull() {
			v := getNestedValue(identityConfig, "session", "whoami", "tokenizer", "templates")
			templatesRaw, rawOK := v.(map[string]interface{})
			if v == nil || !rawOK {
				state.SessionTokenizerTemplates = types.MapNull(types.ObjectType{AttrTypes: tokenizerTemplateAttrTypes})
			} else if len(templatesRaw) == 0 {
				emptyMap, diags := types.MapValue(types.ObjectType{AttrTypes: tokenizerTemplateAttrTypes}, map[string]attr.Value{})
				if !diags.HasError() {
					state.SessionTokenizerTemplates = emptyMap
				}
			} else {
				templateObjects := make(map[string]attr.Value, len(templatesRaw))
				for name, tmplRaw := range templatesRaw {
					tmplMap, ok := tmplRaw.(map[string]interface{})
					if !ok {
						continue
					}
					attrs := map[string]attr.Value{
						"ttl":                 types.StringNull(),
						"jwks_url":            types.StringNull(),
						"jwks_url_wo":         types.StringNull(),
						"jwks_url_wo_version": preserveTokenizerField(state, name, "jwks_url_wo_version", ""),
						"claims_mapper_url":   types.StringNull(),
						"subject_source":      types.StringNull(),
					}
					if s, ok := tmplMap["ttl"].(string); ok && s != "" {
						attrs["ttl"] = preserveTokenizerField(state, name, "ttl", s)
					}
					if _, ok := tmplMap["jwks_url"].(string); ok {
						attrs["jwks_url"] = preserveTokenizerField(state, name, "jwks_url", "")
					}
					if s, ok := tmplMap["claims_mapper_url"].(string); ok && s != "" {
						if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
							attrs["claims_mapper_url"] = preserveTokenizerField(state, name, "claims_mapper_url", s)
						} else {
							attrs["claims_mapper_url"] = types.StringValue(s)
						}
					}
					if s, ok := tmplMap["subject_source"].(string); ok && s != "" {
						attrs["subject_source"] = types.StringValue(s)
					}
					objVal, diags := types.ObjectValue(tokenizerTemplateAttrTypes, attrs)
					if !diags.HasError() {
						templateObjects[name] = objVal
					}
				}
				mapVal, diags := types.MapValue(types.ObjectType{AttrTypes: tokenizerTemplateAttrTypes}, templateObjects)
				if !diags.HasError() {
					state.SessionTokenizerTemplates = mapVal
				}
			}
		}

		// Session risk rules, refreshed in API order. The API drops an empty
		// list, so a missing key reads as no rules.
		if !state.SessionWhoamiRules.IsNull() {
			rulesRaw, _ := getNestedValue(identityConfig, "session", "whoami", "rules").([]interface{})
			rules := make([]attr.Value, 0, len(rulesRaw))
			for _, raw := range rulesRaw {
				rule, ok := raw.(map[string]interface{})
				if !ok {
					continue
				}
				attrs := make(map[string]attr.Value, len(sessionWhoamiRuleAttrTypes))
				for key := range sessionWhoamiRuleAttrTypes {
					if s, ok := rule[key].(string); ok {
						attrs[key] = types.StringValue(s)
					} else {
						attrs[key] = types.StringNull()
					}
				}
				rules = append(rules, types.ObjectValueMust(sessionWhoamiRuleAttrTypes, attrs))
			}
			state.SessionWhoamiRules = types.ListValueMust(types.ObjectType{AttrTypes: sessionWhoamiRuleAttrTypes}, rules)
		}

		// Courier HTTP Request Config
		if !state.CourierHTTPRequestConfig.IsNull() {
			if v := getNestedValue(identityConfig, "courier", "http", "request_config"); v != nil {
				if reqCfgRaw, ok := v.(map[string]interface{}); ok {
					objVal := readHTTPRequestConfigObject(ctx, reqCfgRaw, state.CourierHTTPRequestConfig)
					if !objVal.IsNull() {
						state.CourierHTTPRequestConfig = objVal
					}
				}
			}
		}

		// Courier Channels
		if !state.CourierChannels.IsNull() {
			if v := getNestedValue(identityConfig, "courier", "channels"); v != nil {
				if channelsRaw, ok := v.([]interface{}); ok && len(channelsRaw) > 0 {
					channelObjects := make([]attr.Value, 0, len(channelsRaw))
					for _, chRaw := range channelsRaw {
						chMap, ok := chRaw.(map[string]interface{})
						if !ok {
							continue
						}
						attrs := map[string]attr.Value{
							"id":             types.StringNull(),
							"request_config": types.ObjectNull(courierHTTPRequestConfigAttrTypes),
						}
						if id, ok := chMap["id"].(string); ok {
							attrs["id"] = types.StringValue(id)
						}
						if rc, ok := chMap["request_config"].(map[string]interface{}); ok {
							stateRC := findChannelRequestConfig(state.CourierChannels, attrs["id"])
							attrs["request_config"] = readHTTPRequestConfigObject(ctx, rc, stateRC)
						}
						objVal, diags := types.ObjectValue(courierChannelAttrTypes, attrs)
						if !diags.HasError() {
							channelObjects = append(channelObjects, objVal)
						}
					}
					listVal, diags := types.ListValue(types.ObjectType{AttrTypes: courierChannelAttrTypes}, channelObjects)
					if !diags.HasError() {
						state.CourierChannels = listVal
					}
				}
			}
		}

		// Hook reads: refresh state only when the attribute was already set,
		// so untracked flows don't produce drift in `terraform plan`.
		for _, e := range hookEntries(state) {
			if e.Field.IsNull() {
				continue
			}
			present, ok := hookListContains(identityConfig, e.PathKeys, e.HookName)
			if !ok {
				// The hooks value is not a list, so presence cannot be
				// determined. Keep the state value: an unknown one, set by
				// a field-selected import, then fails the import instead
				// of reading as false.
				continue
			}
			e.Set(state, types.BoolValue(present))
			if present && e.SetConfig != nil {
				e.SetConfig(state, readHookConfig(identityConfig, e.PathKeys, e.HookName))
			}
		}
	}

	// OAuth2 Token Hook Auth — read back from oauth2.token_hook.auth. The
	// `value` field is sensitive and the API never returns it, so we preserve
	// whatever the user has in state to keep ImportStateVerify and refresh
	// cycles drift-free. If the API no longer holds an auth block (cleared
	// out-of-band or by our "drop auth" path), null the state so the next
	// plan surfaces the divergence instead of silently keeping stale auth.
	if project.Services.Oauth2 != nil && !state.OAuth2TokenHookAuth.IsNull() && !state.OAuth2TokenHookAuth.IsUnknown() {
		oauth2Config := project.Services.Oauth2.Config
		authRaw, ok := getNestedValue(oauth2Config, "oauth2", "token_hook", "auth").(map[string]interface{})
		if ok {
			state.OAuth2TokenHookAuth = readOAuth2TokenHookAuthObject(authRaw, state.OAuth2TokenHookAuth)
		} else {
			state.OAuth2TokenHookAuth = types.ObjectNull(oauth2TokenHookAuthAttrTypes)
		}
	}

	// Permission/Keto service config
	if project.Services.Permission != nil && !state.KetoNamespaces.IsNull() {
		permConfig := project.Services.Permission.Config
		if v := getNestedValue(permConfig, "namespaces"); v != nil {
			if nsList, ok := v.([]interface{}); ok && len(nsList) > 0 {
				names := make([]string, 0, len(nsList))
				for _, ns := range nsList {
					if nsMap, ok := ns.(map[string]interface{}); ok {
						if name, ok := nsMap["name"].(string); ok {
							names = append(names, name)
						}
					}
				}
				if len(names) > 0 {
					namesList, diags := types.ListValueFrom(ctx, types.StringType, names)
					if !diags.HasError() {
						state.KetoNamespaces = namesList
					}
				}
			}
		}
	}
}

// =============================================================================
// Helper functions for complex type reading
// =============================================================================

func preserveTokenizerField(state *ProjectConfigResourceModel, templateName, fieldName, apiValue string) basetypes.StringValue {
	if state.SessionTokenizerTemplates.IsNull() || state.SessionTokenizerTemplates.IsUnknown() {
		if apiValue != "" {
			return types.StringValue(apiValue)
		}
		return types.StringNull()
	}
	elems := state.SessionTokenizerTemplates.Elements()
	if tmplVal, ok := elems[templateName]; ok {
		if objVal, ok := tmplVal.(types.Object); ok && !objVal.IsNull() {
			attrs := objVal.Attributes()
			if v, ok := attrs[fieldName]; ok {
				if s, ok := v.(types.String); ok && !s.IsNull() {
					return s
				}
			}
		}
	}
	if apiValue != "" {
		return types.StringValue(apiValue)
	}
	return types.StringNull()
}

func readHTTPRequestConfigObject(_ context.Context, raw map[string]interface{}, stateObj basetypes.ObjectValue) basetypes.ObjectValue {
	attrs := map[string]attr.Value{
		"url":     types.StringNull(),
		"method":  types.StringNull(),
		"headers": types.MapNull(types.StringType),
		"body":    types.StringNull(),
		"auth":    types.ObjectNull(courierHTTPAuthAttrTypes),
	}

	if s, ok := raw["url"].(string); ok {
		attrs["url"] = types.StringValue(s)
	}
	if s, ok := raw["method"].(string); ok {
		attrs["method"] = types.StringValue(strings.ToUpper(s))
	}
	if s, ok := raw["body"].(string); ok && s != "" {
		if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
			attrs["body"] = getStateRequestConfigField(stateObj, "body")
		} else {
			attrs["body"] = types.StringValue(s)
		}
	}
	if hdrs, ok := raw["headers"].(map[string]interface{}); ok && len(hdrs) > 0 {
		strHdrs := make(map[string]attr.Value, len(hdrs))
		for k, v := range hdrs {
			if s, ok := v.(string); ok {
				strHdrs[k] = types.StringValue(s)
			}
		}
		mapVal, diags := types.MapValue(types.StringType, strHdrs)
		if !diags.HasError() {
			attrs["headers"] = mapVal
		}
	}
	if authRaw, ok := raw["auth"].(map[string]interface{}); ok {
		attrs["auth"] = readAuthObject(authRaw, stateObj)
	}

	objVal, diags := types.ObjectValue(courierHTTPRequestConfigAttrTypes, attrs)
	if diags.HasError() {
		return types.ObjectNull(courierHTTPRequestConfigAttrTypes)
	}
	return objVal
}

func readOAuth2TokenHookAuthObject(raw map[string]interface{}, stateObj basetypes.ObjectValue) basetypes.ObjectValue {
	attrs := map[string]attr.Value{
		"type":  types.StringNull(),
		"name":  types.StringNull(),
		"value": types.StringNull(),
		"in":    types.StringNull(),
	}

	authType, _ := raw["type"].(string)
	if authType == "" {
		return types.ObjectNull(oauth2TokenHookAuthAttrTypes)
	}
	attrs["type"] = types.StringValue(authType)

	config, _ := raw["config"].(map[string]interface{})
	if config == nil {
		config = map[string]interface{}{}
	}
	if s, ok := config["name"].(string); ok {
		attrs["name"] = types.StringValue(s)
	}
	if s, ok := config["in"].(string); ok {
		attrs["in"] = types.StringValue(s)
	}
	attrs["value"] = getOAuth2TokenHookAuthStateField(stateObj, "value")

	objVal, diags := types.ObjectValue(oauth2TokenHookAuthAttrTypes, attrs)
	if diags.HasError() {
		return types.ObjectNull(oauth2TokenHookAuthAttrTypes)
	}
	return objVal
}

func getOAuth2TokenHookAuthStateField(stateObj basetypes.ObjectValue, field string) basetypes.StringValue {
	if stateObj.IsNull() || stateObj.IsUnknown() {
		return types.StringNull()
	}
	attrs := stateObj.Attributes()
	if v, ok := attrs[field]; ok {
		if s, ok := v.(types.String); ok && !s.IsNull() {
			return s
		}
	}
	return types.StringNull()
}

func readAuthObject(raw map[string]interface{}, parentStateObj basetypes.ObjectValue) basetypes.ObjectValue {
	attrs := map[string]attr.Value{
		"type":     types.StringNull(),
		"user":     types.StringNull(),
		"password": types.StringNull(),
		"name":     types.StringNull(),
		"value":    types.StringNull(),
		"in":       types.StringNull(),
	}

	authType, _ := raw["type"].(string)
	if authType == "" {
		return types.ObjectNull(courierHTTPAuthAttrTypes)
	}
	attrs["type"] = types.StringValue(authType)

	config, _ := raw["config"].(map[string]interface{})
	if config == nil {
		config = map[string]interface{}{}
	}

	switch authType {
	case "basic_auth":
		if s, ok := config["user"].(string); ok {
			attrs["user"] = types.StringValue(s)
		}
		attrs["password"] = getStateAuthField(parentStateObj, "password")
	case "api_key":
		if s, ok := config["name"].(string); ok {
			attrs["name"] = types.StringValue(s)
		}
		if s, ok := config["in"].(string); ok {
			attrs["in"] = types.StringValue(s)
		}
		attrs["value"] = getStateAuthField(parentStateObj, "value")
	}

	objVal, diags := types.ObjectValue(courierHTTPAuthAttrTypes, attrs)
	if diags.HasError() {
		return types.ObjectNull(courierHTTPAuthAttrTypes)
	}
	return objVal
}

func getStateRequestConfigField(stateObj basetypes.ObjectValue, field string) basetypes.StringValue {
	if stateObj.IsNull() || stateObj.IsUnknown() {
		return types.StringNull()
	}
	attrs := stateObj.Attributes()
	if v, ok := attrs[field]; ok {
		if s, ok := v.(types.String); ok && !s.IsNull() {
			return s
		}
	}
	return types.StringNull()
}

func getStateAuthField(parentStateObj basetypes.ObjectValue, field string) basetypes.StringValue {
	if parentStateObj.IsNull() || parentStateObj.IsUnknown() {
		return types.StringNull()
	}
	parentAttrs := parentStateObj.Attributes()
	authVal, ok := parentAttrs["auth"]
	if !ok {
		return types.StringNull()
	}
	authObj, ok := authVal.(types.Object)
	if !ok || authObj.IsNull() || authObj.IsUnknown() {
		return types.StringNull()
	}
	authAttrs := authObj.Attributes()
	if v, ok := authAttrs[field]; ok {
		if s, ok := v.(types.String); ok && !s.IsNull() {
			return s
		}
	}
	return types.StringNull()
}

func findChannelRequestConfig(stateChannels basetypes.ListValue, channelID attr.Value) basetypes.ObjectValue {
	if stateChannels.IsNull() || stateChannels.IsUnknown() {
		return types.ObjectNull(courierHTTPRequestConfigAttrTypes)
	}
	idStr, ok := channelID.(types.String)
	if !ok || idStr.IsNull() {
		return types.ObjectNull(courierHTTPRequestConfigAttrTypes)
	}
	for _, elem := range stateChannels.Elements() {
		chObj, ok := elem.(types.Object)
		if !ok || chObj.IsNull() {
			continue
		}
		chAttrs := chObj.Attributes()
		if chID, ok := chAttrs["id"].(types.String); ok && chID.ValueString() == idStr.ValueString() {
			if rc, ok := chAttrs["request_config"].(types.Object); ok {
				return rc
			}
		}
	}
	return types.ObjectNull(courierHTTPRequestConfigAttrTypes)
}

func (r *ProjectConfigResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan ProjectConfigResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var state ProjectConfigResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	projectID := helpers.ResolveProjectID(plan.ProjectID, r.client.ProjectID(), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(r.checkKetoStrictModeWritable(ctx, projectID, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	patches := r.buildPatches(ctx, &plan)
	patches = r.appendWriteOnlySMTPPatch(ctx, req.Config, patches, &resp.Diagnostics)
	addWriteOnlyTokenizerKeys(ctx, req.Config, patches, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	// Clear `oauth2.token_hook.auth` when the user transitions from set in
	// state to null in the plan. The API requires `token_hook` to be either a
	// URL string or a full `{url, auth}` object — a bare `{url}` object fails
	// schema validation — so the cleanest way to drop the auth is to replace
	// the entire `token_hook` with the URL string and let the API normalize.
	if !state.OAuth2TokenHookAuth.IsNull() && plan.OAuth2TokenHookAuth.IsNull() {
		patches = removeURLOnlyTokenHookPatch(patches)
		if !plan.OAuth2TokenHook.IsNull() && !plan.OAuth2TokenHook.IsUnknown() {
			patches = append(patches, ory.JsonPatch{
				Op:    "replace",
				Path:  "/services/oauth2/config/oauth2/token_hook",
				Value: plan.OAuth2TokenHook.ValueString(),
			})
		} else {
			patches = append(patches, ory.JsonPatch{
				Op:   "remove",
				Path: "/services/oauth2/config/oauth2/token_hook",
			})
		}
	}

	if err := r.patchProject(ctx, projectID, &plan, patches); err != nil {
		resp.Diagnostics.AddError("Error Updating Project Config", err.Error())
		return
	}

	r.applyRevisionPatches(ctx, projectID, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = types.StringValue(projectID)
	plan.ProjectID = types.StringValue(projectID)

	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *ProjectConfigResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	// Config cannot be deleted - it just exists. We leave the config as-is.
}

func (r *ProjectConfigResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if projectID, fields, selected := strings.Cut(req.ID, ":"); selected {
		r.importSelectedFields(ctx, projectID, fields, resp)
		return
	}
	projectID := req.ID

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), projectID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), projectID)...)

	resp.Diagnostics.AddWarning(
		"Project Config Import - Read Your Existing Config",
		"The project config has been imported with project_id: "+projectID+".\n\n"+
			"IMPORTANT: After import, you must ensure your Terraform configuration matches the imported project:\n\n"+
			"Option 1 - Set project_id explicitly:\n"+
			"  resource \"ory_project_config\" \"main\" {\n"+
			"    project_id = \""+projectID+"\"\n"+
			"    # ... your config\n"+
			"  }\n\n"+
			"Option 2 - Use provider default:\n"+
			"  provider \"ory\" {\n"+
			"    project_id = \""+projectID+"\"\n"+
			"  }\n\n"+
			"  resource \"ory_project_config\" \"main\" {\n"+
			"    # project_id inherits from provider\n"+
			"  }\n\n"+
			"If you see 'project_id forces replacement', the project_id in your config doesn't match the imported project.")
	warnCORSDefault(&resp.Diagnostics)
}
