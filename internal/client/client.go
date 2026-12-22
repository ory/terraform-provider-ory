package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	ory "github.com/ory/client-go"
	"github.com/ory/x/urlx"
)

// ErrCustomDomainNotFound is returned when a custom domain ID is not found in the project's domain list.
var ErrCustomDomainNotFound = errors.New("custom domain not found")

// ErrConsoleClientNotConfigured is returned when a console API method is called
// without a workspace API key configured. Callers can check with errors.Is.
var ErrConsoleClientNotConfigured = errors.New("console API client not configured")

// ErrProjectNotAllowed is returned when a console operation targets a project ID
// that is not present in the configured allowed_project_ids allowlist. Callers
// can check with errors.Is.
var ErrProjectNotAllowed = errors.New("project not allowed by allowed_project_ids")

// ErrNotFound tags an API error whose HTTP response carried 404. The tag exists
// to be narrow, not to detect more: the substring match in IsNotFound already
// recognizes these 404s, but it also matches any error text that happens to
// contain "404". A caller that must not act on a false positive — see
// IsNotFoundStatus — checks the tag instead.
var ErrNotFound = errors.New("resource not found")

const (
	// defaultOrganizationRetryBaseDelay is the unit of the exponential backoff
	// between the organization consistency retries in GetOrganization
	// (1x, 2x, 4x, 8x), used when the config leaves it unset.
	defaultOrganizationRetryBaseDelay = time.Second
)

const (
	// maxErrorBodyBytes is the maximum length of a raw response body included in
	// a wrapped API error before it is truncated.
	maxErrorBodyBytes = 2048
)

const (
	// DefaultConsoleAPIURL is the default Ory Console API URL.
	DefaultConsoleAPIURL = "https://api.console.ory.com"
	// DefaultProjectAPIURL is the default Ory Project API URL template.
	// The %s placeholder is replaced with the project slug.
	DefaultProjectAPIURL = "https://%s.projects.oryapis.com"
	// schemeHTTPS and schemeHTTP are used in URL scheme validation.
	schemeHTTPS = "https"
	schemeHTTP  = "http"
)

