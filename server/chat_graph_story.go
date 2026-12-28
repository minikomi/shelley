package server

import (
	"context"
	"slices"
	"strings"
)

// Only Git's branch reflog establishes a rewrite. Never infer one from a
// similar diff, a repeated title, or a branch moving to a different base.
type graphRewrite struct {
	Combined bool   `json:"combined,omitempty"`
	From     string `json:"from"`
	Target   bool   `json:"target,omitempty"`
	Onto     string `json:"onto,omitempty"`
}

func graphRewrites(ctx context.Context, root string, work []graphCommit, a graphAncestry, target string) (map[string]*graphRewrite, map[string]string) {
	branches := map[string]map[string]bool{}
	landings := map[string]string{}
	for _, c := range work {
		if c.Branch == "" || c.Role != "work" {
			continue
		}
		if branches[c.Branch] == nil {
			branches[c.Branch] = map[string]bool{}
		}
		branches[c.Branch][c.OID] = true
		if a.main[c.Landed] {
			landings[c.OID] = c.Landed
		}
	}
	rewrites := map[string]*graphRewrite{}
	rebasedOnto := map[string]string{}
	for branch, seen := range branches {
		if len(seen) < 2 && len(landings) == 0 {
			continue
		}
		log, err := graphGit(ctx, root, "reflog", "show", "-128", "--format=%H%x00%gs", "refs/heads/"+branch)
		if err != nil {
			continue // Deleted branches can still have drawn commits.
		}
		var id, action, priorDraft, replacement string
		amended := false
		for line := range strings.SplitSeq(log, "\n") {
			prev, msg, _ := strings.Cut(line, "\x00")
			// A reset followed by a fresh commit can flatten a stack onto a new base.
			if replacement != "" && seen[prev] && rewrites[replacement] == nil && combinedGraphPatch(ctx, root, a, prev, replacement) {
				rewrites[replacement] = &graphRewrite{From: prev, Combined: true}
			}
			replacement = ""
			if seen[id] && strings.HasPrefix(action, "commit:") && strings.HasPrefix(msg, "reset: ") && a.parent[id] == prev && a.main[prev] {
				replacement = id
			}
			amend := strings.HasPrefix(action, "commit (amend):")
			if seen[prev] && prev != id && rewrites[id] == nil {
				r := &graphRewrite{From: prev}
				if onto, ok := strings.CutPrefix(action, "rebase (finish): refs/heads/"+branch+" onto "); ok && validCommitHash(onto) {
					if seen[id] || interveningRebase(a, seen, id) {
						r.Onto, r.Target = onto, onto == target
						rewrites[id] = r
					} else if amended || (id == onto && landings[prev] == id) {
						// An amendment hid the new tip, or Git dropped a patch already upstream.
						rebasedOnto[prev] = onto
					}
				} else if seen[id] && amend && a.parents[id] != nil && slices.Equal(a.parents[prev], a.parents[id]) {
					// Link the latest pair. Older consecutive drafts can stay compact.
					a.drafts[prev] = id
					if id != priorDraft {
						rewrites[id] = r
					}
					priorDraft = prev
				}
			}
			amended = amend && (seen[id] || amended)
			id, action = prev, msg
		}
	}
	return rewrites, rebasedOnto
}

// Require matching net edits, including whitespace. The reset alone proves nothing.
func combinedGraphPatch(ctx context.Context, root string, a graphAncestry, old, next string) bool {
	base := old
	for !a.main[base] {
		if len(a.parents[base]) != 1 {
			return false
		}
		base = a.parent[base]
	}
	if old == base || a.parent[old] == base || len(a.parents[next]) != 1 {
		return false
	}
	patchID := func(start, end string) string {
		diff := graphGitCommand(ctx, root, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--binary", start, end, "--")
		out := cappedBuffer{max: 16 << 20}
		diff.Stdout = &out
		if diff.Run() != nil || out.over {
			return ""
		}
		id := graphGitCommand(ctx, root, "patch-id", "--verbatim")
		id.Stdin = &out.buf
		b, err := id.Output()
		if err != nil {
			return ""
		}
		return string(b)
	}
	want := patchID(a.parent[next], next)
	return want != "" && want == patchID(base, old)
}

// The chat may have recorded the next commit but missed the rebased tip.
func interveningRebase(a graphAncestry, seen map[string]bool, tip string) bool {
	if a.main[tip] || a.subject[tip] == "" || graphPrivateText(a.subject[tip]) {
		return false
	}
	for id := range seen {
		for p := a.parent[id]; p != "" && !seen[p] && !a.main[p]; p = a.parent[p] {
			if p == tip {
				return true
			}
		}
	}
	return false
}
