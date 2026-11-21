package generator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadNamingConfigRejectsBadFiles(t *testing.T) {
	tests := map[string]struct{ content, wantErr string }{
		"unknown key":          {`initialism = ["ID"]`, "unknown keys"},
		"duplicate initialism": {`initialisms = ["ID", "Id"]`, "listed twice"},
		"non-letter":           {`initialisms = ["UTF8"]`, "letters only"},
		"invalid TOML":         {`initialisms = [`, "read naming config"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "naming.toml")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadNamingConfig(path); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}
