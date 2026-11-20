package client

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

// TestUserAgent tests the default User-Agent generation
func TestUserAgent(t *testing.T) {
	ua := UserAgent()

	// Should contain "go-scalr"
	if !strings.Contains(ua, "go-scalr") {
		t.Errorf("User-Agent should contain 'go-scalr', got: %s", ua)
	}

	// Should contain Go version
	if !strings.Contains(ua, "Go") {
		t.Errorf("User-Agent should contain Go version, got: %s", ua)
	}

	// Should contain OS
	if !strings.Contains(ua, runtime.GOOS) {
		t.Errorf("User-Agent should contain OS (%s), got: %s", runtime.GOOS, ua)
	}

	// Should contain architecture
	if !strings.Contains(ua, runtime.GOARCH) {
		t.Errorf("User-Agent should contain architecture (%s), got: %s", runtime.GOARCH, ua)
	}

	// Should follow format: go-scalr/VERSION (Go GOVERSION; OS/ARCH)
	// Example: go-scalr/dev (Go 1.23; darwin/arm64)
	if !strings.HasPrefix(ua, "go-scalr/") {
		t.Errorf("User-Agent should start with 'go-scalr/', got: %s", ua)
	}

	t.Logf("User-Agent: %s", ua)
}

// TestUserAgentWithApp tests combining application and client User-Agent
func TestUserAgentWithApp(t *testing.T) {
	tests := []struct {
		name           string
		appName        string
		appVersion     string
		expectedPrefix string
		shouldContain  []string
	}{
		{
			name:           "with app name and version",
			appName:        "terraform-provider-scalr",
			appVersion:     "3.9.0",
			expectedPrefix: "terraform-provider-scalr/3.9.0 go-scalr/",
			shouldContain:  []string{"terraform-provider-scalr/3.9.0", "go-scalr/"},
		},
		{
			name:           "with app name only",
			appName:        "terraform-provider-scalr",
			appVersion:     "",
			expectedPrefix: "terraform-provider-scalr go-scalr/",
			shouldContain:  []string{"terraform-provider-scalr", "go-scalr/"},
		},
		{
			name:           "empty app name returns default",
			appName:        "",
			appVersion:     "1.0.0",
			expectedPrefix: "go-scalr/",
			shouldContain:  []string{"go-scalr/"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ua := UserAgentWithApp(tt.appName, tt.appVersion)

			// Check prefix
			if !strings.HasPrefix(ua, tt.expectedPrefix) {
				t.Errorf("User-Agent should start with %q, got: %s", tt.expectedPrefix, ua)
			}

			// Check all expected substrings
			for _, substr := range tt.shouldContain {
				if !strings.Contains(ua, substr) {
					t.Errorf("User-Agent should contain %q, got: %s", substr, ua)
				}
			}

			t.Logf("User-Agent: %s", ua)
		})
	}
}

// TestUserAgentFormat checks the exact format of the User-Agent.
func TestUserAgentFormat(t *testing.T) {
	want := fmt.Sprintf("go-scalr/%s (Go %s; %s/%s)", version(), runtime.Version(), runtime.GOOS, runtime.GOARCH)
	if got := UserAgent(); got != want {
		t.Errorf("UserAgent() = %q, want %q", got, want)
	}
	want = "terraform-provider-scalr/3.9.0 " + want
	if got := UserAgentWithApp("terraform-provider-scalr", "3.9.0"); got != want {
		t.Errorf("UserAgentWithApp() = %q, want %q", got, want)
	}
}

func TestModuleVersion(t *testing.T) {
	const pkg = "github.com/scalr/go-scalr/v2/scalr/client"
	main := func(path, v string) debug.Module { return debug.Module{Path: path, Version: v} }
	tests := []struct {
		name string
		info *debug.BuildInfo
		want string
	}{
		{
			name: "dependency release",
			info: &debug.BuildInfo{
				Main: main("github.com/scalr/terraform-provider-scalr", "(devel)"),
				Deps: []*debug.Module{
					{Path: "github.com/scalr/go-scalr", Version: "v0.0.0-20261026151055-a07ff943165d"},
					{Path: "github.com/scalr/go-scalr/v2", Version: "v2.0.0"},
				},
			},
			want: "v2.0.0",
		},
		{
			name: "dependency pseudo-version",
			info: &debug.BuildInfo{Main: main("example.com/app", ""), Deps: []*debug.Module{
				{Path: "github.com/scalr/go-scalr/v2", Version: "v2.0.0-rc.4.0.20261116150020-4ed5643b0992"},
			}},
			want: "v2.0.0-rc.4.0.20261116150020-4ed5643b0992",
		},
		{
			name: "replaced by a local directory",
			info: &debug.BuildInfo{Main: main("example.com/app", ""), Deps: []*debug.Module{
				{
					Path:    "github.com/scalr/go-scalr/v2",
					Version: "v2.0.0",
					Replace: &debug.Module{Path: "../go-scalr/v2"},
				},
			}},
			want: "(devel)",
		},
		{
			name: "replaced by another version",
			info: &debug.BuildInfo{Main: main("example.com/app", ""), Deps: []*debug.Module{
				{
					Path:    "github.com/scalr/go-scalr/v2",
					Version: "v2.0.0",
					Replace: &debug.Module{Path: "github.com/fork/go-scalr/v2", Version: "v2.0.1"},
				},
			}},
			want: "v2.0.1",
		},
		{
			name: "main module",
			info: &debug.BuildInfo{Main: main("github.com/scalr/go-scalr/v2", "(devel)")},
			want: "(devel)",
		},
		{
			name: "not found",
			info: &debug.BuildInfo{Main: main("example.com/app", "")},
			want: "unknown",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := moduleVersion(tt.info, pkg); got != tt.want {
				t.Errorf("moduleVersion() = %q, want %q", got, tt.want)
			}
		})
	}
}
