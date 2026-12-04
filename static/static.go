// Package static embeds the site's files: the built stylesheet and fonts in
// dist/ and the committed files in files/.
package static

import (
	"embed"

	"github.com/kradalby/kra/assets"
)

//go:generate bash build.sh

//go:embed all:files all:dist
var fsys embed.FS

// ScoreAPIGuide is also served as plain text for upload clients.
//
//go:embed files/score-api.txt
var ScoreAPIGuide string

// Load reads the embedded files. It fails when dist/ was never built.
func Load() (*assets.Set, error) {
	return assets.New(fsys, assets.Config{
		Prefix:   "/static/",
		Roots:    []string{"files", "dist"},
		Required: []string{"site.css"},
		Missing:  "run go generate ./static",
		// The fonts' licences, served beside them.
		ContentTypes: map[string]string{".txt": "text/plain; charset=utf-8"},
	})
}
