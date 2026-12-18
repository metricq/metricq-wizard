package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// staticAssets serves the frontend files (CSS, JS, vendored libraries, the
// logo) with content-hash cache busting. Templates reference every asset
// through url, which appends "?v=<hash of the file>". A request carrying the
// current hash may be cached for a year: a changed file gets a new URL. Any
// other request is revalidated with the ETag (304 when unchanged).
//
// live (WEB_DIR during development) re-reads every file on each request and
// forbids caching, so edits show up on reload.
type staticAssets struct {
	files fs.FS
	live  bool
	cache map[string]staticFile
	// build identifies the frontend (scripts, styles and templates) the
	// process serves. Every answer carries it (X-Wizard-Build), every page
	// has it in <meta name="wizard-build">: a tab opened before an update
	// keeps its old scripts while HTMX swaps in new HTML, and reloads when
	// the two differ (ui.js).
	build string
}

type staticFile struct {
	data []byte
	hash string
}

func newStaticAssets(files fs.FS, live bool) *staticAssets {
	a := &staticAssets{files: files, live: live, cache: map[string]staticFile{}}
	build := sha256.New()
	_ = fs.WalkDir(files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		f, ok := a.load(p)
		if !ok {
			return nil
		}
		build.Write([]byte(p + "\x00" + f.hash + "\x00"))
		if !live && !isTemplate(p) {
			a.cache[p] = f
		}
		return nil
	})
	a.build = hex.EncodeToString(build.Sum(nil)[:6])
	return a
}

// withBuild marks every answer with the frontend build it belongs to.
func (a *staticAssets) withBuild(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Wizard-Build", a.build)
		next.ServeHTTP(w, r)
	})
}

func isTemplate(name string) bool { return strings.HasPrefix(name, "templates/") }

func (a *staticAssets) load(name string) (staticFile, bool) {
	data, err := fs.ReadFile(a.files, name)
	if err != nil {
		return staticFile{}, false
	}
	sum := sha256.Sum256(data)
	return staticFile{data: data, hash: hex.EncodeToString(sum[:6])}, true
}

func (a *staticAssets) file(name string) (staticFile, bool) {
	if name == "" || isTemplate(name) {
		return staticFile{}, false
	}
	if a.live {
		return a.load(name)
	}
	f, ok := a.cache[name]
	return f, ok
}

// url returns the address of the asset at p ("/app.css") with its content
// hash; unknown files are returned unchanged.
func (a *staticAssets) url(p string) string {
	f, ok := a.file(strings.TrimPrefix(p, "/"))
	if !ok {
		return p
	}
	return p + "?v=" + f.hash
}

func (a *staticAssets) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	f, ok := a.file(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	switch {
	case a.live:
		w.Header().Set("Cache-Control", "no-store")
	case r.URL.Query().Get("v") == f.hash:
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	default:
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Set("ETag", `"`+f.hash+`"`)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(f.data))
}
