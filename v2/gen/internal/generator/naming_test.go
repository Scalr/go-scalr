package generator

import (
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

func TestGoName(t *testing.T) {
	tests := map[string]string{
		"account-id":                    "AccountID",
		"vcs-provider":                  "VCSProvider",
		"get_json_output":               "GetJSONOutput",
		"base-url":                      "BaseURL",
		"provider-ids":                  "ProviderIDs",
		"aws_event_bridge_integration":  "AWSEventBridgeIntegration",
		"oauth_signin":                  "OAuthSignin",
		"sha256":                        "SHA256",
		"identity":                      "Identity", // "id" only as a whole word
		"paid":                          "Paid",
		"create_workspace_ssh_key_link": "CreateWorkspaceSSHKeyLink",
	}
	for in, want := range tests {
		if got := testNamer(t).goName(in); got != want {
			t.Errorf("testNamer(t).goName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFixInitialismsKeepsCorrectNames(t *testing.T) {
	for _, s := range []string{"AWSEventBridgeIntegration", "SSHKey", "Workspace", "HTTPClient"} {
		if got := testNamer(t).fixInitialisms(s); got != s {
			t.Errorf("testNamer(t).fixInitialisms(%q) = %q, want unchanged", s, got)
		}
	}
	if got := testNamer(t).fixInitialisms("VcsProvider"); got != "VCSProvider" {
		t.Errorf("testNamer(t).fixInitialisms(VcsProvider) = %q", got)
	}
}

func TestLowerGoName(t *testing.T) {
	tests := map[string]string{
		"account-id":   "accountID",
		"url-path":     "urlPath",
		"workspace":    "workspace",
		"id":           "id",
		"vcs-provider": "vcsProvider",
	}
	for in, want := range tests {
		if got := testNamer(t).lowerGoName(in); got != want {
			t.Errorf("testNamer(t).lowerGoName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlural(t *testing.T) {
	n := newNamer(NamingConfig{Uncountable: []string{"Usage"}})
	tests := map[string]string{
		"Workspace":     "Workspaces",
		"AccessPolicy":  "AccessPolicies",
		"Gateway":       "Gateways",
		"Status":        "Statuses",
		"Address":       "Addresses",
		"SSHKey":        "SSHKeys",
		"SecurityRules": "SecurityRules", // already plural
		"AIUsage":       "AIUsage",       // uncountable
	}
	for in, want := range tests {
		if got := n.plural(in); got != want {
			t.Errorf("plural(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMethodName(t *testing.T) {
	n := newNamer(NamingConfig{
		Uncountable: []string{"Usage"},
		Resources: map[string]ResourceNaming{
			"VariableSet":          {Aliases: []string{"VarSet"}},
			"TerraformModuleUsage": {Aliases: []string{"TerraformModule"}},
		},
	})
	tests := []struct {
		op, resource string
		isList       bool
		want         string
	}{
		{"GetWorkspaces", "Workspace", true, "List"},
		{"ListEnvironments", "Environment", true, "List"},
		{"GetWorkspace", "Workspace", false, "Get"},
		{"CreateWorkspace", "Workspace", false, "Create"},
		{"AddWorkspaceTags", "Workspace", false, "AddTags"},
		{"LockWorkspace", "Workspace", false, "Lock"},
		{"GetRunsQueue", "Run", true, "ListQueue"},
		{"GetWorkspaceOutputs", "Workspace", false, "GetOutputs"},
		{"ListRemoteStateConsumers", "Workspace", true, "ListRemoteStateConsumers"}, // no resource name to drop
		{"ListAccessPolicies", "AccessPolicy", true, "List"},
		{"ListVarSets", "VariableSet", true, "List"},                                // alias
		{"ListTerraformModuleUsages", "TerraformModuleUsage", true, "List"},         // regular plural of an uncountable
		{"ListTerraformModuleSources", "TerraformModuleUsage", true, "ListSources"}, // alias
		{"CreateWorkspaceSSHKeyLink", "Workspace", false, "CreateSSHKeyLink"},
	}
	for _, tt := range tests {
		if got := n.methodName(tt.op, tt.resource, tt.isList); got != tt.want {
			t.Errorf("methodName(%q, %q, %v) = %q, want %q", tt.op, tt.resource, tt.isList, got, tt.want)
		}
	}
}

func TestCheckNamingConfig(t *testing.T) {
	g := New("", "test", NamingConfig{
		Skip:       []string{"gone_op"},
		Operations: map[string]OperationNaming{"renamed_op": {Name: "X"}},
		Resources:  map[string]ResourceNaming{"Missing": {Field: "Missing"}},
	})
	err := g.checkNamingConfig(
		map[string]bool{"list_a": true, "get_a": true},
		map[string][]Operation{"A": {
			{OperationID: "list_a", Name: "List"},
			{OperationID: "get_a", Name: "List"},
		}},
	)
	if err == nil {
		t.Fatal("expected naming problems")
	}
	for _, want := range []string{
		"operations list_a and get_a are both named List",
		"skip: operation gone_op is not in the spec",
		"operations.renamed_op: operation is not in the spec",
		"resources.Missing: resource has no operations",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %q:\n%v", want, err)
		}
	}
}

func TestNormalizeSchemaNames(t *testing.T) {
	provider := &openapi3.SchemaRef{Value: openapi3.NewObjectSchema()}
	doc := &openapi3.T{
		Components: &openapi3.Components{Schemas: openapi3.Schemas{
			"VcsProvider": provider,
			"Workspace": {Value: &openapi3.Schema{Properties: openapi3.Schemas{
				"vcs": {Ref: schemaRefPrefix + "VcsProvider", Value: provider.Value},
			}}},
		}},
		Paths: openapi3.NewPaths(),
	}
	if err := testNamer(t).normalizeSchemaNames(doc); err != nil {
		t.Fatal(err)
	}
	if doc.Components.Schemas["VCSProvider"] == nil || doc.Components.Schemas["VcsProvider"] != nil {
		t.Errorf("schemas = %v, want VcsProvider renamed to VCSProvider", doc.Components.Schemas)
	}
	if ref := doc.Components.Schemas["Workspace"].Value.Properties["vcs"].Ref; ref != schemaRefPrefix+"VCSProvider" {
		t.Errorf("reference = %q, want it rewritten", ref)
	}

	clash := &openapi3.T{Components: &openapi3.Components{Schemas: openapi3.Schemas{
		"VcsProvider": provider, "VCSProvider": provider,
	}}, Paths: openapi3.NewPaths()}
	if err := testNamer(t).normalizeSchemaNames(clash); err == nil {
		t.Error("expected an error for two schemas with the same Go name")
	}
}

func TestEnumValueName(t *testing.T) {
	n := testNamer(t)
	tests := map[string]string{
		"active":      "Active",
		"created-at":  "CreatedAt",
		"00:00-04:00": "0000To0400",
		"http://www.w3.org/2001/04/xmldsig-more#rsa-sha256": "RSASHA256",
		"http://www.w3.org/2001/04/xmlenc#sha512":           "SHA512",
		"sha256": "SHA256",
	}
	for in, want := range tests {
		if got := n.enumValueName(in); got != want {
			t.Errorf("enumValueName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestElementTypeName(t *testing.T) {
	n := testNamer(t)
	tests := map[string]string{
		"environment-types": "XEnvironmentType",
		"addons":            "XAddon",
		"features":          "XFeature",
		"applicable-scopes": "XApplicableScope",
		"policies":          "XPolicy",
		"statuses":          "XStatus",
		"access":            "XAccessItem", // not a plural
	}
	for in, want := range tests {
		if got := n.elementTypeName("X", in); got != want {
			t.Errorf("elementTypeName(X, %q) = %q, want %q", in, got, want)
		}
	}
}
