package server

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"shelley.exe.dev/db/generated"
)

type graphWorking struct {
	WorkspaceOnly bool             `json:"workspaceOnly,omitempty"`
	HistoryNotice string           `json:"historyNotice,omitempty"`
	Amendments    []graphDrawn     `json:"amendments,omitempty"`
	SamePatch     bool             `json:"samePatch,omitempty"`
	Rebased       bool             `json:"rebased,omitempty"`
	GraphRoot     string           `json:"graphRoot,omitempty"`
	Anchor        string           `json:"anchor,omitempty"`
	Newer         []graphGapCommit `json:"newer,omitempty"`
	Worktree      bool             `json:"worktree,omitempty"`
	GitRoot       string           `json:"gitRoot"`
	Branch        string           `json:"branch"`
	Head          string           `json:"head"`
	Files         int              `json:"files"`
	AtRef         string           `json:"atRef,omitempty"`
	TipAncestor   string           `json:"tipAncestor,omitempty"`
	TipGap        int              `json:"tipGap,omitempty"`
	Subject       string           `json:"subject,omitempty"`
}

// This is checkout state, not evidence that the chat authored each edit.
func (s *Server) graphWorkingTrees(ctx context.Context, chat string, graphs []graphDrawing) ([]graphWorking, error) {
	showBranch := len(graphs) == 0
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var cwd string
	var paths []string
	err := s.db.Queries(ctx, func(q *generated.Queries) error {
		conv, err := q.GetConversation(ctx, chat)
		if err != nil {
			return err
		}
		if conv.Cwd != nil {
			cwd = *conv.Cwd
		}
		paths, err = q.RecentCheckouts(ctx, generated.RecentCheckoutsParams{Chat: chat})
		return err
	})
	if err != nil {
		s.logger.Warn("read chat checkouts", "error", err)
		return nil, err
	}
	active := len(paths)
	if _, err := s.db.GetConversationVM(ctx, chat); errors.Is(err, sql.ErrNoRows) && filepath.IsAbs(cwd) {
		if root, err := graphGit(ctx, cwd, "rev-parse", "--show-toplevel"); err == nil {
			paths = includeWorkspace(paths, root)
		}
	}
	var trees []graphWorking
	for i, root := range paths {
		if i == active && len(trees) > 0 {
			break
		}
		if ctx.Err() != nil || !filepath.IsAbs(root) {
			continue
		}
		info, err := graphGit(ctx, root, "rev-parse", "--show-prefix", "--path-format=absolute", "--git-dir", "--git-common-dir")
		dirs := strings.Split(info, "\n")
		if err != nil || len(dirs) != 3 || dirs[0] != "" {
			continue
		}
		status, err := graphGit(ctx, root, "status", "--porcelain=v2", "--branch", "--no-ahead-behind", "--untracked-files=all")
		if err != nil {
			continue
		}
		tree := graphWorking{WorkspaceOnly: i == active, GitRoot: root, Worktree: dirs[1] != dirs[2]}
		// Without -z Git quotes newlines and emits one row per file, even for renames.
		for item := range strings.SplitSeq(status, "\n") {
			if oid, ok := strings.CutPrefix(item, "# branch.oid "); ok && validCommitHash(oid) {
				tree.Head = oid
			} else if branch, ok := strings.CutPrefix(item, "# branch.head "); ok {
				tree.Branch = branch
			} else if item != "" && item[0] != '#' {
				tree.Files++
			}
		}
		if !showBranch && tree.Head != "" {
			tree.linkBranch(ctx, dirs[2], graphs, len(trees) == 0)
		}
		if len(trees) > 0 && tree.Files == 0 && tree.GraphRoot == "" {
			continue
		}
		if tree.Head != "" && (tree.Anchor == "" || tree.SamePatch || tree.TipAncestor != "") && (len(trees) == 0 || showBranch || tree.GraphRoot != "") {
			target, err := readGraphTarget(ctx, root)
			if err == nil && target.oid == tree.Head {
				tree.AtRef = target.ref
			}
			if subject, err := graphGit(ctx, root, "show", "-s", "--format=%s", tree.Head); err == nil && !graphPrivateText(subject) {
				tree.Subject = subject
			}
		}
		trees = append(trees, tree)
	}
	return trees, ctx.Err()
}

