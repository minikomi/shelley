package skills

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveNames(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "skill.md")
	if err := os.WriteFile(path, []byte("skill"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.md")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("integration-two")))
	reserved := "same-project"
	in := []Skill{
		{Name: "same", Path: path}, {Name: "same", Path: link},
		{Name: "same", Source: "integration-two", Activate: "custom activation"},
		{Name: reserved, Source: "another"},
	}
	out := ResolveNames(in)
	if len(out) != 3 {
		t.Fatalf("expected canonical duplicate removed: %+v", out)
	}
	if out[0].Name != "same" || out[1].Name != "same-project-"+digest[:4] || out[2].Name != reserved {
		t.Fatalf("names not reserved/expanded: %+v", out)
	}
	if out[0].DeclaredName != "same" || out[1].DeclaredName != "same" || out[0].Warning == "" || out[0].Warning != out[1].Warning {
		t.Fatalf("missing shared collision metadata: %+v", out)
	}
	if !strings.Contains(out[0].Warning, path) || !strings.Contains(out[0].Warning, "integration-two") {
		t.Fatalf("warning omits sources: %s", out[0].Warning)
	}
	if out[1].Activate != "custom activation" {
		t.Fatalf("changed custom activation: %s", out[1].Activate)
	}
	again := ResolveNames(out)
	for i := range out {
		if out[i].Name != again[i].Name || out[i].Warning != again[i].Warning {
			t.Fatalf("not idempotent: %+v", again)
		}
	}
}

func TestResolveNamesBuiltinActivation(t *testing.T) {
	out := ResolveNames([]Skill{{Name: "schedule", Source: "elsewhere"}, {Name: "schedule", Source: "skills/builtin/schedule/SKILL.md", Activate: "shelley skill cat schedule"}})
	if out[1].ActivationCommand() != "shelley skill cat "+out[1].Name {
		t.Fatalf("alias activation: %+v", out[1])
	}
}

func TestListAllDistinctFilesystemCollisions(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	for _, prefix := range []string{"one", "two"} {
		dir := filepath.Join(root, prefix, "same")
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: same\ndescription: Test\n---\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var matches []Skill
	for _, s := range ListAll(root, root) {
		if s.DeclaredName == "same" {
			matches = append(matches, s)
		}
	}
	if len(matches) != 2 || matches[0].Name != "same" || matches[1].Name == "same" || matches[0].Warning != matches[1].Warning {
		t.Fatalf("collisions: %+v", matches)
	}
}

func TestPersonalProjectAliasAndFind(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	for _, dir := range []string{filepath.Join(home, ".config", "agents", "skills", "shared"), filepath.Join(root, ".skills", "shared")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: shared\ndescription: Test\n---\n"+dir), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var shared []Skill
	for _, s := range ListAll(root, root) {
		if s.DeclaredName == "shared" {
			shared = append(shared, s)
		}
	}
	if len(shared) != 2 || shared[0].Name != "shared" || shared[1].Name != "shared-project" {
		t.Fatalf("got %+v", shared)
	}
	content, err := FindByName("shared-project", root)
	if err != nil || !strings.Contains(content, filepath.Join(root, ".skills")) {
		t.Fatalf("FindByName: %q %v", content, err)
	}
}

func TestSourceHashStableAfterContentEdit(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	for _, dir := range []string{filepath.Join(home, ".config", "agents", "skills", "shared"), filepath.Join(root, ".skills", "shared"), filepath.Join(root, ".skills", "shared-project")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(dir)
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+name+"\ndescription: Test\n---\ninitial"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(root, ".skills", "shared", "SKILL.md")
	alias := func() string {
		for _, s := range ListAll(root, root) {
			if s.Path == path {
				return s.Name
			}
		}
		t.Fatal("project skill missing")
		return ""
	}
	before := alias()
	if !strings.HasPrefix(before, "shared-project-") {
		t.Fatalf("expected hashed alias: %q", before)
	}
	if err := os.WriteFile(path, []byte("---\nname: shared\ndescription: Changed\n---\nnew contents"), 0644); err != nil {
		t.Fatal(err)
	}
	if after := alias(); before != after {
		t.Fatalf("alias changed after edit: %q => %q", before, after)
	}
}

func TestEmptyConfigSuppressesBuiltinAlongsideProject(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	config := filepath.Join(home, ".config", "agents", "skills", "schedule")
	project := filepath.Join(root, ".skills", "schedule")
	for _, dir := range []string{config, project} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(config, "SKILL.md"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "SKILL.md"), []byte("---\nname: schedule\ndescription: Project schedule\n---\n"), 0644); err != nil {
		t.Fatal(err)
	}
	var matches []Skill
	for _, s := range ListAll(root, root) {
		if s.DeclaredName == "schedule" {
			matches = append(matches, s)
		}
	}
	if len(matches) != 1 || matches[0].Path != filepath.Join(project, "SKILL.md") || matches[0].Name != "schedule" {
		t.Fatalf("unexpected schedule skills: %+v", matches)
	}
}

func TestListAllWithIntegrationsForEnvResolvesAfterFilter(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	integration := []Skill{{Name: "same", Source: "https://one/", When: "exe.dev"}, {Name: "same", Source: "https://two/"}}
	got := ListAllWithIntegrationsForEnv(root, root, integration, Env{})
	var matches []Skill
	for _, s := range got {
		if s.DeclaredName == "same" {
			matches = append(matches, s)
		}
	}
	if len(matches) != 1 || matches[0].Name != "same" || matches[0].Source != "https://two/" || matches[0].Warning != "" {
		t.Fatalf("filter before resolving: %+v", matches)
	}
}