// oryAPIError represents the error structure returned by Ory APIs.
type oryAPIError struct {
	Error struct {
		ID      string `json:"id"`
		Code    int    `json:"code"`
		Status  string `json:"status"`
		Request string `json:"request"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
		Details struct {
			Feature string `json:"feature"`
		} `json:"details"`
	} `json:"error"`
}

// OryErrorDebugInfo contains comprehensive debug information for API errors.
type OryErrorDebugInfo struct {
	StatusCode   int
	ErrorID      string
	ErrorMessage string
	ErrorReason  string
	RequestID    string
	Feature      string
	RawBody      string
	ErrorType    string
}

// String formats the debug info for logging.
func (d OryErrorDebugInfo) String() string {
	return fmt.Sprintf(`
======================================================================
ORY API ERROR DEBUG INFO
======================================================================
Error Type: %s
Status Code: %d
Error ID: %s
Error Message: %s
Error Reason: %s
Request ID: %s
Feature: %s
----------------------------------------------------------------------
Raw Response Body:
%s
----------------------------------------------------------------------
NOTE: Provide the Request ID to Ory support for debugging.
======================================================================`,
		d.ErrorType, d.StatusCode, d.ErrorID, d.ErrorMessage,
		d.ErrorReason, d.RequestID, d.Feature, d.RawBody)
}

// extractDebugInfo extracts comprehensive debug information from an error.
func extractDebugInfo(err error) OryErrorDebugInfo {
	info := OryErrorDebugInfo{
		ErrorType: fmt.Sprintf("%T", err),
	}

	if err == nil {
		return info
	}

	// Try to extract the error body from GenericOpenAPIError
	var bodyStr string
	var apiErr *ory.GenericOpenAPIError
	if errors.As(err, &apiErr) {
		bodyStr = string(apiErr.Body())
		info.RawBody = bodyStr
	} else {
		// Try to find JSON in the error string
		errStr := err.Error()
		info.RawBody = errStr
		if idx := strings.Index(errStr, "{"); idx >= 0 {
			bodyStr = errStr[idx:]
		}
	}

	if bodyStr == "" {
		return info
	}

	var parsed oryAPIError
	if jsonErr := json.Unmarshal([]byte(bodyStr), &parsed); jsonErr == nil {
		info.StatusCode = parsed.Error.Code
		info.ErrorID = parsed.Error.ID
		info.ErrorMessage = parsed.Error.Message
		info.ErrorReason = parsed.Error.Reason
		info.RequestID = parsed.Error.Request
		info.Feature = parsed.Error.Details.Feature
	}

	return info
}

// parseFeatureError attempts to extract feature availability info from an error.
// Returns the feature name and reason if this is a feature_not_available error.
func parseFeatureError(err error) (feature string, reason string, requestID string, ok bool) {
	if err == nil {
		return "", "", "", false
	}

	// Try to extract the error body from GenericOpenAPIError
	var bodyStr string
	var apiErr *ory.GenericOpenAPIError
	if errors.As(err, &apiErr) {
		bodyStr = string(apiErr.Body())
	} else {
		// Try to find JSON in the error string
		errStr := err.Error()
		if idx := strings.Index(errStr, "{"); idx >= 0 {
			bodyStr = errStr[idx:]
		}
	}

	if bodyStr == "" {
		return "", "", "", false
	}

	var parsed oryAPIError
	if jsonErr := json.Unmarshal([]byte(bodyStr), &parsed); jsonErr != nil {
		return "", "", "", false
	}

	if parsed.Error.ID == "feature_not_available" {
		return parsed.Error.Details.Feature, parsed.Error.Reason, parsed.Error.Request, true
	}

	return "", "", parsed.Error.Request, false
}

// wrapAPIError enhances API errors with more helpful context.
// It extracts debug information and provides actionable error messages.
func wrapAPIError(err error, operation string) error {
	if err == nil {
		return nil
	}

	// Extract debug info for all errors
	debugInfo := extractDebugInfo(err)

	// Check for feature availability errors first
	if feature, reason, requestID, ok := parseFeatureError(err); ok {
		return fmt.Errorf("%s: feature '%s' not available on current plan.\n"+
			"Reason: %s\n"+
			"Request ID: %s (provide this to Ory support)\n"+
			"\nDebug Info:%s",
			operation, feature, reason, requestID, debugInfo.String())
	}

	errStr := err.Error()

	// EOF errors typically mean the API closed the connection without a response.
	// This often happens when a feature requires an enterprise plan.
	if errors.Is(err, io.EOF) || strings.Contains(errStr, "EOF") || strings.Contains(errStr, "error reading from server") {
		return fmt.Errorf("%s: connection closed by server (EOF). This may indicate:\n"+
			"  - The feature requires an Ory Network enterprise plan (e.g., B2B Organizations)\n"+
			"  - Invalid or expired API credentials\n"+
			"  - Network connectivity issues\n"+
			"Request ID: %s\n"+
			"Original error: %w",
			operation, debugInfo.RequestID, err)
	}

	// Check for common HTTP error patterns
	if strings.Contains(errStr, "401") || strings.Contains(errStr, "Unauthorized") {
		return fmt.Errorf("%s: unauthorized (401).\n"+
			"Check that your API key is valid and has the required permissions.\n"+
			"Request ID: %s\n"+
			"Original error: %w",
			operation, debugInfo.RequestID, err)
	}

	if strings.Contains(errStr, "403") || strings.Contains(errStr, "Forbidden") {
		return fmt.Errorf("%s: forbidden (403).\n"+
			"Your API key may not have permission for this operation, or the feature may require an enterprise plan.\n"+
			"Request ID: %s\n"+
			"Error Reason: %s\n"+
			"Original error: %w",
			operation, debugInfo.RequestID, debugInfo.ErrorReason, err)
	}

	if strings.Contains(errStr, "404") || strings.Contains(errStr, "Not Found") {
		// The reason names what is missing, for example an unknown Keto namespace.
		reason := ""
		if debugInfo.ErrorReason != "" {
			reason = "Error Reason: " + debugInfo.ErrorReason + "\n"
		}
		return fmt.Errorf("%s: resource not found (404).\n"+
			"Verify the resource ID and project configuration.\n"+
			"Request ID: %s\n"+
			"%s"+
			"Original error: %w",
			operation, debugInfo.RequestID, reason, err)
	}

	// For any other error, surface the HTTP status and raw response body so the
	// underlying cause is not masked by an SDK decode error.
	detail := operation
	if debugInfo.StatusCode != 0 {
		detail += fmt.Sprintf(": HTTP %d", debugInfo.StatusCode)
	}
	if debugInfo.RequestID != "" {
		detail += fmt.Sprintf(" (Request ID: %s)", debugInfo.RequestID)
	}
	if body := strings.TrimSpace(debugInfo.RawBody); body != "" && body != errStr {
		return fmt.Errorf("%s: %w\nResponse body: %s", detail, err, truncateErrorBody(body))
	}
	if detail != operation {
		return fmt.Errorf("%s: %w", detail, err)
	}

	return err
}

// notFoundIfStatus tags err with ErrNotFound when the response carried HTTP 404,
// so callers can rely on IsNotFound regardless of the error body's shape.
func notFoundIfStatus(resp *http.Response, err error) error {
	if err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		return err
	}
	return fmt.Errorf("%w: %w", ErrNotFound, err)
}

// IsNotFound reports whether err is an Ory API 404 (Not Found) — e.g. a project
// that has been purged. Callers use it to treat a missing resource as already
// gone rather than a hard failure.
//
// The last resort is a substring match, which over-matches: any error text that
// happens to contain "404" or "Not Found" passes, including a 500 whose request
// ID contains those digits. That is tolerable where a false positive only makes
// a teardown path give up early. It is not tolerable where the answer decides
// whether to drop a live resource from state — use IsNotFoundStatus there.
func IsNotFound(err error) bool {
	if err == nil {
		return false
	}
	if IsNotFoundStatus(err) {
		return true
	}
	if extractDebugInfo(err).StatusCode == 404 {
		return true
	}
	errStr := err.Error()
	return strings.Contains(errStr, "404") || strings.Contains(errStr, "Not Found")
}

// IsNotFoundStatus reports whether err came from a response that carried HTTP
// 404, and nothing weaker. Use it for the one decision a false positive would
// ruin: removing a resource from Terraform state because it looks deleted. A
// transient 500 must not drop a live resource, and IsNotFound's substring
// fallback cannot make that promise.
//
// Only errors from a getter that calls notFoundIfStatus carry the tag, so a Read
// that switches to this check needs its getter tagged first.
func IsNotFoundStatus(err error) bool {
	return errors.Is(err, ErrNotFound)
}

// truncateErrorBody trims a raw response body to maxErrorBodyBytes so error
// messages stay readable.
func truncateErrorBody(body string) string {
	if len(body) <= maxErrorBodyBytes {
		return body
	}
	return body[:maxErrorBodyBytes] + "... (truncated)"
}

// isRateLimitError checks if the error is a rate limit (429) error.
func isRateLimitError(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	return strings.Contains(errStr, "429") || strings.Contains(errStr, "Too Many Requests")
}

// isRetryableError checks if the error is a server error (5xx) that should be retried.
func isRetryableError(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	return strings.Contains(errStr, "500") ||
		strings.Contains(errStr, "502") ||
		strings.Contains(errStr, "503") ||
		strings.Contains(errStr, "504") ||
		strings.Contains(errStr, "Internal Server Error") ||
		strings.Contains(errStr, "Bad Gateway") ||
		strings.Contains(errStr, "Service Unavailable") ||
		strings.Contains(errStr, "Gateway Timeout")
}

// IsTransientError reports whether err is a transient API error (5xx or 429)
// that is safe to retry, as opposed to a permanent error (4xx auth/permission)
// that should fail fast.
func IsTransientError(err error) bool {
	return isRetryableError(err) || isRateLimitError(err)
}

// OryClientConfig holds configuration for the Ory API client.
type OryClientConfig struct {
	WorkspaceAPIKey string
	ProjectAPIKey   string
	ProjectID       string
	ProjectSlug     string
	WorkspaceID     string
	ConsoleAPIURL   string
	ProjectAPIURL   string // URL template with %s placeholder for slug (e.g., "https://%s.projects.oryapis.com")
	UserAgent       string

	// AllowedProjectIDs optionally restricts which project IDs console
	// operations may target. When non-empty, any console operation against a
	// project ID not in this list is refused before the request is sent. When
	// empty, no restriction is applied. See OryClient.checkProjectAllowed.
	AllowedProjectIDs []string

	// OrganizationRetryBaseDelay is the unit of the exponential backoff between
	// the organization consistency retries in GetOrganization. Zero means
	// defaultOrganizationRetryBaseDelay; tests shorten it so the retry path can
	// be covered without waiting fifteen seconds.
	OrganizationRetryBaseDelay time.Duration

	// MaxRetries is how many more times a request that the Ory API rejected
	// with HTTP 429 is sent before the error reaches the caller. A nil pointer
	// means DefaultMaxRetries, and a pointer to 0 turns the retry off. The
	// field is a pointer because those two cases differ. See rateLimitTransport.
	MaxRetries *int
}

// maxRetries returns the configured 429 retry count, or DefaultMaxRetries when
// the config leaves it unset.
func (c OryClientConfig) maxRetries() int {
	if c.MaxRetries == nil {
		return DefaultMaxRetries
	}
	if *c.MaxRetries < 0 {
		return 0
	}
	return *c.MaxRetries
}

// Equal reports whether two configs are equivalent. It is used to decide
// whether a cached client can be reused. OryClientConfig contains a slice
// (AllowedProjectIDs) and is therefore not comparable with ==, so this method
// compares every field explicitly.
func (c OryClientConfig) Equal(other OryClientConfig) bool {
	if c.WorkspaceAPIKey != other.WorkspaceAPIKey ||
		c.ProjectAPIKey != other.ProjectAPIKey ||
		c.ProjectID != other.ProjectID ||
		c.ProjectSlug != other.ProjectSlug ||
		c.WorkspaceID != other.WorkspaceID ||
		c.ConsoleAPIURL != other.ConsoleAPIURL ||
		c.ProjectAPIURL != other.ProjectAPIURL ||
		c.UserAgent != other.UserAgent ||
		c.OrganizationRetryBaseDelay != other.OrganizationRetryBaseDelay ||
		c.maxRetries() != other.maxRetries() {
		return false
	}
	if len(c.AllowedProjectIDs) != len(other.AllowedProjectIDs) {
		return false
	}
	for i := range c.AllowedProjectIDs {
		if c.AllowedProjectIDs[i] != other.AllowedProjectIDs[i] {
			return false
		}
	}
	return true
}

// OryClient wraps the Ory SDK clients.
// Ory Network uses two different APIs:
// 1. Console API (api.console.ory.com) - for projects, workspaces, organizations
// 2. Project API ({slug}.projects.oryapis.com) - for identities, OAuth2 clients
type OryClient struct {
	config OryClientConfig

	// allowedProjects is the set of project IDs console operations may target,
	// derived from config.AllowedProjectIDs. When empty, no restriction applies.
	allowedProjects map[string]struct{}

	// httpClient sends every request to the Ory API, both through the SDK and
	// through the raw console calls the SDK does not cover. Its transport
	// retries an HTTP 429, so a bulk apply survives the rate limit. It is nil on
	// a zero-valued OryClient, and rawHTTPClient falls back to the package
	// default in that case.
	httpClient *http.Client

	// Console API client (for organizations, projects, workspaces)
	consoleClient *ory.APIClient

	// Project API client (for identities, OAuth2)
	projectClient   *ory.APIClient
	projectClientMu sync.Mutex

	// cachedProjects stores PatchProject responses to avoid stale GetProject reads.
	// The Ory API has eventual consistency: GetProject may return stale data
	// immediately after PatchProject. This cache ensures Read operations
	// see the latest state after Create/Update.
	cachedProjects sync.Map

	// cachedSlugs caches project ID -> slug mappings resolved via the console API.
	// This avoids redundant API calls when multiple CRUD operations resolve the
	// same project_id within a single Terraform run.
	cachedSlugs sync.Map

	// patchProjectMus holds a per-project mutex. The Ory API merges patches
	// against the project's current revision, so concurrent PATCHes against
	// the same project can lose writes (e.g. two parallel `remove` ops where
	// one resource's deletion is silently dropped). Serializing patches per
	// project — different projects still run in parallel — eliminates that
	// race without changing the SDK call sites. See issue #213.
	patchProjectMus sync.Map // map[string]*sync.Mutex
}

// patchProjectMutex returns the (lazily allocated) mutex for serializing
// PatchProject calls for a given project ID.
func (c *OryClient) patchProjectMutex(projectID string) *sync.Mutex {
	if v, ok := c.patchProjectMus.Load(projectID); ok {
		return v.(*sync.Mutex)
	}
	actual, _ := c.patchProjectMus.LoadOrStore(projectID, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

// NewOryClient creates a new Ory API client.
func NewOryClient(cfg OryClientConfig) (*OryClient, error) {
	client := &OryClient{
		config:          cfg,
		allowedProjects: buildProjectSet(cfg.AllowedProjectIDs),
		httpClient:      newOryHTTPClient(cfg.maxRetries()),
	}

	// Initialize console client if workspace API key is provided
	if cfg.WorkspaceAPIKey != "" {
		// Validate the console API URL
		parsedURL, err := urlx.Parse(cfg.ConsoleAPIURL)
		if err != nil {
			return nil, fmt.Errorf("invalid console API URL %q: %w", cfg.ConsoleAPIURL, err)
		}
		if parsedURL.Scheme != schemeHTTPS && parsedURL.Scheme != schemeHTTP {
			return nil, fmt.Errorf("invalid console API URL %q: must use http or https scheme", cfg.ConsoleAPIURL)
		}

		consoleCfg := ory.NewConfiguration()
		consoleCfg.HTTPClient = client.httpClient
		consoleCfg.UserAgent = cfg.UserAgent
		consoleCfg.Host = parsedURL.Host
		consoleCfg.Scheme = parsedURL.Scheme
		consoleCfg.Servers = ory.ServerConfigurations{
			{URL: cfg.ConsoleAPIURL},
		}
		consoleCfg.AddDefaultHeader("Authorization", "Bearer "+cfg.WorkspaceAPIKey)

		// CRITICAL: The SDK has hardcoded operation-specific server URLs for all
		// console API operations (ProjectAPI, WorkspaceAPI, EventsAPI). These override
		// the main Servers config. We must override each operation to use our custom URL.
		consoleServer := ory.ServerConfigurations{{URL: cfg.ConsoleAPIURL}}
		consoleCfg.OperationServers = map[string]ory.ServerConfigurations{
			// ProjectAPI operations
			"ProjectAPIService.CreateProject":                          consoleServer,
			"ProjectAPIService.GetProject":                             consoleServer,
			"ProjectAPIService.ListProjects":                           consoleServer,
			"ProjectAPIService.PatchProject":                           consoleServer,
			"ProjectAPIService.PatchProjectWithRevision":               consoleServer,
			"ProjectAPIService.PurgeProject":                           consoleServer,
			"ProjectAPIService.SetProject":                             consoleServer,
			"ProjectAPIService.GetProjectMembers":                      consoleServer,
			"ProjectAPIService.RemoveProjectMember":                    consoleServer,
			"ProjectAPIService.CreateProjectApiKey":                    consoleServer,
			"ProjectAPIService.DeleteProjectApiKey":                    consoleServer,
			"ProjectAPIService.ListProjectApiKeys":                     consoleServer,
			"ProjectAPIService.CreateOrganization":                     consoleServer,
			"ProjectAPIService.DeleteOrganization":                     consoleServer,
			"ProjectAPIService.GetOrganization":                        consoleServer,
			"ProjectAPIService.ListOrganizations":                      consoleServer,
			"ProjectAPIService.UpdateOrganization":                     consoleServer,
			"ProjectAPIService.CreateOrganizationOnboardingPortalLink": consoleServer,
			"ProjectAPIService.DeleteOrganizationOnboardingPortalLink": consoleServer,
			"ProjectAPIService.GetOrganizationOnboardingPortalLinks":   consoleServer,
			"ProjectAPIService.UpdateOrganizationOnboardingPortalLink": consoleServer,
			// WorkspaceAPI operations
			"WorkspaceAPIService.CreateWorkspace":       consoleServer,
			"WorkspaceAPIService.GetWorkspace":          consoleServer,
			"WorkspaceAPIService.ListWorkspaces":        consoleServer,
			"WorkspaceAPIService.UpdateWorkspace":       consoleServer,
			"WorkspaceAPIService.ListWorkspaceProjects": consoleServer,
			// EventsAPI operations
			"EventsAPIService.CreateEventStream": consoleServer,
			"EventsAPIService.DeleteEventStream": consoleServer,
			"EventsAPIService.ListEventStreams":  consoleServer,
			"EventsAPIService.SetEventStream":    consoleServer,
		}

		client.consoleClient = ory.NewAPIClient(consoleCfg)
	}

	// Initialize project client if project API key and slug are provided
	if cfg.ProjectAPIKey != "" && cfg.ProjectSlug != "" {
		// Use configurable URL template, defaulting to production
		projectAPIURL := cfg.ProjectAPIURL
		if projectAPIURL == "" {
			projectAPIURL = DefaultProjectAPIURL
		}
		// Format the URL template with the project slug and validate it
		formattedURL := fmt.Sprintf(projectAPIURL, cfg.ProjectSlug)
		parsedURL, err := urlx.Parse(formattedURL)
		if err != nil {
			return nil, fmt.Errorf("invalid project API URL %q: %w", formattedURL, err)
		}
		if parsedURL.Scheme != schemeHTTPS && parsedURL.Scheme != schemeHTTP {
			return nil, fmt.Errorf("invalid project API URL %q: must use http or https scheme", formattedURL)
		}

		projectCfg := ory.NewConfiguration()
		projectCfg.HTTPClient = client.httpClient
		projectCfg.UserAgent = cfg.UserAgent
		projectCfg.Host = parsedURL.Host
		projectCfg.Scheme = parsedURL.Scheme
		projectCfg.Servers = ory.ServerConfigurations{
			{URL: formattedURL},
		}
		projectCfg.AddDefaultHeader("Authorization", "Bearer "+cfg.ProjectAPIKey)
		client.projectClient = ory.NewAPIClient(projectCfg)
	}

	return client, nil
}

// ConsoleAPI returns the console API client.
func (c *OryClient) ConsoleAPI() *ory.APIClient {
	return c.consoleClient
}

// ProjectAPI returns the project API client.
func (c *OryClient) ProjectAPI() *ory.APIClient {
	return c.projectClient
}

// Config returns the client configuration.
func (c *OryClient) Config() OryClientConfig {
	return c.config
}

// ProjectID returns the configured project ID.
func (c *OryClient) ProjectID() string {
	return c.config.ProjectID
}

// WorkspaceID returns the configured workspace ID.
func (c *OryClient) WorkspaceID() string {
	return c.config.WorkspaceID
}

// ResolveProjectSlug resolves a project ID to its slug via the console API.
// Results are cached to avoid redundant API calls within a single Terraform run.
func (c *OryClient) ResolveProjectSlug(ctx context.Context, projectID string) (string, error) {
	if projectID == "" {
		return "", fmt.Errorf("project_id must not be empty")
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return "", err
	}
	if slug, ok := c.cachedSlugs.Load(projectID); ok {
		return slug.(string), nil
	}
	if c.consoleClient == nil {
		return "", fmt.Errorf("console API client not configured: workspace_api_key is required to resolve project_id to slug")
	}
	project, err := c.GetProject(ctx, projectID)
	if err != nil {
		return "", fmt.Errorf("resolving project slug for project %s: %w", projectID, err)
	}
	slug := project.GetSlug()
	c.cachedSlugs.Store(projectID, slug)
	return slug, nil
}

// ProjectClientForProject returns a project-scoped client for the given project ID.
// It resolves the project slug via the console API and uses the provider's project API key.
func (c *OryClient) ProjectClientForProject(ctx context.Context, projectID string) (*OryClient, error) {
	slug, err := c.ResolveProjectSlug(ctx, projectID)
	if err != nil {
		return nil, err
	}
	apiKey := c.config.ProjectAPIKey
	if apiKey == "" {
		return nil, fmt.Errorf("project_api_key is required for project API operations (JWK, OAuth2, etc.): " +
			"set it on the provider or via ORY_PROJECT_API_KEY environment variable")
	}
	return c.WithProjectCredentials(slug, apiKey), nil
}

// WithProjectCredentials returns a new OryClient that uses the given project
// credentials. The returned client shares the console client with the parent
// but has its own isolated project client (lazily initialized).
// This avoids race conditions from mutating shared state and is safe for
// concurrent use by multiple resources with different credentials.
func (c *OryClient) WithProjectCredentials(slug, apiKey string) *OryClient {
	newConfig := c.config
	newConfig.ProjectSlug = slug
	newConfig.ProjectAPIKey = apiKey

	return &OryClient{
		config:          newConfig,
		allowedProjects: c.allowedProjects,
		httpClient:      c.httpClient,
		consoleClient:   c.consoleClient,
		// projectClient is nil — ensureProjectClient will lazily initialize it
		// projectClientMu and cachedProjects are zero-valued (valid)
	}
}

// buildProjectSet converts a slice of project IDs into a lookup set, trimming
// whitespace and dropping empty entries. Returns nil for an empty input so the
// allowlist is treated as "unset" (no restriction).
func buildProjectSet(ids []string) map[string]struct{} {
	if len(ids) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" {
			set[id] = struct{}{}
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

// checkProjectAllowed enforces the optional allowed_project_ids allowlist.
// When the allowlist is non-empty, any console operation targeting a project ID
// outside the list is refused before the request is sent. This bounds the blast
// radius of a workspace API key: a mis-pointed project_id (for example a
// production project) cannot be read or modified. When the allowlist is empty
// the check is a no-op and behavior is unchanged.
func (c *OryClient) checkProjectAllowed(projectID string) error {
	if len(c.allowedProjects) == 0 {
		return nil
	}
	if _, ok := c.allowedProjects[projectID]; ok {
		return nil
	}
	allowed := make([]string, 0, len(c.allowedProjects))
	for id := range c.allowedProjects {
		allowed = append(allowed, id)
	}
	sort.Strings(allowed)
	return fmt.Errorf("%w: project %q is not in the allowed_project_ids allowlist [%s]. "+
		"This guardrail prevents accidental changes to projects outside the allowlist, "+
		"such as production. Add the project ID to allowed_project_ids, or remove the "+
		"allowlist to disable this check",
		ErrProjectNotAllowed, projectID, strings.Join(allowed, ", "))
}

// ensureProjectClient lazily initializes the project API client.
// Returns an error with a helpful message if credentials are missing.
func (c *OryClient) ensureProjectClient() error {
	c.projectClientMu.Lock()
	defer c.projectClientMu.Unlock()

	if c.projectClient != nil {
		return nil
	}

	if c.config.ProjectSlug == "" || c.config.ProjectAPIKey == "" {
		return fmt.Errorf("project API client not configured: project_slug and project_api_key are required. " +
			"Set them on the provider or pass them as resource-level attributes (project_slug, project_api_key)")
	}

	projectAPIURL := c.config.ProjectAPIURL
	if projectAPIURL == "" {
		projectAPIURL = DefaultProjectAPIURL
	}
	formattedURL := fmt.Sprintf(projectAPIURL, c.config.ProjectSlug)
	parsedURL, err := urlx.Parse(formattedURL)
	if err != nil {
		return fmt.Errorf("invalid project API URL %q: %w", formattedURL, err)
	}
	if parsedURL.Scheme != schemeHTTPS && parsedURL.Scheme != schemeHTTP {
		return fmt.Errorf("invalid project API URL %q: must use http or https scheme", formattedURL)
	}

	projectCfg := ory.NewConfiguration()
	projectCfg.HTTPClient = c.rawHTTPClient()
	projectCfg.UserAgent = c.config.UserAgent
	projectCfg.Host = parsedURL.Host
	projectCfg.Scheme = parsedURL.Scheme
	projectCfg.Servers = ory.ServerConfigurations{
		{URL: formattedURL},
	}
	projectCfg.AddDefaultHeader("Authorization", "Bearer "+c.config.ProjectAPIKey)
	c.projectClient = ory.NewAPIClient(projectCfg)

	return nil
}

// rawHTTPClient returns the HTTP client that sends requests to the Ory API. A
// client built by NewOryClient always has one. A zero-valued OryClient, which
// only tests construct, falls back to the package default so its requests still
// retry an HTTP 429.
func (c *OryClient) rawHTTPClient() *http.Client {
	if c.httpClient != nil {
		return c.httpClient
	}
	return consoleHTTPClient
}

// requireConsoleClient returns an error wrapping ErrConsoleClientNotConfigured
// if the console API client is not initialized (no workspace API key).
// This prevents nil pointer panics when methods are called without credentials.
func (c *OryClient) requireConsoleClient(operation string) error {
	if c.consoleClient == nil {
		return fmt.Errorf("%s: %w. "+
			"This operation manages project configuration, which the Ory Console API "+
			"only performs with a workspace API key (ORY_WORKSPACE_API_KEY, ory_wak_...) "+
			"or a Console user access token from `ory auth` passed in its place; access "+
			"with a user token is limited by the user's project role. "+
			"A project API key (ory_pat_...) can manage project data such as identities and "+
			"OAuth2 clients, but cannot read or change project configuration. "+
			"To limit which projects a workspace key may touch, set allowed_project_ids. "+
			"See https://www.ory.com/docs/guides/manage-project-via-api",
			operation, ErrConsoleClientNotConfigured)
	}
	return nil
}

// =============================================================================
// Project Operations (Console API)
// =============================================================================

// CreateProject creates a new Ory project.
// Returns the project, HTTP response (for status code inspection), and any error.
func (c *OryClient) CreateProject(ctx context.Context, name, environment, homeRegion string) (*ory.Project, *http.Response, error) {
	if err := c.requireConsoleClient("creating project"); err != nil {
		return nil, nil, err
	}
	body := ory.CreateProjectBody{
		Name:        name,
		Environment: environment,
	}
	if c.config.WorkspaceID != "" {
		body.WorkspaceId = ory.PtrString(c.config.WorkspaceID)
	}
	if homeRegion != "" {
		body.HomeRegion = &homeRegion
	}

	project, httpResp, err := c.consoleClient.ProjectAPI.CreateProject(ctx).CreateProjectBody(body).Execute()
	return project, httpResp, err
}

// GetProject retrieves a project by ID.
func (c *OryClient) GetProject(ctx context.Context, projectID string) (*ory.Project, error) {
	if err := c.requireConsoleClient("getting project"); err != nil {
		return nil, err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	project, httpResp, err := c.consoleClient.ProjectAPI.GetProject(ctx, projectID).Execute()
	err = notFoundIfStatus(httpResp, err)
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return project, err
}

// DeleteProject purges a project.
func (c *OryClient) DeleteProject(ctx context.Context, projectID string) error {
	if err := c.requireConsoleClient("deleting project"); err != nil {
		return err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return err
	}
	httpResp, err := c.consoleClient.ProjectAPI.PurgeProject(ctx, projectID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return err
}

// PatchProject applies JSON Patch operations to a project.
// The response is automatically cached to avoid stale GetProject reads.
// Calls against the same project_id are serialized because the API merges
// patches against the current project revision and concurrent requests can
// silently drop writes from a stale revision.
func (c *OryClient) PatchProject(ctx context.Context, projectID string, patches []ory.JsonPatch) (*ory.SuccessfulProjectUpdate, error) {
	if err := c.requireConsoleClient("patching project"); err != nil {
		return nil, err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	mu := c.patchProjectMutex(projectID)
	mu.Lock()
	defer mu.Unlock()
	result, httpResp, err := c.consoleClient.ProjectAPI.PatchProject(ctx, projectID).
		JsonPatch(patches).
		Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		// The raw SDK error for a project patch is just the bare HTTP status
		// (e.g. "403 Forbidden") with no body, so a rejected setting surfaces
		// with zero diagnostic detail. wrapAPIError parses the response body and
		// recognizes feature_not_available errors — e.g. enabling the OIDC
		// auto-link policy on a project whose plan lacks the "Auto Link Policy"
		// feature returns a 403 whose reason names the feature and links to
		// pricing. Wrap it so that reason and the request ID reach the user, the
		// same treatment every other console operation already gets.
		return result, wrapAPIError(err, "patching project")
	}
	if result != nil {
		project := result.GetProject()
		c.cachedProjects.Store(projectID, &project)
	}
	return result, nil
}

// GetCachedProject returns the cached project state from the last PatchProject call.
// Returns nil if no cached state exists for this project.
func (c *OryClient) GetCachedProject(projectID string) *ory.Project {
	if v, ok := c.cachedProjects.Load(projectID); ok {
		return v.(*ory.Project)
	}
	return nil
}

// ProjectPatchBuilder computes the JSON Patch operations for one attempt of
// PatchProjectWith from the project that attempt patches. An operation that
// addresses an array element by index, for example .../hooks/2, is therefore
// computed from the same revision it is applied to. Returning no operations
// skips the PATCH.
type ProjectPatchBuilder func(project *ory.Project) ([]ory.JsonPatch, error)

// PatchProjectWith is PatchProject for a read-modify-write of the project
// document. Each attempt sends the operations with the revision ID of the
// project they were built from, through PATCH /projects/{id}/revision/{rev}.
// The API answers HTTP 409 when another write has created a newer revision.
// A conflict re-reads the project and rebuilds the operations, so an index
// from a stale view is never applied to an array that has changed.
//
// The first attempt starts from the cached PatchProject response if there is
// one, because GetProject can lag behind a write this client just made. The
// read and the patch run under the per-project patch mutex, so no other patch
// from this provider lands between them. Only a writer outside this provider
// causes a conflict.
//
// It returns nil when build returns no operations.
func (c *OryClient) PatchProjectWith(ctx context.Context, projectID string, build ProjectPatchBuilder) (*ory.SuccessfulProjectUpdate, error) {
	const operation = "patching project"
	if err := c.requireConsoleClient(operation); err != nil {
		return nil, err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	mu := c.patchProjectMutex(projectID)
	mu.Lock()
	defer mu.Unlock()

	const maxAttempts = 3
	project := c.GetCachedProject(projectID)
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if project == nil {
			var err error
			if project, err = c.GetProject(ctx, projectID); err != nil {
				return nil, err
			}
		}
		patches, err := build(project)
		if err != nil || len(patches) == 0 {
			return nil, err
		}
		result, httpResp, err := c.consoleClient.ProjectAPI.PatchProjectWithRevision(ctx, projectID, project.GetRevisionId()).
			JsonPatch(patches).
			Execute()
		if httpResp != nil {
			_ = httpResp.Body.Close()
		}
		if err == nil {
			updated := result.GetProject()
			c.cachedProjects.Store(projectID, &updated)
			return result, nil
		}
		lastErr = wrapAPIError(err, operation)
		if httpResp == nil || httpResp.StatusCode != http.StatusConflict {
			return nil, lastErr
		}
		// Another writer created a newer revision after the project was
		// read. Drop the cached copy, which is now known to be stale, so a
		// later operation does not start from it when this one ends without
		// a PATCH. Then re-read the project and rebuild the operations.
		c.cachedProjects.Delete(projectID)
		project = nil
	}
	return nil, lastErr
}

// doConsoleRawRequest issues a request against a console API endpoint that is
// missing from the generated client-go SDK, with the standard auth headers. A
// non-nil payload is sent as JSON. The caller owns the response body.
//
// The client's transport retries an HTTP 429, so this method only reports the
// one that survives every retry. bytes.Reader gives the request a GetBody, so
// the transport can replay the payload on each attempt.
func (c *OryClient) doConsoleRawRequest(ctx context.Context, operation, method, endpoint string, payload []byte) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.config.WorkspaceAPIKey)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.config.UserAgent != "" {
		req.Header.Set("User-Agent", c.config.UserAgent)
	}
	resp, err := c.rawHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		respBody, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%s: 429 Too Many Requests after %d retries: %s",
			operation, c.config.maxRetries(), strings.TrimSpace(string(respBody)))
	}
	return resp, nil
}

// normalizedProjectResponse is the subset of the console API's normalized
// project representation the provider needs: the current revision as a raw
// map, since the generated SDK has no model for these endpoints.
type normalizedProjectResponse struct {
	CurrentRevision map[string]interface{} `json:"current_revision"`
}

// GetProjectNormalizedRevision fetches the project's current normalized
// revision via GET /normalized/projects/{id}. Unlike the project document,
// the normalized revision exposes top-level revision columns such as
// disable_account_experience_welcome_screen, which no document read reports.
// The endpoint is not part of the generated client-go SDK, so the request is
// issued directly against the console API, mirroring SetProjectEnvironment.
func (c *OryClient) GetProjectNormalizedRevision(ctx context.Context, projectID string) (map[string]interface{}, error) {
	const operation = "getting normalized project revision"
	if c.consoleClient == nil {
		return nil, fmt.Errorf("%s: %w. Set workspace_api_key (ORY_WORKSPACE_API_KEY)",
			operation, ErrConsoleClientNotConfigured)
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}

	endpoint := strings.TrimRight(c.config.ConsoleAPIURL, "/") + "/normalized/projects/" + url.PathEscape(projectID)
	resp, err := c.doConsoleRawRequest(ctx, operation, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, wrapAPIError(err, operation)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading normalized project response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, wrapAPIError(fmt.Errorf("unexpected status %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), operation)
	}

	var parsed normalizedProjectResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decoding normalized project response: %w", err)
	}
	if parsed.CurrentRevision == nil {
		return nil, fmt.Errorf("%s: response has no current_revision", operation)
	}
	return parsed.CurrentRevision, nil
}

// RevisionPatchBuilder computes the JSON Patch operations for one attempt of
// PatchProjectRevisionWith. It receives the revision that attempt patches, so
// an operation that addresses a revision array by index, for example
// /scim_clients/2, is computed from the same revision it is applied to.
// Returning no operations skips the PATCH for that attempt.
type RevisionPatchBuilder func(revision map[string]interface{}) ([]ory.JsonPatch, error)

// PatchProjectRevision applies JSON Patch operations to the project's current
// normalized revision via PATCH /normalized/projects/{id}/revision/{rev}. A
// few settings are top-level revision columns with no key in the per-service
// config documents (e.g. disable_account_experience_welcome_screen); both the
// document-based PatchProject and the document-shaped
// PATCH /projects/{id}/revision/{rev} accept writes to them with HTTP 200 and
// silently discard them, because unknown document fields are dropped. Only
// this normalized endpoint patches the revision columns themselves. Revision
// columns carry over into revisions created by later document patches, so a
// value set here persists.
//
// The endpoint is compare-and-swap on the revision ID and answers HTTP 409
// when the supplied revision is stale, so each attempt resolves the current
// revision first and conflicts are retried. It shares PatchProject's
// per-project mutex, which leaves only out-of-band writers as a conflict
// source. Like SetProjectEnvironment, the endpoint is missing from the
// generated SDK and is called directly.
//
// The operations are fixed, so this suits a write whose paths do not depend
// on the current revision. A read-modify-write on a revision array, such as
// scim_clients, uses PatchProjectRevisionWith so the paths are rebuilt after
// a conflict.
func (c *OryClient) PatchProjectRevision(ctx context.Context, projectID string, patches []ory.JsonPatch) error {
	_, err := c.PatchProjectRevisionWith(ctx, projectID, func(map[string]interface{}) ([]ory.JsonPatch, error) {
		return patches, nil
	})
	return err
}

// PatchProjectRevisionWith is PatchProjectRevision for a read-modify-write.
// build runs on every attempt against the revision that attempt targets, so a
// stale-revision conflict re-reads the revision and rebuilds the operations
// instead of replaying operations computed against the old one. The read and
// the patch run under the per-project mutex, which serializes the resources
// in one apply that all modify the same revision array.
//
// It returns the revision the API reports after the patch. When build returns
// no operations nothing is sent, and the revision that was read is returned.
func (c *OryClient) PatchProjectRevisionWith(ctx context.Context, projectID string, build RevisionPatchBuilder) (map[string]interface{}, error) {
	const operation = "patching project revision"
	if c.consoleClient == nil {
		return nil, fmt.Errorf("%s: %w. Set workspace_api_key (ORY_WORKSPACE_API_KEY)",
			operation, ErrConsoleClientNotConfigured)
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	mu := c.patchProjectMutex(projectID)
	mu.Lock()
	defer mu.Unlock()

	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		revision, err := c.GetProjectNormalizedRevision(ctx, projectID)
		if err != nil {
			return nil, err
		}
		revisionID, _ := revision["id"].(string)
		if revisionID == "" {
			return nil, fmt.Errorf("%s: current revision has no id", operation)
		}
		patches, err := build(revision)
		if err != nil {
			return nil, err
		}
		if len(patches) == 0 {
			return revision, nil
		}
		payload, err := json.Marshal(patches)
		if err != nil {
			return nil, fmt.Errorf("encoding revision patch request: %w", err)
		}

		endpoint := strings.TrimRight(c.config.ConsoleAPIURL, "/") + "/normalized/projects/" +
			url.PathEscape(projectID) + "/revision/" + url.PathEscape(revisionID)
		resp, err := c.doConsoleRawRequest(ctx, operation, http.MethodPatch, endpoint, payload)
		if err != nil {
			return nil, wrapAPIError(err, operation)
		}
		body, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("reading revision patch response: %w", readErr)
		}
		if resp.StatusCode == http.StatusOK {
			return c.revisionFromPatchResponse(ctx, projectID, body)
		}
		lastErr = fmt.Errorf("unexpected status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		if resp.StatusCode != http.StatusConflict {
			return nil, wrapAPIError(lastErr, operation)
		}
		// Stale revision: an out-of-band update created a newer one between
		// resolving the ID and patching. Loop to re-resolve, rebuild, and retry.
	}
	return nil, wrapAPIError(lastErr, operation)
}

// revisionFromPatchResponse returns the current_revision carried by a
// successful revision PATCH. The endpoint answers with the whole normalized
// project, the same shape GET /normalized/projects/{id} returns. A response
// without one falls back to a fresh read, so callers always get the
// post-patch revision.
func (c *OryClient) revisionFromPatchResponse(ctx context.Context, projectID string, body []byte) (map[string]interface{}, error) {
	var parsed normalizedProjectResponse
	if err := json.Unmarshal(body, &parsed); err == nil && parsed.CurrentRevision != nil {
		return parsed.CurrentRevision, nil
	}
	return c.GetProjectNormalizedRevision(ctx, projectID)
}

// SetProjectEnvironment changes a project's environment tier (dev, stage, prod)
// in place via the Console API's PUT /projects/{id}/environment endpoint — the
// same call the Ory Console makes.
//
// PatchProject cannot do this: it patches the project *configuration* and
// silently ignores the top-level environment field (it returns 200 without
// changing anything). This dedicated endpoint updates the environment directly.
// The change is validated server-side: the project must belong to a workspace,
// the workspace subscription must permit the target tier, and any
// environment-specific configuration options must be compatible with the target
// environment. A workspace API key is an accepted caller.
//
// The endpoint is not part of the generated client-go SDK, so the request is
// issued directly against the console API, mirroring ListWorkspaceIdentitySchemas.
// A successful (HTTP 200) call is the success signal; callers read the resulting
// state via GetProject, which reflects the new environment immediately.
func (c *OryClient) SetProjectEnvironment(ctx context.Context, projectID, environment string) error {
	if c.consoleClient == nil {
		return fmt.Errorf("setting project environment: %w. "+
			"Set workspace_api_key (ORY_WORKSPACE_API_KEY)", ErrConsoleClientNotConfigured)
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return err
	}

	endpoint := strings.TrimRight(c.config.ConsoleAPIURL, "/") + "/projects/" + url.PathEscape(projectID) + "/environment"
	payload, err := json.Marshal(map[string]string{"environment": environment})
	if err != nil {
		return fmt.Errorf("encoding set-environment request: %w", err)
	}

	resp, err := c.doConsoleRawRequest(ctx, "setting project environment", http.MethodPut, endpoint, payload)
	if err != nil {
		return wrapAPIError(err, "setting project environment")
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading set-environment response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return wrapAPIError(fmt.Errorf("unexpected status %d: %s", resp.StatusCode, strings.TrimSpace(string(body))),
			"setting project environment")
	}
	// The endpoint returns the updated project, but its serialization omits
	// fields the SDK's Project model requires, so the body is intentionally not
	// parsed — the 200 status is authoritative.
	return nil
}

// =============================================================================
// Workspace Operations (Console API)
// =============================================================================

// CreateWorkspace creates a new workspace.
func (c *OryClient) CreateWorkspace(ctx context.Context, name string) (*ory.Workspace, error) {
	if err := c.requireConsoleClient("creating workspace"); err != nil {
		return nil, err
	}
	body := ory.CreateWorkspaceBody{
		Name: name,
	}
	workspace, httpResp, err := c.consoleClient.WorkspaceAPI.CreateWorkspace(ctx).CreateWorkspaceBody(body).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return workspace, err
}

// GetWorkspace retrieves a workspace by ID.
// Note: Due to Ory API permission limitations, some API keys can list workspaces
// but not get a specific workspace. We fall back to listing and filtering if
// the direct GET fails with 403.
func (c *OryClient) GetWorkspace(ctx context.Context, workspaceID string) (*ory.Workspace, error) {
	if err := c.requireConsoleClient("getting workspace"); err != nil {
		return nil, err
	}
	workspace, httpResp, err := c.consoleClient.WorkspaceAPI.GetWorkspace(ctx, workspaceID).Execute()
	err = notFoundIfStatus(httpResp, err)
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		// Check if it's a 403 error - try fallback to list
		errStr := err.Error()
		if strings.Contains(errStr, "403") || strings.Contains(errStr, "Forbidden") {
			// Fall back to listing workspaces and finding by ID. The listing is
			// paginated, and every page has to be read before "absent" means
			// anything: callers treat absence as deletion, so stopping at the
			// first page would drop a live workspace from Terraform state.
			var pageToken string
			for {
				listReq := c.consoleClient.WorkspaceAPI.ListWorkspaces(ctx)
				if pageToken != "" {
					listReq = listReq.PageToken(pageToken)
				}
				listResp, listHttpResp, listErr := listReq.Execute()
				if listHttpResp != nil {
					_ = listHttpResp.Body.Close()
				}
				if listErr != nil {
					return nil, err // Return original error
				}
				for _, w := range listResp.Workspaces {
					if w.GetId() == workspaceID {
						return &w, nil
					}
				}
				next := listResp.GetNextPageToken()
				// A repeated token would loop forever; treat it as the end.
				if !listResp.GetHasNextPage() || next == "" || next == pageToken {
					break
				}
				pageToken = next
			}
			// Every page has been read and the workspace is not in any of them,
			// which is the same answer a 404 gives. Tag it so callers that must
			// tell "gone" from "failed" — see IsNotFoundStatus — get the same
			// signal on both paths.
			return nil, fmt.Errorf("%w: workspace %s not found", ErrNotFound, workspaceID)
		}
		return nil, err
	}
	return workspace, nil
}

// UpdateWorkspace updates a workspace.
func (c *OryClient) UpdateWorkspace(ctx context.Context, workspaceID, name string) (*ory.Workspace, error) {
	if err := c.requireConsoleClient("updating workspace"); err != nil {
		return nil, err
	}
	body := ory.UpdateWorkspaceBody{
		Name: name,
	}
	workspace, httpResp, err := c.consoleClient.WorkspaceAPI.UpdateWorkspace(ctx, workspaceID).UpdateWorkspaceBody(body).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return workspace, err
}

// GetProjectEnvironment retrieves the environment (prod, stage, dev) for a project.
func (c *OryClient) GetProjectEnvironment(ctx context.Context, projectID string) (string, error) {
	if c.consoleClient == nil {
		return "", fmt.Errorf("console API client not configured")
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return "", err
	}
	project, httpResp, err := c.consoleClient.ProjectAPI.GetProject(ctx, projectID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return "", err
	}
	return project.GetEnvironment(), nil
}

// =============================================================================
// Organization Operations (Console API with workspace key)
// Organizations require B2B features and a prod/stage project environment.
// =============================================================================

// CreateOrganization creates a new organization.
// Note: Organizations require:
// - An Ory Network plan with B2B features
// - Project environment set to "prod" or "stage" (NOT "dev")
func (c *OryClient) CreateOrganization(ctx context.Context, projectID, label string, domains []string) (*ory.Organization, error) {
	if c.consoleClient == nil {
		return nil, fmt.Errorf("creating organization: console API client not configured. " +
			"Organizations require workspace_api_key (ORY_WORKSPACE_API_KEY) to be set")
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}

	// Ory API requires domains to be an array, not null
	if domains == nil {
		domains = []string{}
	}

	body := ory.OrganizationBody{
		Label:   ory.PtrString(label),
		Domains: domains,
	}

	org, httpResp, err := c.consoleClient.ProjectAPI.CreateOrganization(ctx, projectID).OrganizationBody(body).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "creating organization")
	}
	return org, nil
}

// organizationRetryBaseDelay returns the configured backoff unit for the
// organization consistency retries, falling back to the production default.
func (c *OryClient) organizationRetryBaseDelay() time.Duration {
	if c.config.OrganizationRetryBaseDelay > 0 {
		return c.config.OrganizationRetryBaseDelay
	}
	return defaultOrganizationRetryBaseDelay
}

// GetOrganization retrieves an organization by ID.
// Includes retry logic to handle eventual consistency after organization creation.
func (c *OryClient) GetOrganization(ctx context.Context, projectID, orgID string) (*ory.Organization, error) {
	if c.consoleClient == nil {
		return nil, fmt.Errorf("reading organization: console API client not configured. " +
			"Set workspace_api_key (ORY_WORKSPACE_API_KEY)")
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}

	// Retry with backoff for 404 errors (eventual consistency)
	// Use 5 attempts with delays: 1s, 2s, 4s, 8s to handle slow propagation
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		resp, httpResp, err := c.consoleClient.ProjectAPI.GetOrganization(ctx, projectID, orgID).Execute()
		err = notFoundIfStatus(httpResp, err)
		if httpResp != nil {
			_ = httpResp.Body.Close()
		}
		if err == nil {
			return &resp.Organization, nil
		}

		lastErr = err
		errStr := err.Error()

		// Only retry on 404 errors (eventual consistency)
		if !strings.Contains(errStr, "404") && !strings.Contains(errStr, "Not Found") {
			return nil, wrapAPIError(err, "reading organization")
		}

		// Wait before retry (exponential backoff: 1s, 2s, 4s, 8s)
		if attempt < 4 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * c.organizationRetryBaseDelay()):
			}
		}
	}

	return nil, wrapAPIError(lastErr, "reading organization")
}

// UpdateOrganization updates an organization.
func (c *OryClient) UpdateOrganization(ctx context.Context, projectID, orgID, label string, domains []string) (*ory.Organization, error) {
	if c.consoleClient == nil {
		return nil, fmt.Errorf("updating organization: console API client not configured. " +
			"Set workspace_api_key (ORY_WORKSPACE_API_KEY)")
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}

	// Ory API requires domains to be an array, not null
	if domains == nil {
		domains = []string{}
	}

	body := ory.OrganizationBody{
		Label:   ory.PtrString(label),
		Domains: domains,
	}

	// Retry with backoff for 404 errors (eventual consistency)
	// Use 5 attempts with delays: 1s, 2s, 4s, 8s to handle slow propagation
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		org, httpResp, err := c.consoleClient.ProjectAPI.UpdateOrganization(ctx, projectID, orgID).OrganizationBody(body).Execute()
		if httpResp != nil {
			_ = httpResp.Body.Close()
		}
		if err == nil {
			return org, nil
		}

		lastErr = err
		errStr := err.Error()

		// Only retry on 404 errors (eventual consistency)
		if !strings.Contains(errStr, "404") && !strings.Contains(errStr, "Not Found") {
			return nil, wrapAPIError(err, "updating organization")
		}

		// Wait before retry (exponential backoff: 1s, 2s, 4s, 8s)
		if attempt < 4 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * time.Second):
			}
		}
	}

	return nil, wrapAPIError(lastErr, "updating organization")
}

// DeleteOrganization deletes an organization.
func (c *OryClient) DeleteOrganization(ctx context.Context, projectID, orgID string) error {
	if c.consoleClient == nil {
		return fmt.Errorf("deleting organization: console API client not configured. " +
			"Set workspace_api_key (ORY_WORKSPACE_API_KEY)")
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return err
	}
	httpResp, err := c.consoleClient.ProjectAPI.DeleteOrganization(ctx, projectID, orgID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return wrapAPIError(err, "deleting organization")
}

// =============================================================================
// Identity Operations (Project API)
// =============================================================================

// CreateIdentity creates a new identity. The client's transport retries an
// HTTP 429, so a rate limit only reaches the caller once every retry is spent.
func (c *OryClient) CreateIdentity(ctx context.Context, body ory.CreateIdentityBody) (*ory.Identity, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("creating identity: %w", err)
	}
	identity, httpResp, err := c.projectClient.IdentityAPI.CreateIdentity(ctx).CreateIdentityBody(body).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return identity, err
}

// GetIdentity retrieves an identity by ID.
func (c *OryClient) GetIdentity(ctx context.Context, identityID string) (*ory.Identity, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("getting identity: %w", err)
	}
	identity, httpResp, err := c.projectClient.IdentityAPI.GetIdentity(ctx, identityID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return identity, err
}

// UpdateIdentity updates an identity.
func (c *OryClient) UpdateIdentity(ctx context.Context, identityID string, body ory.UpdateIdentityBody) (*ory.Identity, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("updating identity: %w", err)
	}
	identity, httpResp, err := c.projectClient.IdentityAPI.UpdateIdentity(ctx, identityID).UpdateIdentityBody(body).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return identity, err
}

// DeleteIdentity deletes an identity.
func (c *OryClient) DeleteIdentity(ctx context.Context, identityID string) error {
	if err := c.ensureProjectClient(); err != nil {
		return fmt.Errorf("deleting identity: %w", err)
	}
	httpResp, err := c.projectClient.IdentityAPI.DeleteIdentity(ctx, identityID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return err
}

// =============================================================================
// OAuth2 Client Operations (Project API)
// =============================================================================

// CreateOAuth2Client creates a new OAuth2 client.
func (c *OryClient) CreateOAuth2Client(ctx context.Context, oauthClient ory.OAuth2Client) (*ory.OAuth2Client, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("creating OAuth2 client: %w", err)
	}
	result, httpResp, err := c.projectClient.OAuth2API.CreateOAuth2Client(ctx).OAuth2Client(oauthClient).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return result, wrapAPIError(err, "creating OAuth2 client")
}

// GetOAuth2Client retrieves an OAuth2 client by ID.
func (c *OryClient) GetOAuth2Client(ctx context.Context, clientID string) (*ory.OAuth2Client, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("reading OAuth2 client: %w", err)
	}
	oauthClient, httpResp, err := c.projectClient.OAuth2API.GetOAuth2Client(ctx, clientID).Execute()
	err = notFoundIfStatus(httpResp, err)
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return oauthClient, wrapAPIError(err, "reading OAuth2 client")
}

// UpdateOAuth2Client updates an OAuth2 client.
func (c *OryClient) UpdateOAuth2Client(ctx context.Context, clientID string, oauthClient ory.OAuth2Client) (*ory.OAuth2Client, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("updating OAuth2 client: %w", err)
	}
	result, httpResp, err := c.projectClient.OAuth2API.SetOAuth2Client(ctx, clientID).OAuth2Client(oauthClient).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return result, wrapAPIError(err, "updating OAuth2 client")
}

// DeleteOAuth2Client deletes an OAuth2 client.
func (c *OryClient) DeleteOAuth2Client(ctx context.Context, clientID string) error {
	if err := c.ensureProjectClient(); err != nil {
		return fmt.Errorf("deleting OAuth2 client: %w", err)
	}
	httpResp, err := c.projectClient.OAuth2API.DeleteOAuth2Client(ctx, clientID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return wrapAPIError(err, "deleting OAuth2 client")
}

// =============================================================================
// Project API Key Operations (Console API)
// =============================================================================

// CreateProjectAPIKey creates a new API key for a project.
func (c *OryClient) CreateProjectAPIKey(ctx context.Context, projectID string, body ory.CreateProjectApiKeyBody) (*ory.ProjectApiKey, error) {
	if err := c.requireConsoleClient("creating project API key"); err != nil {
		return nil, err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	key, httpResp, err := c.consoleClient.ProjectAPI.CreateProjectApiKey(ctx, projectID).CreateProjectApiKeyBody(body).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return key, err
}

// ListProjectAPIKeys lists all API keys for a project.
func (c *OryClient) ListProjectAPIKeys(ctx context.Context, projectID string) ([]ory.ProjectApiKey, error) {
	if err := c.requireConsoleClient("listing project API keys"); err != nil {
		return nil, err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	keys, httpResp, err := c.consoleClient.ProjectAPI.ListProjectApiKeys(ctx, projectID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return keys, err
}

const (
	// serverErrorRetries is how many more times DeleteProjectAPIKey sends a
	// request that the console API failed with a 5xx.
	serverErrorRetries = 3
	// serverErrorBackoff is the first wait between those attempts. It doubles
	// on each further attempt.
	serverErrorBackoff = 1 * time.Second
)

// DeleteProjectAPIKey deletes an API key, and retries a server error. A rate
// limit needs no handling here: the client's transport already retries an
// HTTP 429, so one that reaches this code has spent every retry.
func (c *OryClient) DeleteProjectAPIKey(ctx context.Context, projectID, keyID string) error {
	if err := c.requireConsoleClient("deleting project API key"); err != nil {
		return err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return err
	}
	var lastErr error
	backoff := serverErrorBackoff

	for attempt := 0; attempt <= serverErrorRetries; attempt++ {
		httpResp, err := c.consoleClient.ProjectAPI.DeleteProjectApiKey(ctx, projectID, keyID).Execute()
		if httpResp != nil {
			_ = httpResp.Body.Close()
		}

		if err == nil {
			return nil
		}

		lastErr = err

		// Only retry on 5xx errors
		if !isRetryableError(err) {
			return err
		}

		if attempt == serverErrorRetries {
			break
		}

		// Wait before retrying
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
			backoff *= 2 // Exponential backoff
		}
	}

	return fmt.Errorf("deleting API key: failed after %d retries: %w", serverErrorRetries, lastErr)
}

// =============================================================================
// JSON Web Key Set Operations (Project API)
// =============================================================================

// CreateJsonWebKeySet creates a new JWK set.
func (c *OryClient) CreateJsonWebKeySet(ctx context.Context, setID string, body ory.CreateJsonWebKeySet) (*ory.JsonWebKeySet, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("creating JWK set: %w", err)
	}
	jwks, httpResp, err := c.projectClient.JwkAPI.CreateJsonWebKeySet(ctx, setID).CreateJsonWebKeySet(body).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return jwks, err
}

// SetJsonWebKeySet replaces every key in a JWK set with the given keys,
// creating the set when it does not exist.
func (c *OryClient) SetJsonWebKeySet(ctx context.Context, setID string, body ory.JsonWebKeySet) (*ory.JsonWebKeySet, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("setting JWK set: %w", err)
	}
	jwks, httpResp, err := c.projectClient.JwkAPI.SetJsonWebKeySet(ctx, setID).JsonWebKeySet(body).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "setting JWK set")
	}
	return jwks, nil
}

// GetJsonWebKeySet retrieves a JWK set by ID.
func (c *OryClient) GetJsonWebKeySet(ctx context.Context, setID string) (*ory.JsonWebKeySet, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("reading JWK set: %w", err)
	}
	jwks, httpResp, err := c.projectClient.JwkAPI.GetJsonWebKeySet(ctx, setID).Execute()
	err = notFoundIfStatus(httpResp, err)
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return jwks, err
}

// DeleteJsonWebKeySet deletes a JWK set.
func (c *OryClient) DeleteJsonWebKeySet(ctx context.Context, setID string) error {
	if err := c.ensureProjectClient(); err != nil {
		return fmt.Errorf("deleting JWK set: %w", err)
	}
	httpResp, err := c.projectClient.JwkAPI.DeleteJsonWebKeySet(ctx, setID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return err
}

// =============================================================================
// Relationship Operations (Project API - Ory Keto)
// =============================================================================

// CreateRelationship creates a new relationship tuple.
func (c *OryClient) CreateRelationship(ctx context.Context, body ory.CreateRelationshipBody) (*ory.Relationship, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("creating relationship: %w", err)
	}
	rel, httpResp, err := c.projectClient.RelationshipAPI.CreateRelationship(ctx).CreateRelationshipBody(body).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return rel, wrapAPIError(err, "creating relationship")
}

// RelationshipSubject is the subject a relationship query matches: a subject
// ID or a subject set, never both. The zero value matches any subject.
//
// A subject set is sent as all three of its fields, the relation included when
// it is empty, as it is for a subject set such as User:alice. The API answers
// HTTP 400 when a query has only one or two of the three.
type RelationshipSubject struct {
	ID  *string
	Set *ory.SubjectSet
}

// GetRelationships queries relationships.
func (c *OryClient) GetRelationships(ctx context.Context, namespace string, object *string, relation *string, subject RelationshipSubject) (*ory.Relationships, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("getting relationships: %w", err)
	}
	req := c.projectClient.RelationshipAPI.GetRelationships(ctx).Namespace(namespace)
	if object != nil {
		req = req.Object(*object)
	}
	if relation != nil {
		req = req.Relation(*relation)
	}
	if subject.ID != nil {
		req = req.SubjectId(*subject.ID)
	}
	if subject.Set != nil {
		req = req.SubjectSetNamespace(subject.Set.Namespace).
			SubjectSetObject(subject.Set.Object).
			SubjectSetRelation(subject.Set.Relation)
	}
	rels, httpResp, err := req.Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return rels, wrapAPIError(err, "getting relationships")
}

// DeleteRelationships deletes every relationship matching the query. A field
// left unset is not filtered on, so a query with the zero RelationshipSubject
// deletes the relationships of every subject.
func (c *OryClient) DeleteRelationships(ctx context.Context, namespace string, object *string, relation *string, subject RelationshipSubject) error {
	if err := c.ensureProjectClient(); err != nil {
		return fmt.Errorf("deleting relationships: %w", err)
	}
	req := c.projectClient.RelationshipAPI.DeleteRelationships(ctx).Namespace(namespace)
	if object != nil {
		req = req.Object(*object)
	}
	if relation != nil {
		req = req.Relation(*relation)
	}
	if subject.ID != nil {
		req = req.SubjectId(*subject.ID)
	}
	if subject.Set != nil {
		req = req.SubjectSetNamespace(subject.Set.Namespace).
			SubjectSetObject(subject.Set.Object).
			SubjectSetRelation(subject.Set.Relation)
	}
	httpResp, err := req.Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return wrapAPIError(err, "deleting relationships")
}

// =============================================================================
// Event Stream Operations (Console API)
// =============================================================================

// CreateEventStream creates a new event stream for a project.
func (c *OryClient) CreateEventStream(ctx context.Context, projectID string, body ory.CreateEventStreamBody) (*ory.EventStream, error) {
	if err := c.requireConsoleClient("creating event stream"); err != nil {
		return nil, err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	stream, httpResp, err := c.consoleClient.EventsAPI.CreateEventStream(ctx, projectID).CreateEventStreamBody(body).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "creating event stream")
	}
	return stream, nil
}

// GetEventStream retrieves an event stream by listing all and filtering by ID.
// The Ory API does not have a direct GET endpoint for event streams.
func (c *OryClient) GetEventStream(ctx context.Context, projectID, streamID string) (*ory.EventStream, error) {
	if err := c.requireConsoleClient("getting event stream"); err != nil {
		return nil, err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	list, httpResp, err := c.consoleClient.EventsAPI.ListEventStreams(ctx, projectID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "listing event streams")
	}

	for _, s := range list.GetEventStreams() {
		if s.GetId() == streamID {
			return &s, nil
		}
	}
	return nil, fmt.Errorf("event stream %s not found in project %s", streamID, projectID)
}

// SetEventStream updates an event stream.
func (c *OryClient) SetEventStream(ctx context.Context, projectID, streamID string, body ory.SetEventStreamBody) (*ory.EventStream, error) {
	if err := c.requireConsoleClient("updating event stream"); err != nil {
		return nil, err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	stream, httpResp, err := c.consoleClient.EventsAPI.SetEventStream(ctx, projectID, streamID).SetEventStreamBody(body).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "updating event stream")
	}
	return stream, nil
}

// DeleteEventStream deletes an event stream.
func (c *OryClient) DeleteEventStream(ctx context.Context, projectID, streamID string) error {
	if err := c.requireConsoleClient("deleting event stream"); err != nil {
		return err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return err
	}
	httpResp, err := c.consoleClient.EventsAPI.DeleteEventStream(ctx, projectID, streamID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return wrapAPIError(err, "deleting event stream")
}

// ListEventStreams lists all event streams for a project.
func (c *OryClient) ListEventStreams(ctx context.Context, projectID string) ([]ory.EventStream, error) {
	if err := c.requireConsoleClient("listing event streams"); err != nil {
		return nil, err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	list, httpResp, err := c.consoleClient.EventsAPI.ListEventStreams(ctx, projectID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "listing event streams")
	}
	return list.GetEventStreams(), nil
}

// =============================================================================
// Trusted OAuth2 JWT Grant Issuer Operations (Project API)
// =============================================================================

// TrustOAuth2JwtGrantIssuer creates a new trust relationship for a JWT issuer.
func (c *OryClient) TrustOAuth2JwtGrantIssuer(ctx context.Context, body ory.TrustOAuth2JwtGrantIssuer) (*ory.TrustedOAuth2JwtGrantIssuer, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("trusting JWT grant issuer: %w", err)
	}
	issuer, httpResp, err := c.projectClient.OAuth2API.TrustOAuth2JwtGrantIssuer(ctx).TrustOAuth2JwtGrantIssuer(body).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "trusting JWT grant issuer")
	}
	return issuer, nil
}

// GetTrustedOAuth2JwtGrantIssuer retrieves a trusted JWT grant issuer by ID.
func (c *OryClient) GetTrustedOAuth2JwtGrantIssuer(ctx context.Context, id string) (*ory.TrustedOAuth2JwtGrantIssuer, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("getting trusted JWT grant issuer: %w", err)
	}
	issuer, httpResp, err := c.projectClient.OAuth2API.GetTrustedOAuth2JwtGrantIssuer(ctx, id).Execute()
	err = notFoundIfStatus(httpResp, err)
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "getting trusted JWT grant issuer")
	}
	return issuer, nil
}

// DeleteTrustedOAuth2JwtGrantIssuer deletes a trusted JWT grant issuer.
func (c *OryClient) DeleteTrustedOAuth2JwtGrantIssuer(ctx context.Context, id string) error {
	if err := c.ensureProjectClient(); err != nil {
		return fmt.Errorf("deleting trusted JWT grant issuer: %w", err)
	}
	httpResp, err := c.projectClient.OAuth2API.DeleteTrustedOAuth2JwtGrantIssuer(ctx, id).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return wrapAPIError(err, "deleting trusted JWT grant issuer")
}

// ListTrustedOAuth2JwtGrantIssuers lists all trusted JWT grant issuers.
func (c *OryClient) ListTrustedOAuth2JwtGrantIssuers(ctx context.Context) ([]ory.TrustedOAuth2JwtGrantIssuer, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("listing trusted JWT grant issuers: %w", err)
	}
	issuers, httpResp, err := c.projectClient.OAuth2API.ListTrustedOAuth2JwtGrantIssuers(ctx).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "listing trusted JWT grant issuers")
	}
	return issuers, nil
}

// =============================================================================
// OIDC Dynamic Client Registration (Project API)
// =============================================================================

// CreateOIDCDynamicClient registers a new dynamic OAuth2 client via RFC 7591.
func (c *OryClient) CreateOIDCDynamicClient(ctx context.Context, oauthClient ory.OAuth2Client) (*ory.OAuth2Client, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("creating OIDC dynamic client: %w", err)
	}
	result, httpResp, err := c.projectClient.OidcAPI.CreateOidcDynamicClient(ctx).OAuth2Client(oauthClient).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "creating OIDC dynamic client")
	}
	return result, nil
}

// GetOIDCDynamicClient retrieves a dynamic client by ID.
// Uses the admin OAuth2 API (/admin/clients/{id}) instead of the RFC 7592 endpoint
// (/oauth2/register/{id}) because the RFC 7592 endpoint requires a registration_access_token
// which is only available at creation time. The admin API uses the project API key.
func (c *OryClient) GetOIDCDynamicClient(ctx context.Context, clientID string) (*ory.OAuth2Client, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("getting OIDC dynamic client: %w", err)
	}
	result, httpResp, err := c.projectClient.OAuth2API.GetOAuth2Client(ctx, clientID).Execute()
	err = notFoundIfStatus(httpResp, err)
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "getting OIDC dynamic client")
	}
	return result, nil
}

// UpdateOIDCDynamicClient updates a dynamic client.
// Uses the admin OAuth2 API instead of RFC 7592 (see GetOIDCDynamicClient comment).
func (c *OryClient) UpdateOIDCDynamicClient(ctx context.Context, clientID string, oauthClient ory.OAuth2Client) (*ory.OAuth2Client, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("updating OIDC dynamic client: %w", err)
	}
	result, httpResp, err := c.projectClient.OAuth2API.SetOAuth2Client(ctx, clientID).OAuth2Client(oauthClient).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "updating OIDC dynamic client")
	}
	return result, nil
}

// DeleteOIDCDynamicClient deletes a dynamic client.
// Uses the admin OAuth2 API instead of RFC 7592 (see GetOIDCDynamicClient comment).
func (c *OryClient) DeleteOIDCDynamicClient(ctx context.Context, clientID string) error {
	if err := c.ensureProjectClient(); err != nil {
		return fmt.Errorf("deleting OIDC dynamic client: %w", err)
	}
	httpResp, err := c.projectClient.OAuth2API.DeleteOAuth2Client(ctx, clientID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	return wrapAPIError(err, "deleting OIDC dynamic client")
}

// =============================================================================
// List Operations for Data Sources
// =============================================================================

// ListOAuth2Clients lists all OAuth2 clients.
func (c *OryClient) ListOAuth2Clients(ctx context.Context) ([]ory.OAuth2Client, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("listing OAuth2 clients: %w", err)
	}
	clients, httpResp, err := c.projectClient.OAuth2API.ListOAuth2Clients(ctx).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "listing OAuth2 clients")
	}
	return clients, nil
}

// ListOrganizations lists all organizations in a project.
func (c *OryClient) ListOrganizations(ctx context.Context, projectID string) ([]ory.Organization, error) {
	if err := c.requireConsoleClient("listing organizations"); err != nil {
		return nil, err
	}
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	resp, httpResp, err := c.consoleClient.ProjectAPI.ListOrganizations(ctx, projectID).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "listing organizations")
	}
	return resp.Organizations, nil
}

// ListIdentitySchemas lists all identity schemas for a project, paginating
// through all pages using the Link header page_token cursor.
func (c *OryClient) ListIdentitySchemas(ctx context.Context) ([]ory.IdentitySchemaContainer, error) {
	if err := c.ensureProjectClient(); err != nil {
		return nil, fmt.Errorf("listing identity schemas: %w", err)
	}

	const pageSize = int64(250)
	var all []ory.IdentitySchemaContainer
	var pageToken *string

	for {
		req := c.projectClient.IdentityAPI.ListIdentitySchemas(ctx).PageSize(pageSize)
		if pageToken != nil {
			req = req.PageToken(*pageToken)
		}
		page, httpResp, err := req.Execute()
		if httpResp != nil {
			_ = httpResp.Body.Close()
		}
		if err != nil {
			return nil, wrapAPIError(err, "listing identity schemas")
		}
		all = append(all, page...)
		// Primary termination signal: absence of a "next" page_token in the
		// Link header. This is authoritative regardless of page size, so we
		// check it first. Using only len(page) < pageSize would stop early
		// if the API returns a partial page while still providing a cursor.
		next := parseLinkNextPageToken(httpResp)
		if next == "" {
			break
		}
		// Safety guard: if the server somehow returns an empty page with a
		// next cursor, stop to avoid an infinite loop.
		if len(page) == 0 {
			break
		}
		pageToken = &next
	}
	return all, nil
}

// parseLinkNextPageToken extracts the page_token query parameter from the
// "next" relation in an HTTP Link header. Returns "" if not present.
func parseLinkNextPageToken(resp *http.Response) string {
	if resp == nil {
		return ""
	}
	for _, link := range resp.Header.Values("Link") {
		for _, part := range strings.Split(link, ",") {
			part = strings.TrimSpace(part)
			// Format: <URL>; rel="next"
			semi := strings.Index(part, ";")
			if semi < 0 {
				continue
			}
			rawURL := strings.Trim(strings.TrimSpace(part[:semi]), "<>")
			rel := strings.TrimSpace(part[semi+1:])
			if !strings.Contains(rel, `"next"`) {
				continue
			}
			u, err := url.Parse(rawURL)
			if err != nil {
				continue
			}
			if tok := u.Query().Get("page_token"); tok != "" {
				return tok
			}
		}
	}
	return ""
}

// HasProjectClient reports whether the project API client is configured.
func (c *OryClient) HasProjectClient() bool {
	return c.config.ProjectSlug != "" && c.config.ProjectAPIKey != ""
}

// ProjectClientServes reports whether the project API client can answer for
// projectID. The client is bound to the provider's project, so it cannot when
// the provider sets project_id and projectID names another project. Without a
// provider project_id the binding is unknown, and the client is assumed to serve.
func (c *OryClient) ProjectClientServes(projectID string) bool {
	return c.HasProjectClient() && (c.config.ProjectID == "" || projectID == "" || projectID == c.config.ProjectID)
}

// HasConsoleClient reports whether the console API client is configured.
func (c *OryClient) HasConsoleClient() bool {
	return c.consoleClient != nil
}

// ListIdentitySchemasViaProject extracts identity schemas from the project
// config using the console API (workspace key). This does not require project
// API credentials and can be used during project bootstrap.
func (c *OryClient) ListIdentitySchemasViaProject(ctx context.Context, projectID string) ([]ory.IdentitySchemaContainer, error) {
	if c.consoleClient == nil {
		return nil, fmt.Errorf("console API client not configured: set workspace_api_key to use project_id lookups")
	}
	project, err := c.GetProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("getting project for schema lookup: %w", err)
	}
	return extractSchemasFromProjectConfig(ctx, project)
}

// consoleHTTPClient is the fallback for direct calls to the console API (the
// workspace identity-schemas endpoint) that the SDK does not yet expose. A
// client built by NewOryClient carries its own, so this one only serves a
// zero-valued OryClient. Its transport retries an HTTP 429 and guards a stalled
// upstream with a per-attempt response-header timeout. It is a variable so
// tests can override it.
var consoleHTTPClient = newOryHTTPClient(DefaultMaxRetries)

// managedIdentitySchema mirrors the response of the backoffice
// GET /identity-schemas endpoint. It is defined locally so the method does not
// depend on a specific client-go release exposing the operation.
type managedIdentitySchema struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentHash string `json:"content_hash"`
	BlobURL     string `json:"blob_url"`
}

// ListWorkspaceIdentitySchemas lists the workspace-managed identity schemas
// created by the workspace API key's owner via the console API
// (GET /identity-schemas). Unlike the project-config and Kratos strategies, it
// works during project bootstrap when only a workspace API key is configured:
// it returns workspace-scoped schemas that have not been added to any project.
//
// Schemas are keyed by their content hash (the canonical hash-based ID that the
// Kratos and project-config strategies also expose), and the full schema body
// is fetched from each entry's blob URL.
func (c *OryClient) ListWorkspaceIdentitySchemas(ctx context.Context) ([]ory.IdentitySchemaContainer, error) {
	if c.consoleClient == nil {
		return nil, fmt.Errorf("listing workspace identity schemas: %w. "+
			"Set workspace_api_key (ORY_WORKSPACE_API_KEY)", ErrConsoleClientNotConfigured)
	}

	endpoint := strings.TrimRight(c.config.ConsoleAPIURL, "/") + "/identity-schemas"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request for workspace identity schemas: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.config.WorkspaceAPIKey)
	req.Header.Set("Accept", "application/json")
	if c.config.UserAgent != "" {
		req.Header.Set("User-Agent", c.config.UserAgent)
	}

	// The client's transport retries an HTTP 429, so a rate limit only reaches
	// the caller once every retry is spent.
	resp, err := c.rawHTTPClient().Do(req)
	if err != nil {
		return nil, wrapAPIError(err, "listing workspace identity schemas")
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading workspace identity schemas response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, wrapAPIError(fmt.Errorf("unexpected status %d: %s", resp.StatusCode, strings.TrimSpace(string(body))),
			"listing workspace identity schemas")
	}

	var managed []managedIdentitySchema
	if err := json.Unmarshal(body, &managed); err != nil {
		return nil, fmt.Errorf("parsing workspace identity schemas response: %w", err)
	}

	result := make([]ory.IdentitySchemaContainer, 0, len(managed))
	for _, m := range managed {
		// Prefer the content hash so results match the canonical hash IDs that
		// the Kratos and project-config strategies expose. Fall back to the row
		// ID if the API ever omits the hash.
		id := m.ContentHash
		if id == "" {
			id = m.ID
		}
		container := ory.IdentitySchemaContainer{Id: id, Schema: map[string]interface{}{}}
		if strings.HasPrefix(m.BlobURL, schemeHTTPS+"://") {
			schemaObj, fetchErr := fetchSchemaFromURL(ctx, m.BlobURL)
			if fetchErr != nil {
				return nil, fmt.Errorf("fetching workspace schema %q content: %w", id, fetchErr)
			}
			container.Schema = schemaObj
		}
		result = append(result, container)
	}
	return result, nil
}

// extractSchemasFromProjectConfig reads the identity schemas array from the
// project's kratos config and converts each entry into an
// IdentitySchemaContainer. For base64-encoded schemas the content is decoded
// inline; for HTTPS URLs the content is fetched over HTTPS; preset schemas
// are returned with an empty schema body.
func extractSchemasFromProjectConfig(ctx context.Context, project *ory.Project) ([]ory.IdentitySchemaContainer, error) {
	if project.Services.Identity == nil {
		return nil, nil
	}
	configMap := project.Services.Identity.Config
	if configMap == nil {
		return nil, nil
	}
	identity, _ := configMap["identity"].(map[string]interface{})
	rawSchemas, _ := identity["schemas"].([]interface{})

	// First pass: decode base64/preset schemas synchronously and collect
	// HTTPS schemas that need network fetching.
	type httpsEntry struct {
		index int
		id    string
		url   string
	}
	result := make([]ory.IdentitySchemaContainer, 0, len(rawSchemas))
	var httpsFetches []httpsEntry

	for _, raw := range rawSchemas {
		s, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		id, _ := s["id"].(string)
		rawURL, _ := s["url"].(string)

		container := ory.IdentitySchemaContainer{Id: id}
		if slug, _ := s["slug"].(string); slug != "" {
			container.Slug = &slug
		}

		switch {
		case strings.HasPrefix(rawURL, "base64://"):
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(rawURL, "base64://"))
			if err != nil {
				return nil, fmt.Errorf("decoding base64 schema %q: %w", id, err)
			}
			var schemaObj map[string]interface{}
			if err := json.Unmarshal(decoded, &schemaObj); err != nil {
				return nil, fmt.Errorf("parsing JSON for schema %q: %w", id, err)
			}
			container.Schema = schemaObj

		case strings.HasPrefix(rawURL, schemeHTTPS+"://"):
			// Mark for parallel fetching below.
			httpsFetches = append(httpsFetches, httpsEntry{index: len(result), id: id, url: rawURL})

		default:
			// Preset or unrecognized URL schemes: return an empty object so
			// json.Marshal produces "{}" instead of "null".
			container.Schema = map[string]interface{}{}
		}

		result = append(result, container)
	}

	// Second pass: fetch HTTPS schemas in parallel (bounded to avoid
	// excessive concurrency). Projects typically have 1-3 schemas.
	if len(httpsFetches) > 0 {
		type fetchResult struct {
			schema map[string]interface{}
			err    error
		}
		results := make([]fetchResult, len(httpsFetches))
		var wg sync.WaitGroup
		// Limit concurrency to 5 to avoid excessive socket usage.
		sem := make(chan struct{}, 5)

		for i, entry := range httpsFetches {
			wg.Add(1)
			go func(i int, entry httpsEntry) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				schemaObj, err := fetchSchemaFromURL(ctx, entry.url)
				results[i] = fetchResult{schema: schemaObj, err: err}
			}(i, entry)
		}
		wg.Wait()

		for i, entry := range httpsFetches {
			if results[i].err != nil {
				return nil, fmt.Errorf("fetching schema %q from URL: %w", entry.id, results[i].err)
			}
			result[entry.index].Schema = results[i].schema
		}
	}

	return result, nil
}

// hostChecker is the function used to check whether a host is private.
// It accepts a context for DNS resolution and is a variable so tests can
// override it. Returns (isPrivate, error) — error indicates DNS failure.
var hostChecker = isPrivateHost

// proxyForRequest returns the proxy that a download goes through, or nil for a
// direct connection. Like the Console API client, it follows HTTPS_PROXY and
// NO_PROXY. It is a variable so tests can point it at a test proxy, because
// http.ProxyFromEnvironment reads the environment only once per process.
var proxyForRequest = http.ProxyFromEnvironment

// schemaFetchClient is a shared HTTP client for fetching schema content from
// trusted URLs returned by the Ory API. It is thread-safe and reuses
// connections. It uses req.Context() in CheckRedirect so per-request
// cancellation is respected without creating a new client per call.
// It is a variable so tests can override it.
var schemaFetchClient = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &fetchTransport{
		// Validate the actual resolved IP at connection time to prevent
		// DNS rebinding: a hostname may resolve to a public IP during the
		// pre-flight check but to a private IP when the connection is made.
		direct: &http.Transport{DialContext: safeDialContext},
		proxied: &http.Transport{Proxy: func(req *http.Request) (*url.URL, error) {
			return proxyForRequest(req)
		}},
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 2 {
			return fmt.Errorf("too many redirects fetching schema")
		}
		if req.URL.Scheme != "https" {
			return fmt.Errorf("refusing non-HTTPS redirect for schema URL")
		}
		// Validate the redirect target to prevent SSRF bypass via a
		// public HTTPS URL that redirects to a private/loopback host.
		// Use req.Context() so the check respects per-request cancellation.
		redirectIsPrivate, checkErr := hostChecker(req.Context(), req.URL.Hostname())
		if checkErr != nil {
			return checkErr
		}
		if redirectIsPrivate {
			return fmt.Errorf("refusing redirect to private/loopback host %q", req.URL.Hostname())
		}
		return nil
	},
}

// fetchTransport sends a download through the proxy that proxyForRequest
// names for its URL, or directly when it names none. Only a direct connection
// goes through safeDialContext. Through a proxy, the dialed address is the
// proxy's own, which is usually private, and the proxy resolves the host
// itself. The pre-flight host check in FetchSafeHTTPS and the redirect check
// still refuse private hosts on both paths.
type fetchTransport struct {
	direct  http.RoundTripper
	proxied http.RoundTripper
}

func (t *fetchTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	proxyURL, err := proxyForRequest(req)
	if err != nil {
		return nil, err
	}
	if proxyURL == nil {
		return t.direct.RoundTrip(req)
	}
	return t.proxied.RoundTrip(req)
}

// safeDialContext wraps the default dialer and validates that the resolved IP
// address is not private/loopback/link-local before establishing the connection.
// This prevents DNS rebinding attacks where a hostname resolves to a public IP
// during pre-flight checks but to a private IP at connection time.
func safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("invalid address %q: %w", addr, err)
	}

	// Resolve the hostname to IP addresses.
	resolver := &net.Resolver{}
	ips, err := resolver.LookupHost(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolving host %q: %w", host, err)
	}

	// Filter out private/loopback IPs — only connect to public addresses.
	var dialer net.Dialer
	for _, ip := range ips {
		parsed, parseErr := netip.ParseAddr(ip)
		if parseErr != nil {
			continue
		}
		if isPrivateAddr(parsed) {
			continue
		}
		// Try connecting to this public IP.
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip, port))
		if dialErr == nil {
			return conn, nil
		}
	}
	return nil, fmt.Errorf("all resolved addresses for %q are private or unreachable", host)
}

// FetchSafeHTTPSMaxBytes is the per-response cap applied to FetchSafeHTTPS.
// Mirrors the historic 1 MiB cap on fetchSchemaFromURL.
const FetchSafeHTTPSMaxBytes = 1 << 20

// FetchSafeHTTPS performs an HTTPS GET against an URL returned by the Ory
// API with full SSRF protection (private/loopback hosts and redirects to them
// are rejected, non-HTTPS schemes refused, response size capped). The kind
// argument is a short label used in error messages ("schema", "email
// template", ...) so callers don't have to wrap errors themselves.
func FetchSafeHTTPS(ctx context.Context, kind, rawURL string) ([]byte, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parsing %s URL %q: %w", kind, rawURL, err)
	}
	if parsed.Scheme != "https" {
		return nil, fmt.Errorf("refusing non-HTTPS %s URL %q", kind, rawURL)
	}
	host := parsed.Hostname()
	isPrivate, err := hostChecker(ctx, host)
	if err != nil {
		return nil, err
	}
	if isPrivate {
		return nil, fmt.Errorf("refusing %s URL with private/loopback host %q", kind, host)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request for %s %q: %w", kind, rawURL, err)
	}

	resp, err := schemaFetchClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching %s from %q: %w", kind, rawURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching %s from %q: HTTP %d", kind, rawURL, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, FetchSafeHTTPSMaxBytes))
	if err != nil {
		return nil, fmt.Errorf("reading %s from %q: %w", kind, rawURL, err)
	}
	return body, nil
}

// fetchSchemaFromURL retrieves a JSON schema from an HTTPS URL. The URL must
// use the https scheme (enforced by the caller's switch statement) and must not
// resolve to a private/loopback address.
func fetchSchemaFromURL(ctx context.Context, schemaURL string) (map[string]interface{}, error) {
	body, err := FetchSafeHTTPS(ctx, "schema", schemaURL)
	if err != nil {
		return nil, err
	}
	var schemaObj map[string]interface{}
	if err := json.Unmarshal(body, &schemaObj); err != nil {
		return nil, fmt.Errorf("parsing schema JSON from %q: %w", schemaURL, err)
	}
	return schemaObj, nil
}

// isPrivateHost checks whether a host is a loopback, private, or link-local
// address. For DNS names it resolves the host and checks all resulting IPs.
// Returns (true, nil) for private hosts, (false, nil) for public hosts, and
// (false, error) when DNS resolution fails — callers can then surface an
// actionable "DNS resolution failed" error instead of a misleading
// "private/loopback host" message. The actual DNS rebinding protection is
// enforced by safeDialContext which validates the resolved IP at connection time.
func isPrivateHost(ctx context.Context, host string) (bool, error) {
	if host == "localhost" {
		return true, nil
	}

	// Try parsing as an IP literal first.
	if addr, err := netip.ParseAddr(host); err == nil {
		return isPrivateAddr(addr), nil
	}

	// It's a DNS name — resolve and check all A/AAAA records.
	resolver := &net.Resolver{}
	addrs, err := resolver.LookupHost(ctx, host)
	if err != nil {
		return false, fmt.Errorf("resolving host %q: %w", host, err)
	}
	for _, a := range addrs {
		if addr, err := netip.ParseAddr(a); err == nil && isPrivateAddr(addr) {
			return true, nil
		}
	}
	return false, nil
}

// isPrivateAddr checks whether an IP address is loopback, private, link-local,
// or unspecified using proper CIDR range checks.
func isPrivateAddr(addr netip.Addr) bool {
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsUnspecified()
}

// Custom Domain (CNAME) operations
// The Ory SDK does not generate API methods for custom domains,
// so we use raw HTTP calls against the console API.

// consoleHTTPDo executes a raw HTTP request against the console API. It
// escapes every path segment, so an ID cannot add path segments or step up
// to another endpoint.
func (c *OryClient) consoleHTTPDo(ctx context.Context, method string, body io.Reader, segments ...string) (*http.Response, error) {
	if c.config.WorkspaceAPIKey == "" || c.config.ConsoleAPIURL == "" {
		return nil, fmt.Errorf("workspace_api_key and console_api_url must be configured for custom domain operations")
	}
	baseURL, err := url.Parse(c.config.ConsoleAPIURL)
	if err != nil {
		return nil, fmt.Errorf("invalid console_api_url %q: %w", c.config.ConsoleAPIURL, err)
	}
	requestURL := baseURL
	for _, segment := range segments {
		// JoinPath drops empty segments and resolves "." and "..", even
		// after escaping, so these would reach a different endpoint.
		if segment == "" || segment == "." || segment == ".." {
			return nil, fmt.Errorf("invalid console API path segment %q", segment)
		}
		requestURL = requestURL.JoinPath(url.PathEscape(segment))
	}
	req, err := http.NewRequestWithContext(ctx, method, requestURL.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.config.WorkspaceAPIKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	httpClient := http.DefaultClient
	if c.consoleClient != nil {
		if cfg := c.consoleClient.GetConfig(); cfg.HTTPClient != nil {
			httpClient = cfg.HTTPClient
		}
	}
	return httpClient.Do(req) // #nosec G704 -- URL is constructed from trusted provider configuration
}

// ListCustomDomains lists all custom domains for a project.
func (c *OryClient) ListCustomDomains(ctx context.Context, projectID string) ([]ory.CustomDomain, error) {
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	httpResp, err := c.consoleHTTPDo(ctx, http.MethodGet, nil, "projects", projectID, "cname")
	if err != nil {
		return nil, wrapAPIError(err, "listing custom domains")
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(httpResp.Body)
		return nil, wrapAPIError(
			fmt.Errorf("unexpected status %d: %s", httpResp.StatusCode, string(respBody)),
			"listing custom domains",
		)
	}

	var domains []ory.CustomDomain
	if err := json.NewDecoder(httpResp.Body).Decode(&domains); err != nil {
		return nil, fmt.Errorf("listing custom domains: decoding response: %w", err)
	}
	return domains, nil
}

// GetCustomDomain gets a custom domain by ID from the list.
func (c *OryClient) GetCustomDomain(ctx context.Context, projectID, domainID string) (*ory.CustomDomain, error) {
	domains, err := c.ListCustomDomains(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for i := range domains {
		if domains[i].GetId() == domainID {
			return &domains[i], nil
		}
	}
	return nil, fmt.Errorf("%w: %s in project %s", ErrCustomDomainNotFound, domainID, projectID)
}

// CreateCustomDomain creates a new custom domain for a project.
func (c *OryClient) CreateCustomDomain(ctx context.Context, projectID string, body ory.CreateCustomDomainBody) (*ory.CustomDomain, error) {
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("creating custom domain: marshaling body: %w", err)
	}

	httpResp, err := c.consoleHTTPDo(ctx, http.MethodPost, bytes.NewReader(bodyBytes), "projects", projectID, "cname")
	if err != nil {
		return nil, wrapAPIError(err, "creating custom domain")
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusCreated {
		respBody, _ := io.ReadAll(httpResp.Body)
		return nil, wrapAPIError(
			fmt.Errorf("unexpected status %d: %s", httpResp.StatusCode, string(respBody)),
			"creating custom domain",
		)
	}

	var domain ory.CustomDomain
	if err := json.NewDecoder(httpResp.Body).Decode(&domain); err != nil {
		return nil, fmt.Errorf("creating custom domain: decoding response: %w", err)
	}
	return &domain, nil
}

// UpdateCustomDomain updates an existing custom domain.
func (c *OryClient) UpdateCustomDomain(ctx context.Context, projectID, domainID string, body ory.SetCustomDomainBody) (*ory.CustomDomain, error) {
	if err := c.checkProjectAllowed(projectID); err != nil {
		return nil, err
	}
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("updating custom domain: marshaling body: %w", err)
	}

	httpResp, err := c.consoleHTTPDo(ctx, http.MethodPut, bytes.NewReader(bodyBytes), "projects", projectID, "cname", domainID)
	if err != nil {
		return nil, wrapAPIError(err, "updating custom domain")
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(httpResp.Body)
		return nil, wrapAPIError(
			fmt.Errorf("unexpected status %d: %s", httpResp.StatusCode, string(respBody)),
			"updating custom domain",
		)
	}

	var domain ory.CustomDomain
	if err := json.NewDecoder(httpResp.Body).Decode(&domain); err != nil {
		return nil, fmt.Errorf("updating custom domain: decoding response: %w", err)
	}
	return &domain, nil
}

// DeleteCustomDomain deletes a custom domain.
func (c *OryClient) DeleteCustomDomain(ctx context.Context, projectID, domainID string) error {
	if err := c.checkProjectAllowed(projectID); err != nil {
		return err
	}
	httpResp, err := c.consoleHTTPDo(ctx, http.MethodDelete, nil, "projects", projectID, "cname", domainID)
	if err != nil {
		return wrapAPIError(err, "deleting custom domain")
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusNoContent {
		respBody, _ := io.ReadAll(httpResp.Body)
		return wrapAPIError(
			fmt.Errorf("unexpected status %d: %s", httpResp.StatusCode, string(respBody)),
			"deleting custom domain",
		)
	}
	return nil
}

// ListWorkspaces lists all workspaces.
func (c *OryClient) ListWorkspaces(ctx context.Context) ([]ory.Workspace, error) {
	if err := c.requireConsoleClient("listing workspaces"); err != nil {
		return nil, err
	}
	resp, httpResp, err := c.consoleClient.WorkspaceAPI.ListWorkspaces(ctx).Execute()
	if httpResp != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, wrapAPIError(err, "listing workspaces")
	}
	return resp.Workspaces, nil
}
