package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"golang.org/x/net/html"
)

type editSite struct {
	Port int    `json:"port"`
	Name string `json:"name"`
	Cwd  string `json:"cwd"`
	Chat string `json:"chat,omitempty"`
}

func installedSiteChat(dir string) string {
	f, err := os.Open(filepath.Join(dir, "index.html"))
	if err != nil {
		return ""
	}
	defer f.Close()
	z := html.NewTokenizer(io.LimitReader(f, 8<<20))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return ""
		case html.StartTagToken:
			t := z.Token()
			if t.Data != "script" {
				continue
			}
			var src, chat string
			for _, a := range t.Attr {
				switch a.Key {
				case "src":
					src = a.Val
				case "data-shelley-chat":
					chat = a.Val
				}
			}
			u, err := url.Parse(src)
			c, ce := url.Parse(chat)
			if err == nil && ce == nil && u.Path == "/edit-site/widget.js" && u.Host == c.Host && u.Scheme == c.Scheme && c.Host != "" {
				return chat
			}
		}
	}
}

func (s *Server) handleEditSites(w http.ResponseWriter, r *http.Request) {
	sites, err := discoverEditSites()
	if err != nil {
		http.Error(w, "Could not discover local sites", http.StatusInternalServerError)
		return
	}
	for i := range sites {
		sites[i].Chat = installedSiteChat(sites[i].Cwd)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sites)
}
