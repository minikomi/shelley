package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shelley.exe.dev/server"
)

func TestSkillSourceSurvivesConversationDirectoryChange(t *testing.T) {
	home, project, elsewhere := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	var entries []server.SkillCatalogEntry
	for _, row := range []struct{ path, name, body string }{
		{filepath.Join(home, ".config", "shelley", "twig"), "twig", "personal"},
		{filepath.Join(project, ".skills", "twig"), "twig-project", "project"},
	} {
		if err := os.MkdirAll(row.path, 0755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(row.path, "SKILL.md")
		body := "---\nname: twig\ndescription: " + row.body + "\n---\n" + row.body + "\n"
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, server.SkillCatalogEntry{Name: row.name, Description: row.body, Origin: "File", SourcePath: path})
	}
	var out, warnings bytes.Buffer
	if err := listSkills(project, "", &out, &warnings); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.Contains(out.String(), e.Name+"\t"+e.Description+"\t"+e.SourcePath+"\n") {
			t.Errorf("missing %s in %s", e.Name, out.String())
		}
		body, err := catSkill(project, "", e.Name)
		if err != nil || !strings.HasSuffix(body, "\n"+e.Description+"\n") {
			t.Errorf("%s: %q, %v", e.Name, body, err)
		}
	}
	if strings.Count(warnings.String(), "\n") != 1 || !strings.Contains(warnings.String(), "twig-project") {
		t.Errorf("expected one alias warning, got %q", warnings.String())
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/skills" || r.URL.Query().Get("conversation_id") != "saved" {
			t.Errorf("unexpected catalog lookup %s", r.URL)
		}
		json.NewEncoder(w).Encode(server.SkillsResponse{Skills: entries})
	}))
	defer api.Close()
	t.Setenv("SHELLEY_SOCKET", "")
	t.Setenv("SHELLEY_URL", api.URL)
	got, err := catSkill(elsewhere, "saved", "twig-project")
	if err != nil || !strings.HasSuffix(got, "\nproject\n") {
		t.Fatalf("pinned source: %q, %v", got, err)
	}
	if err := os.Remove(entries[1].SourcePath); err != nil {
		t.Fatal(err)
	}
	if _, err := catSkill(elsewhere, "saved", "twig-project"); err == nil || !strings.Contains(err.Error(), entries[1].SourcePath) {
		t.Fatalf("missing pinned source: %v", err)
	}
}
