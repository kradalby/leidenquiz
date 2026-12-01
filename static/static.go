// Package static embeds the site's files: the built stylesheet and fonts in
// dist/ and the committed files (htmx) in files/.
package static

import (
	"embed"

	"github.com/kradalby/kra/assets"
)

//go:generate bash build.sh

//go:embed all:files all:dist
var fsys embed.FS

// Load reads the embedded files. It fails when dist/ was never built.
func Load() (*assets.Set, error) {
	return assets.New(fsys, assets.Config{
		Prefix:   "/static/",
		Roots:    []string{"files", "dist"},
		Required: []string{"site.css", "htmx.min.js"},
		Missing:  "run go generate ./static",
		// The fonts' licences, served beside them.
		ContentTypes: map[string]string{".txt": "text/plain; charset=utf-8"},
	})
}
