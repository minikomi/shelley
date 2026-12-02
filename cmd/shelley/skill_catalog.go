package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"shelley.exe.dev/client"
	"shelley.exe.dev/server"
	"shelley.exe.dev/skills"
)

// For a started conversation the server reads its saved prompt, not the
// shell's current directory. Never substitute fresh discovery on an error.
func conversationSkills(wd, id string) ([]server.SkillCatalogEntry, error) {
	httpc, base, err := client.RunningInstanceHTTPClient()
	if err != nil {
		return nil, err
	}
	defer httpc.CloseIdleConnections()
	httpc.Timeout = 15 * time.Second
	query := url.Values{"conversation_id": {id}, "cwd": {wd}}
	resp, err := httpc.Get(base + "/api/skills?" + query.Encode())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("reading conversation skills: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	var catalog server.SkillsResponse
	err = json.NewDecoder(resp.Body).Decode(&catalog)
	return catalog.Skills, err
}

func listSkills(wd, id string, out, warnings io.Writer) error {
	var entries []server.SkillCatalogEntry
	if id != "" {
		var err error
		entries, err = conversationSkills(wd, id)
		if err != nil {
			return err
		}
	} else {
		for _, s := range skills.ListAll(wd, "") {
			desc := s.Description
			if s.When != "" {
				desc = "[when: " + s.When + "] " + desc
			}
			entries = append(entries, server.SkillCatalogEntry{Name: s.Name, Description: desc, SourcePath: s.SourceLocation(), Warning: s.Warning})
		}
	}
	seen := make(map[string]bool)
	for _, e := range entries {
		fmt.Fprintf(out, "%s\t%s\t%s\n", e.Name, e.Description, e.SourcePath)
		if e.Warning != "" && !seen[e.Warning] {
			fmt.Fprintln(warnings, e.Warning)
			seen[e.Warning] = true
		}
	}
	return nil
}

func catSkill(wd, id, name string) (string, error) {
	if id == "" {
		return skills.FindByName(name, wd)
	}
	entries, err := conversationSkills(wd, id)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.Name != name {
			continue
		}
		if e.Unavailable {
			return "", fmt.Errorf("skill %q is unavailable: %s", name, e.Warning)
		}
		switch {
		case e.Origin == "File" && filepath.IsAbs(e.SourcePath):
			body, err := os.ReadFile(e.SourcePath)
			return string(body), err
		case e.Origin == "Built into Shelley":
			declared := e.DeclaredName
			if declared == "" {
				declared = e.Name
			}
			if e.SourcePath == "skills/builtin/"+declared+"/SKILL.md" {
				return skills.ReadBuiltin(declared)
			}
		case e.Origin == "Integration":
			httpc := &http.Client{Timeout: 15 * time.Second}
			resp, err := httpc.Get(e.SourcePath)
			if err != nil {
				return "", err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return "", fmt.Errorf("reading %s: %s", e.SourcePath, resp.Status)
			}
			// Match the size limit used when discovering integration skills.
			const maxBytes = 64 << 10
			b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
			if len(b) > maxBytes {
				return "", fmt.Errorf("reading %s: skill exceeds %d bytes", e.SourcePath, maxBytes)
			}
			return string(b), err
		}
		return "", fmt.Errorf("skill %q has no identifiable saved source; check its advertised activation command", name)
	}
	return "", fmt.Errorf("skill %q not found in this conversation", name)
}
