package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	siteembed "shelley.exe.dev/embed"
)

func registerSiteEditAssets(mux *http.ServeMux) {
	mux.HandleFunc("GET /edit-site/live.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, siteembed.Live)
	})
	mux.HandleFunc("GET /edit-site/widget.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		io.WriteString(w, siteembed.Widget)
	})
	mux.HandleFunc("GET /edit-site/composer.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		io.WriteString(w, siteembed.Composer)
	})
	for path, text := range map[string]string{
		"/edit-site/install.txt": siteembed.Install,
		"/edit-site/snippet.txt": siteembed.Snippet,
		"/edit-site/draft.py":    siteembed.Draft,
	} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			io.WriteString(w, text)
		})
	}
}

var draftChatID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)

func liveSiteDraft(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !draftChatID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		http.Error(w, "No home directory", 500)
		return
	}
	root, err := os.OpenRoot(filepath.Join(home, ".local", "state", "shelley", "site-edits", id))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	b, err := root.ReadFile("draft.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, 200, map[string]string{"html": string(b)})
}
