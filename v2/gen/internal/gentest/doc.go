// Package gentest holds behavioural tests for the code generator.
//
// spec.yml is a small fixture spec that exercises each code path of the templates.
// The client generated from it is committed under testapi/ and compiled with the rest
// of the generator module; the tests run it against an httptest server and assert on the
// requests it sends and the values it decodes.
//
// Regenerate after changing the generator or spec.yml with `make generate` (or `go generate ./internal/gentest`).
package gentest

//go:generate go run ../../cmd/scalr-gen --spec=spec.yml --naming=naming.toml --package=testapi --import-path=github.com/scalr/go-scalr/v2/gen/internal/gentest/testapi
