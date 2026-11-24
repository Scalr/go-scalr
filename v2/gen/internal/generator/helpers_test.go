package generator

import "testing"

// testNaming loads the repository's naming.toml, so the generator tests also check that it is valid.
func testNaming(t *testing.T) NamingConfig {
	t.Helper()
	cfg, err := LoadNamingConfig("../../../naming.toml")
	if err != nil {
		t.Fatalf("load naming config: %v", err)
	}
	return cfg
}

func testNamer(t *testing.T) namer {
	t.Helper()
	return newNamer(testNaming(t))
}

func testGenerator(t *testing.T) *Generator {
	t.Helper()
	return New("", "test", testNaming(t))
}
