package skills

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// ResolveNames preserves source precedence while assigning every distinct skill
// a unique advertised name. The first source retains the declared name.
func ResolveNames(input []Skill) []Skill {
	var out []Skill
	seen := make(map[string]bool)
	groups := make(map[string][]int)
	reserved := make(map[string]bool)
	for _, s := range input {
		declared := s.DeclaredName
		if declared == "" {
			declared = s.Name
		}
		source := sourceIdentity(s)
		key := declared + "\x00" + source
		if seen[key] {
			continue
		}
		seen[key] = true
		s.Name = declared
		s.DeclaredName = declared
		s.Warning = ""
		groups[declared] = append(groups[declared], len(out))
		reserved[declared] = true
		out = append(out, s)
	}

	// Traverse in precedence order rather than map order for deterministic aliases.
	for i := range out {
		indices := groups[out[i].DeclaredName]
		if len(indices) < 2 || indices[0] == i {
			continue
		}
		s := &out[i]
		scope := skillScope(*s)
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(sourceIdentity(*s))))
		for n := 0; ; n++ {
			suffix := scope
			if n > 0 {
				length := n + 3
				maxHash := MaxNameLength - len(scope) - 7
				if length > maxHash {
					length = maxHash
				}
				suffix += "-" + digest[:length]
				if n+3 > maxHash {
					suffix += fmt.Sprintf("-%d", n+3-maxHash)
				}
			}
			max := MaxNameLength - len(suffix) - 1
			base := s.DeclaredName
			if len(base) > max {
				base = base[:max]
				for !utf8.ValidString(base) {
					base = base[:len(base)-1]
				}
				base = strings.TrimRight(base, "-")
			}
			alias := base + "-" + suffix
			if !reserved[alias] {
				reserved[alias] = true
				if s.Activate == "shelley skill cat "+s.DeclaredName {
					s.Activate = "shelley skill cat " + alias
				}
				s.Name = alias
				break
			}
		}
	}
	for name, indices := range groups {
		if len(indices) < 2 {
			continue
		}
		var sources []string
		for _, i := range indices {
			sources = append(sources, fmt.Sprintf("%s opens %s", out[i].Name, out[i].SourceLocation()))
		}
		warning := fmt.Sprintf("Multiple sources define %s: %s.", name, strings.Join(sources, "; "))
		for _, i := range indices {
			out[i].Warning = warning
		}
	}
	return out
}

func sourceIdentity(s Skill) string {
	if s.Path != "" {
		path, err := filepath.Abs(s.Path)
		if err == nil {
			if resolved, err := filepath.EvalSymlinks(path); err == nil {
				return resolved
			}
			return path
		}
	}
	return s.SourceLocation()
}

func skillScope(s Skill) string {
	if s.Scope != "" {
		return s.Scope
	}
	if strings.EqualFold(s.Origin, "Integration") || strings.Contains(s.Source, "://") {
		return "integration"
	}
	if strings.EqualFold(s.Origin, "Built into Shelley") || strings.HasPrefix(s.SourceLocation(), "skills/builtin/") {
		return "builtin"
	}
	for _, dir := range DefaultDirs() {
		rel, err := filepath.Rel(dir, s.Path)
		if s.Path != "" && err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "personal"
		}
	}
	return "project"
}
