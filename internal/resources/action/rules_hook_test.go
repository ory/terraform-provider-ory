package action

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testRule struct{ id, condition, action, reason string }

// rulesHookRequest builds a ValidateConfigRequest. An empty string is null,
// and "?" is unknown.
func rulesHookRequest(t *testing.T, flow, timing, authMethod string, rules ...testRule) resource.ValidateConfigRequest {
	t.Helper()
	ctx := context.Background()
	var sr resource.SchemaResponse
	(&RulesHookResource{}).Schema(ctx, resource.SchemaRequest{}, &sr)
	objType, ok := sr.Schema.Type().TerraformType(ctx).(tftypes.Object)
	require.True(t, ok)
	listType := objType.AttributeTypes["rules"].(tftypes.List)
	str := func(s string) tftypes.Value {
		switch s {
		case "":
			return tftypes.NewValue(tftypes.String, nil)
		case "?":
			return tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
		}
		return tftypes.NewValue(tftypes.String, s)
	}
	elems := make([]tftypes.Value, 0, len(rules))
	for _, r := range rules {
		elems = append(elems, tftypes.NewValue(listType.ElementType, map[string]tftypes.Value{
			"id": str(r.id), "condition": str(r.condition), "action": str(r.action), "reason": str(r.reason),
		}))
	}
	return resource.ValidateConfigRequest{Config: tfsdk.Config{
		Schema: sr.Schema,
		Raw: tftypes.NewValue(objType, map[string]tftypes.Value{
			"id": str(""), "project_id": str(""), "flow": str(flow), "timing": str(timing),
			"auth_method": str(authMethod), "rules": tftypes.NewValue(listType, elems),
		}),
	}}
}

func TestRulesHookValidateConfig(t *testing.T) {
	block := testRule{"geo", "request.location.country == 'AQ'", "block", "'Not here.'"}
	stepUp := testRule{"step-up", "size(request.ip_labels) > 0", "require_aal2", ""}

	cases := []struct {
		name                     string
		flow, timing, authMethod string
		rules                    []testRule
		wantPaths                []string
	}{
		{"registration before", "registration", "before", "", []testRule{block}, nil},
		{"login after with require_aal2", "login", "after", "password", []testRule{stepUp, block}, nil},
		{"recovery after is not scoped by method", "recovery", "after", "", []testRule{block}, nil},
		{"login failure", "login", "failure", "", []testRule{block}, []string{"timing"}},
		{"settings before", "settings", "before", "", []testRule{block}, []string{"timing"}},
		{"verification after", "verification", "after", "", []testRule{block}, []string{"timing"}},
		{"registration submit", "registration", "submit", "", []testRule{block}, []string{"timing"}},
		{"login after without a method", "login", "after", "", []testRule{block}, []string{"auth_method"}},
		{"method the flow lacks", "registration", "after", "totp", []testRule{block}, []string{"auth_method"}},
		{"method on a flat list", "registration", "before", "password", []testRule{block}, []string{"auth_method"}},
		{"require_aal2 at login before", "login", "before", "", []testRule{stepUp}, []string{"rules[0].action"}},
		{"require_aal2 at registration after", "registration", "after", "password", []testRule{stepUp}, []string{"rules[0].action"}},
		{"reason without block", "login", "after", "password", []testRule{{"step-up", "true", "require_aal2", "'x'"}}, []string{"rules[0].reason"}},
		{"unknown reason waits for its value", "login", "after", "password", []testRule{{"step-up", "true", "require_aal2", "?"}}, nil},
		{"duplicate rule IDs", "login", "before", "", []testRule{block, block}, []string{"rules[1].id"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var resp resource.ValidateConfigResponse
			(&RulesHookResource{}).ValidateConfig(context.Background(), rulesHookRequest(t, tc.flow, tc.timing, tc.authMethod, tc.rules...), &resp)
			errs := resp.Diagnostics.Errors()
			paths := make([]string, 0, len(errs))
			for _, d := range errs {
				withPath, ok := d.(diag.DiagnosticWithPath)
				require.True(t, ok, "diagnostic without a path: %v", d)
				paths = append(paths, withPath.Path().String())
			}
			assert.ElementsMatch(t, tc.wantPaths, paths)
		})
	}
}

func TestParseRulesHookImportID(t *testing.T) {
	for id, want := range map[string][4]string{
		"p:registration:before":  {"p", "registration", "before", ""},
		"p:login:submit":         {"p", "login", "submit", ""},
		"p:login:after:passkey":  {"p", "login", "after", "passkey"},
		"p:recovery:after":       {"p", "recovery", "after", ""},
		"p:settings:after:saml":  {"p", "settings", "after", "saml"},
		"p:verification:before":  {"p", "verification", "before", ""},
		"p:registration:after:x": {"p", "registration", "after", "x"},
	} {
		projectID, flow, timing, authMethod, detail := parseRulesHookImportID(id)
		assert.Empty(t, detail, id)
		assert.Equal(t, want, [4]string{projectID, flow, timing, authMethod}, id)
	}
	for _, id := range []string{"p:login", "p:login:after", "p:registration:before:password", "p:recovery:after:password", "p::before", "p:login:after:password:x"} {
		_, _, _, _, detail := parseRulesHookImportID(id)
		assert.NotEmpty(t, detail, id)
	}
}

// TestRulesHookValueRoundTrip checks that the hook entry the provider writes
// reads back as the same rules after a JSON round trip, the way the API
// returns it, and that an unset reason stays out of the entry.
func TestRulesHookValueRoundTrip(t *testing.T) {
	rules := []RuleModel{
		{ID: types.StringValue("geo"), Condition: types.StringValue("request.location.country in ['AQ']\n"), Action: types.StringValue("block"), Reason: types.StringValue("'Not here.'")},
		{ID: types.StringValue("step-up"), Condition: types.StringValue("true"), Action: types.StringValue("require_aal2"), Reason: types.StringNull()},
	}
	value := rulesHookValue(rules)
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	assert.JSONEq(t, `{"hook":"rules","config":{"rules":[
		{"id":"geo","condition":"request.location.country in ['AQ']\n","action":"block","reason":"'Not here.'"},
		{"id":"step-up","condition":"true","action":"require_aal2"}]}}`, string(raw))

	var decoded map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.Equal(t, rules, rulesFromHook(decoded))

	hooks := []map[string]interface{}{{"hook": "session"}, decoded, {"hook": "web_hook"}}
	assert.Equal(t, 1, rulesHookIndex(hooks))
	assert.Equal(t, -1, rulesHookIndex(hooks[:1]))
}
