// Package reviewui serves the review web page: HTML, JS and CSS embedded in the binary,
// content-hashed so a deploy is never served stale, under the CSP of spec section 12. It only
// serves files; the page talks to the JSON API registered elsewhere.
//
// web/*.html, *.js and *.css are hand-written. web/dist/app.js and app.css are the React +
// Mantine bundle that scripts/build-reviewui builds from frontend/ (committed, so building
// this package never needs Node). Every asset is served by its base name, so a file in
// web/dist is referenced as /r/assets/app.js like any other.
package reviewui

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
)

//go:embed web
var webFS embed.FS

const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'"

type asset struct {
	body  []byte
	ctype string
}

type siteFiles struct {
	review, index []byte           // shells, asset references already rewritten to hashed names
	assets        map[string]asset // hashed name -> content
}

// site is built once at start-up from the embedded files.
var site = mustBuild()

func mustBuild() siteFiles {
	s := siteFiles{assets: map[string]asset{}}
	hashedName := map[string]string{} // "review.css" -> "review.3f9a1c0b7d.css"
	pages := map[string][]byte{}
	err := fs.WalkDir(webFS, "web", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		name := e.Name()
		body, err := webFS.ReadFile(p)
		if err != nil {
			return err
		}
		ext := path.Ext(name)
		switch ext {
		case ".html":
			pages[name] = body
		case ".js", ".css":
			if _, dup := hashedName[name]; dup {
				panic("reviewui: two assets named " + name + " under web/")
			}
			sum := sha256.Sum256(body)
			h := strings.TrimSuffix(name, ext) + "." + hex.EncodeToString(sum[:])[:10] + ext
			hashedName[name] = h
			ctype := "text/javascript; charset=utf-8"
			if ext == ".css" {
				ctype = "text/css; charset=utf-8"
			}
			s.assets[h] = asset{body: body, ctype: ctype}
		}
		return nil
	})
	if err != nil {
		panic(err)
	}
	rewrite := func(page []byte) []byte {
		out := string(page)
		for orig, h := range hashedName {
			out = strings.ReplaceAll(out, `"/r/assets/`+orig+`"`, `"/r/assets/`+h+`"`)
		}
		return []byte(out)
	}
	s.review = rewrite(pages["review.html"])
	s.index = rewrite(pages["index.html"])
	return s
}

func secure(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}

func notFound(w http.ResponseWriter) {
	secure(w)
	http.Error(w, "not found", http.StatusNotFound)
}

func page(body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		secure(w)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(body)
	}
}

var digits = regexp.MustCompile(`^[0-9]{1,18}$`)

// Mount registers GET /r/, GET /r/{id} and GET /r/assets/{file} on mux.
func Mount(mux *http.ServeMux) {
	index := page(site.index)
	review := page(site.review)
	mux.HandleFunc("GET /r/{$}", index)
	mux.HandleFunc("GET /r/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !digits.MatchString(r.PathValue("id")) {
			notFound(w)
			return
		}
		review(w, r)
	})
	mux.HandleFunc("GET /r/assets/{file}", func(w http.ResponseWriter, r *http.Request) {
		a, ok := site.assets[r.PathValue("file")]
		if !ok {
			notFound(w)
			return
		}
		secure(w)
		w.Header().Set("Content-Type", a.ctype)
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = w.Write(a.body)
	})
}
