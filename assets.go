package arc

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
)

type publicFile struct {
	rel  string
	etag string
}

type viteManifestEntry struct {
	File    string   `json:"file"`
	CSS     []string `json:"css"`
	IsEntry bool     `json:"isEntry"`
}

// WithAssets configures embedded production assets built by Vite (expects
// .vite/manifest.json or manifest.json, serves /assets/* with immutable caching,
// and serves non-internal root public/ files with ETag revalidation when no
// explicit route matches).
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
		a.publicFS = fsys
		a.publicFiles = indexPublicFiles(fsys)
	}
}

func hasDotSegment(p string) bool {
	for seg := range strings.SplitSeq(p, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func indexPublicFiles(fsys fs.FS) map[string]publicFile {
	files := make(map[string]publicFile)
	_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return nil
		}
		if hasDotSegment(p) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if p == "assets" && d.IsDir() {
			return fs.SkipDir
		}
		if d.IsDir() || p == "manifest.json" || p == "index.html" {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		f, err := fsys.Open(p)
		if err != nil {
			return nil
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, f)
		_ = f.Close()
		if copyErr != nil {
			return nil
		}
		sum := h.Sum(nil)
		files["/"+p] = publicFile{
			rel:  p,
			etag: fmt.Sprintf(`"%x"`, sum[:16]),
		}
		return nil
	})
	if len(files) == 0 {
		return nil
	}
	return files
}

func (a *App) servePublicFile(w http.ResponseWriter, r *http.Request, pf publicFile) {
	f, err := a.publicFS.Open(pf.rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate")
	w.Header().Set("ETag", pf.etag)
	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, r, info.Name(), info.ModTime(), rs)
		return
	}
	data, err := io.ReadAll(f)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), bytes.NewReader(data))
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
