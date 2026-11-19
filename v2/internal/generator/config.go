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
	return nil
}