// Keep live branch history separate from the commits attributed to the chat.
func (tree *graphWorking) linkBranch(ctx context.Context, common string, graphs []graphDrawing, latest bool) {
	for _, g := range graphs {
		tips := make(map[string]bool)
		seen := make(map[string]bool)
		work := make(map[string]bool)
		for _, c := range g.Commits {
			seen[c.OID] = true
			work[c.OID] = !c.Base
			if !c.Base && c.Branch == tree.Branch {
				tips[c.OID] = true
			}
		}
		if !latest && len(tips) == 0 {
			continue
		}
		if g.GitRoot != tree.GitRoot {
			dir, err := graphGit(ctx, g.GitRoot, "rev-parse", "--path-format=absolute", "--git-common-dir")
			if err != nil || dir != common {
				continue
			}
		}
		// The checkout still belongs to this repository after a rewrite.
		// Only actual ancestry gets a solid line to a chat commit.
		tree.GraphRoot = g.GitRoot
		if tips[tree.Head] || (latest && work[tree.Head]) {
			tree.Anchor = tree.Head
			return
		}
		if latest && tree.Branch == "(detached)" {
			if from := tree.detachedSource(ctx, work); from != "" {
				tree.Anchor, tree.SamePatch = from, true
				return
			}
		}
		log, err := graphGit(ctx, tree.GitRoot, "log", "--first-parent", "-64", "--format=%H %s", tree.Head)
		if err != nil {
			tree.HistoryNotice = "Couldn’t read branch history."
			return
		}
		var newer []graphGapCommit
		before := make(map[string][]graphGapCommit)
		for depth, line := range strings.Split(log, "\n") {
			oid, subject, _ := strings.Cut(line, " ")
			if latest && depth > 0 && work[oid] {
				tree.TipAncestor, tree.TipGap = oid, depth-1
				if !tips[oid] {
					return
				}
			}
			if tips[oid] {
				tree.Anchor, tree.Newer = oid, newer
				break
			}
			before[oid] = newer
			if len(newer) < 3 && !graphPrivateText(subject) {
				newer = append(newer, graphGapCommit{OID: oid, Subject: subject})
			}
		}
		if len(tips) == 0 || tree.Branch == "(detached)" {
			return
		}
		history, err := graphGit(ctx, tree.GitRoot, "reflog", "show", "-65", "--format=%H%x00%P%x00%gs%x00%s", "refs/heads/"+tree.Branch)
		if err != nil || !strings.HasPrefix(history, tree.Head+"\x00") {
			tree.HistoryNotice = "Branch history unavailable. Couldn’t verify amendments."
			return
		}
		// Follow ordinary commits by first parent. Inside an amend run all
		// parents must match. A reset or other rewrite breaks the chain.
		var drafts []graphDrawn
		var parents string
		expected := tree.Head
		rebased := false
		for i, line := range strings.Split(history, "\n") {
			if i == 64 {
				tree.HistoryNotice = "Only the last 64 branch updates were checked."
				return
			}
			fields := strings.Split(line, "\x00")
			if len(fields) != 4 {
				tree.HistoryNotice = "Branch history is incomplete."
				return
			}
			oid, action := fields[0], fields[2]
			if len(drafts) > 0 && fields[1] != parents {
				tree.HistoryNotice = "Amendment history is incomplete."
				return
			}
			if tips[oid] {
				tree.Rebased = rebased && tree.Anchor == ""
				if len(drafts) > 0 {
					if err := addGraphSizes(ctx, tree.GitRoot, drafts); err != nil {
						tree.HistoryNotice = "Couldn’t read earlier amendments."
						return
					}
					tree.Anchor, tree.Amendments, tree.Newer = oid, drafts, before[drafts[0].OID]
				}
				return
			}
			if strings.HasPrefix(action, "rebase (finish):") {
				rebased = rebased || !slices.ContainsFunc(g.Commits, func(c graphDrawn) bool {
					return c.Branch == tree.Branch && c.RebasedOnto == oid
				})
			}
			if len(drafts) == 0 {
				if _, ok := before[oid]; !ok || oid != expected {
					expected = ""
					continue
				}
				parents = fields[1]
			}
			switch {
			case strings.HasPrefix(action, "commit:"):
				expected, _, _ = strings.Cut(parents, " ")
				drafts = nil
			case strings.HasPrefix(action, "commit (amend):") && !seen[oid] && !graphPrivateText(fields[3]):
				seen[oid] = true
				drafts = append(drafts, graphDrawn{OID: oid, Subject: fields[3], Branch: tree.Branch})
			default:
				expected, drafts = "", nil
			}
		}
		if len(drafts) > 0 {
			tree.HistoryNotice = "Amendment history is incomplete."
		}
		return
	}
}

// A detached rebase leaves picks in this worktree's HEAD reflog. Only
// compare the tip with the checkout immediately before that rebase.
func (tree *graphWorking) detachedSource(ctx context.Context, work map[string]bool) string {
	log, err := graphGit(ctx, tree.GitRoot, "reflog", "show", "-65", "--format=%H%x00%gs", "HEAD")
	if err != nil || !strings.HasPrefix(log, tree.Head+"\x00") {
		return ""
	}
	lines := strings.Split(log, "\n")
	for i, line := range lines {
		_, action, _ := strings.Cut(line, "\x00")
		if strings.HasPrefix(action, "rebase (pick):") {
			continue
		}
		if i == 0 || i+1 == len(lines) || !strings.HasPrefix(action, "rebase (start):") {
			break
		}
		from, _, _ := strings.Cut(lines[i+1], "\x00")
		if !work[from] {
			break
		}
		patches, partial, err := graphPatchesBounded(ctx, tree.GitRoot, from, tree.Head)
		p, q := patches[from], patches[tree.Head]
		if err == nil && !partial && p != nil && q != nil && !p.unsupported && !q.unsupported && p.id != "" && p.id == q.id {
			return from
		}
		break
	}
	return ""
}
