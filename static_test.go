package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func serveAsset(h http.Handler, method, target string, header map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestStaticAssetsCaching(t *testing.T) {
	a := newStaticAssets(fstest.MapFS{
		"app.css":             {Data: []byte("body{}")},
		"vendor/lib/x.min.js": {Data: []byte("x()")},
		"templates/base.html": {Data: []byte("secret layout")},
	}, false)

	u := a.url("/app.css")
	if !strings.HasPrefix(u, "/app.css?v=") || len(u) != len("/app.css?v=")+12 {
		t.Fatalf("url = %q", u)
	}
	if a.url("/missing.js") != "/missing.js" {
		t.Errorf("unknown asset got a hash: %q", a.url("/missing.js"))
	}
	if a.url("/vendor/lib/x.min.js") == "/vendor/lib/x.min.js" {
		t.Error("vendored file without hash")
	}

	w := serveAsset(a, "GET", u, nil)
	if w.Code != 200 || w.Body.String() != "body{}" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("current version: %d %q %q", w.Code, w.Body.String(), w.Header().Get("Cache-Control"))
	}
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") {
		t.Errorf("content type %q", w.Header().Get("Content-Type"))
	}
	etag := w.Header().Get("ETag")

	for _, target := range []string{"/app.css", "/app.css?v=0123456789ab"} {
		w = serveAsset(a, "GET", target, nil)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %d %q, want 200 no-cache", target, w.Code, w.Header().Get("Cache-Control"))
		}
	}
	if w = serveAsset(a, "GET", "/app.css", map[string]string{"If-None-Match": etag}); w.Code != http.StatusNotModified {
		t.Errorf("revalidation: %d, want 304", w.Code)
	}
	for _, target := range []string{"/templates/base.html", "/missing.js", "/"} {
		if w = serveAsset(a, "GET", target, nil); w.Code != 404 {
			t.Errorf("%s: %d, want 404", target, w.Code)
		}
	}
	if w = serveAsset(a, "POST", u, nil); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", w.Code)
	}
}

func TestStaticAssetsLive(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "app.js")
	if err := os.WriteFile(file, []byte("one()"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newStaticAssets(os.DirFS(dir), true)
	before := a.url("/app.js")
	w := serveAsset(a, "GET", before, nil)
	if w.Header().Get("Cache-Control") != "no-store" || w.Body.String() != "one()" {
		t.Fatalf("live: %q %q", w.Header().Get("Cache-Control"), w.Body.String())
	}
	if err := os.WriteFile(file, []byte("two()"), 0o644); err != nil {
		t.Fatal(err)
	}
	if after := a.url("/app.js"); after == before {
		t.Error("the hash does not follow the edited file")
	}
	if w = serveAsset(a, "GET", "/app.js", nil); w.Body.String() != "two()" {
		t.Errorf("stale content %q", w.Body.String())
	}
}

// The layout references every asset with its hash.
func TestBaseLayoutVersionsAssets(t *testing.T) {
	u, err := newUI(&service{}, newStaticAssets(os.DirFS("web"), false))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := u.templates.ExecuteTemplate(&b, "base", uiPage{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(b.String(), "\n") {
		for _, attr := range []string{`href="/`, `src="/`} {
			i := strings.Index(line, attr)
			if i < 0 {
				continue
			}
			ref := line[i+len(attr)-1:]
			ref = ref[:strings.IndexByte(ref, '"')]
			if strings.Contains(ref, ".") && !strings.Contains(ref, "?v=") {
				t.Errorf("asset without version: %s", ref)
			}
		}
	}
}

// The build id changes with any frontend file, templates included, and
// marks every answer, so a tab of an older build can tell (ui.js).
func TestBuildMarksAnswers(t *testing.T) {
	files := fstest.MapFS{"ui.js": {Data: []byte("a()")}, "templates/base.html": {Data: []byte("v1")}}
	before := newStaticAssets(files, false).build
	files["templates/base.html"] = &fstest.MapFile{Data: []byte("v2")}
	a := newStaticAssets(files, false)
	if len(before) != 12 || a.build == before {
		t.Fatalf("build %q → %q", before, a.build)
	}
	if newStaticAssets(files, true).build != a.build {
		t.Fatal("the build must not depend on the development mode")
	}
	w := serveAsset(a.withBuild(http.NotFoundHandler()), http.MethodGet, "/anything", nil)
	if w.Header().Get("X-Wizard-Build") != a.build {
		t.Fatalf("header = %q", w.Header().Get("X-Wizard-Build"))
	}
}
