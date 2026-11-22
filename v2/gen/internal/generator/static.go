package generator

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

//go:embed static/*
var staticFiles embed.FS

// staticImportPath is the import path of the static sources within this module.
const staticImportPath = "github.com/scalr/go-scalr/v2/gen/internal/generator/static"

// generateStatic adds the embedded static files to the output, preserving the directory structure.
func (g *Generator) generateStatic(outputDir string) error {
	return fs.WalkDir(staticFiles, "static", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		// Skip the root "static" directory itself
		if path == "static" {
			return nil
		}

		relPath := strings.TrimPrefix(path, "static/")
		dstPath := filepath.Join(outputDir, relPath)

		if d.IsDir() {
			return nil
		}

		if filepath.Ext(dstPath) != ".go" {
			// Skip non-Go files
			return nil
		}

		dstPath = strings.TrimSuffix(dstPath, ".go")

		if strings.HasSuffix(filepath.Base(dstPath), "_test") {
			// Skip test files
			return nil
		}

		dstPath += ".gen.go"

		content, err := staticFiles.ReadFile(path)
		if err != nil {
			return fmt.Errorf("failed to read embedded file %s: %w", path, err)
		}

		// Static sources import each other via their location in this module;
		// point those imports at the generated packages instead.
		content = bytes.ReplaceAll(content, []byte(`"`+staticImportPath+`/`), []byte(`"`+g.importPath+`/`))
		content = append([]byte(generatedHeader+"\n"), content...)

		return g.emit(dstPath, content)
	})
}
