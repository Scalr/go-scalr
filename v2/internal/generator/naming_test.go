package generator

import (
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
	tests := map[string]string{
		"Workspace":    "Workspaces",
		"AccessPolicy": "AccessPolicies",
		"Gateway":      "Gateways",
		"Status":       "Statuses",
		"SSHKey":       "SSHKeys",
	}
	for in, want := range tests {
		if got := plural(in); got != want {
			t.Errorf("plural(%q) = %q, want %q", in, got, want)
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
