package arc

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
)

type viteManifestEntry struct {
	File    string   `json:"file"`
	CSS     []string `json:"css"`
	IsEntry bool     `json:"isEntry"`
}

// WithAssets configures embedded production assets built by Vite (expects
// .vite/manifest.json or manifest.json and serves /assets/* with immutable caching).
func WithAssets(fsys fs.FS) Option {
	return func(a *App) {
		if fsys == nil {
			return
		}
		if entryJS, entryCSS, ok := readViteManifest(fsys); ok {
			a.entryJS = entryJS
			a.entryCSS = entryCSS
			a.assetsConfigured = true
		}
		if sub, err := fs.Sub(fsys, "assets"); err == nil {
			fileServer := http.StripPrefix("/assets/", http.FileServerFS(sub))
			a.mux.Handle("GET /assets/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rel := strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(r.URL.Path, "/assets/")), "/")
				if rel == "" || rel == "." {
					http.NotFound(w, r)
					return
				}
				info, err := fs.Stat(sub, rel)
				if err != nil || info.IsDir() {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				fileServer.ServeHTTP(w, r)
			}))
		}
	}
}

// WithDevServer configures Vite dev server HMR asset URLs for local development.
func WithDevServer(origin, entryModule string) Option {
	return func(a *App) {
		a.enableDevServer(origin, entryModule)
	}
}

func (a *App) enableDevServer(origin, entryModule string) {
	origin = strings.TrimRight(origin, "/")
	if origin == "" {
		return
	}
	if a.devServerURL == "" {
		a.mux.HandleFunc("GET /_arc/dev/manifest", a.handleDevManifest)
	}
	a.devServerURL = origin
	a.devGeneration = os.Getenv("ARC_DEV_GENERATION")
	a.entryCSS = nil
	if entryModule != "" {
		a.devEntry = strings.TrimLeft(entryModule, "/")
	}
	a.entryJS = origin + "/" + a.devEntry
}

func readViteManifest(fsys fs.FS) (string, []string, bool) {
	var raw []byte
	var err error
	for _, candidate := range []string{".vite/manifest.json", "manifest.json"} {
		raw, err = fs.ReadFile(fsys, candidate)
		if err == nil {
			break
		}
	}
	if err != nil {
		return "", nil, false
	}

	var manifest map[string]viteManifestEntry
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return "", nil, false
	}

	keys := make([]string, 0, len(manifest))
	for k := range manifest {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		entry := manifest[k]
		if !entry.IsEntry || entry.File == "" {
			continue
		}
		jsPath := "/" + strings.TrimLeft(entry.File, "/")
		cssPaths := make([]string, 0, len(entry.CSS))
		for _, css := range entry.CSS {
			cssPaths = append(cssPaths, "/"+strings.TrimLeft(css, "/"))
		}
		return jsPath, cssPaths, true
	}
	return "", nil, false
}
