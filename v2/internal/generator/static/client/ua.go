package client

import (
	"fmt"
	"reflect"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
)

// UserAgent returns the default User-Agent string for the client.
//
// Example: go-scalr/v2.0.0 (Go go1.25.4; darwin/arm64)
func UserAgent() string {
	return fmt.Sprintf("go-scalr/%s (Go %s; %s/%s)",
		version(),
		runtime.Version(),
		runtime.GOOS,
		runtime.GOARCH,
	)
}

// UserAgentWithApp returns a User-Agent string that includes both the
// application and the client library.
//
// Example: terraform-provider-scalr/v3.9.0 go-scalr/v2.0.0 (Go go1.25.4; darwin/arm64)
func UserAgentWithApp(appName, appVersion string) string {
	if appName == "" {
		return UserAgent()
	}

	clientUA := UserAgent()

	if appVersion != "" {
		return fmt.Sprintf("%s/%s %s", appName, appVersion, clientUA)
	}

	return fmt.Sprintf("%s %s", appName, clientUA)
}

// version is the version of the module this package was built from, as recorded in the
// binary: the release or pseudo-version a consumer depends on (v2.0.0,
// v2.0.0-rc.4.0.20261116150020-4ed5643b0992), "(devel)" when the module is built from a
// local checkout, or "unknown" without build information.
var version = sync.OnceValue(func() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	return moduleVersion(info, reflect.TypeFor[HTTPClient]().PkgPath())
})

// moduleVersion returns the version of the module that provides pkgPath: the main module
// or the dependency with the longest matching path, following replacements.
func moduleVersion(info *debug.BuildInfo, pkgPath string) string {
	matched, v := "", "unknown"
	consider := func(m *debug.Module) {
		inModule := pkgPath == m.Path || strings.HasPrefix(pkgPath, m.Path+"/")
		if !inModule || len(m.Path) <= len(matched) {
			return
		}
		matched, v = m.Path, m.Version
		if r := m.Replace; r != nil {
			v = r.Version // empty when replaced by a local directory
		}
		if v == "" {
			v = "(devel)"
		}
	}
	consider(&info.Main)
	for _, dep := range info.Deps {
		consider(dep)
	}
	return v
}
