package generator

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"
)

// NamingConfig is the naming configuration of the generated client (naming.toml).
type NamingConfig struct {
	// Initialisms lists words written as initialisms in Go identifiers, in their Go spelling
	// (e.g. "ID", "OAuth"). Words are matched case-insensitively.
	Initialisms []string `toml:"initialisms"`
	// Uncountable lists words whose plural is the word itself (e.g. "Usage"), for root client fields.
	Uncountable []string `toml:"uncountable"`
	// Skip lists operationIds that are not generated.
	Skip []string `toml:"skip"`
	// Operations overrides the naming of single operations, keyed by operationId.
	Operations map[string]OperationNaming `toml:"operations"`
	// Resources overrides the naming of resources, keyed by resource name.
	Resources map[string]ResourceNaming `toml:"resources"`
}

// OperationNaming overrides how an operation is generated.
type OperationNaming struct {
	// Resource puts the operation in this resource's package instead of its x-resource.
	Resource string `toml:"resource"`
	// Name is the Go method name, instead of the one derived from the operationId.
	Name string `toml:"name"`
}

// ResourceNaming overrides how a resource is generated.
type ResourceNaming struct {
	// Field is the name of the resource's field in the root client, instead of its plural.
	Field string `toml:"field"`
	// Aliases are other spellings of the resource name in its operationIds (e.g. VarSet for
	// VariableSet); method names drop them like the resource name itself.
	Aliases []string `toml:"aliases"`
}

// LoadNamingConfig reads and validates a naming configuration file.
// Unknown keys are rejected, so typos don't go unnoticed.
func LoadNamingConfig(path string) (NamingConfig, error) {
	var cfg NamingConfig
	md, err := toml.DecodeFile(path, &cfg)
	if err != nil {
		return NamingConfig{}, fmt.Errorf("read naming config %s: %w", path, err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return NamingConfig{}, fmt.Errorf("naming config %s: unknown keys %v", path, undecoded)
	}
	if err := cfg.validate(); err != nil {
		return NamingConfig{}, fmt.Errorf("naming config %s: %w", path, err)
	}
	return cfg, nil
}

func (c NamingConfig) validate() error {
	seen := make(map[string]string, len(c.Initialisms))
	for _, w := range c.Initialisms {
		if w == "" || strings.IndexFunc(w, func(r rune) bool { return !unicode.IsLetter(r) }) >= 0 {
			return fmt.Errorf("initialism %q must consist of letters only", w)
		}
		lw := strings.ToLower(w)
		if other, dup := seen[lw]; dup {
			return fmt.Errorf("initialism %q is listed twice (also as %q)", w, other)
		}
		seen[lw] = w
	}
	skipped := make(map[string]bool, len(c.Skip))
	for _, id := range c.Skip {
		if skipped[id] {
			return fmt.Errorf("skip lists %q twice", id)
		}
		skipped[id] = true
	}
	for id, o := range c.Operations {
		if skipped[id] {
			return fmt.Errorf("operation %q is both skipped and overridden", id)
		}
		if o.Resource == "" && o.Name == "" {
			return fmt.Errorf("operations.%s sets neither resource nor name", id)
		}
		for _, v := range []string{o.Resource, o.Name} {
			if v != "" && !isExportedIdent(v) {
				return fmt.Errorf("operations.%s: %q is not an exported Go identifier", id, v)
			}
		}
	}
	for res, r := range c.Resources {
		if r.Field == "" && len(r.Aliases) == 0 {
			return fmt.Errorf("resources.%s sets neither field nor aliases", res)
		}
		for _, v := range append([]string{r.Field}, r.Aliases...) {
			if v != "" && !isExportedIdent(v) {
				return fmt.Errorf("resources.%s: %q is not an exported Go identifier", res, v)
			}
		}
	}
	for _, w := range c.Uncountable {
		if !isExportedIdent(w) {
			return fmt.Errorf("uncountable %q is not a capitalized word", w)
		}
	}
	return nil
}

// isExportedIdent reports whether s is an exported Go identifier.
func isExportedIdent(s string) bool {
	for i, r := range s {
		if !unicode.IsLetter(r) && (i == 0 || !unicode.IsDigit(r)) {
			return false
		}
	}
	return s != "" && unicode.IsUpper([]rune(s)[0])
}
