package server

import (
	"os"
	"strings"
	"testing"
)

func TestChatGraphLinkedWorktreeHead(t *testing.T) {
	repo, anchor := graphTestRepo(t)
	head := func(dir string) string { return strings.TrimSpace(testGitOutput(t, dir, "rev-parse", "HEAD")) }
	dir := t.TempDir()
	runGit(t, repo, "worktree", "add", "-q", "-b", "preview", dir)
	common := strings.TrimSpace(testGitOutput(t, dir, "rev-parse", "--path-format=absolute", "--git-common-dir"))
	graphs := []graphDrawing{{GitRoot: repo, Commits: []graphDrawn{{OID: anchor, Branch: "preview"}}}}
	checkout := func(common string) graphWorking {
		tree := graphWorking{GitRoot: dir, Branch: "preview", Worktree: true, Head: head(dir)}
		tree.linkBranch(t.Context(), common, graphs, true)
		return tree
	}
	if got := checkout(common); got.Anchor != anchor || len(got.Newer) != 0 {
		t.Fatalf("clean branch at chat commit: %+v", got)
	}
	runGit(t, dir, "commit", "--allow-empty", "-qm", "External update")
	update := head(dir)
	runGit(t, dir, "commit", "--allow-empty", "-qm", "Follow-up")
	got := checkout(common)
	if got.GraphRoot != repo || got.Anchor != anchor || len(got.Newer) != 2 || got.Newer[0].OID != got.Head || got.Newer[1].OID != update || len(graphs[0].Commits) != 1 {
		t.Fatalf("live commits should stay separate from chat work: %+v", got)
	}
	graphs[0].Commits[0].Branch = "upstream/main"
	if got := checkout(common); got.TipAncestor != anchor || got.TipGap != 1 || got.Anchor != "" {
		t.Fatalf("missing checkout ancestry across branch names: %+v", got)
	}
	graphs[0].Commits[0].Branch = "preview"
	if other := checkout(t.TempDir()); other.Anchor != "" || other.GraphRoot != "" {
		t.Fatal("branch name and history do not identify the same repository")
	}
	runGit(t, repo, "commit", "--allow-empty", "-qm", "Unrelated")
	graphs[0].Commits[0].OID = head(repo)
	if other := checkout(common); other.Anchor != "" || other.Rebased {
		t.Fatal("branch name alone does not establish ancestry")
	}

	graphs[0].Commits[0].OID = update
	runGit(t, dir, "rebase", "main")
	got = checkout(common)
	if got.GraphRoot != repo || !got.Rebased || got.Anchor != "" || len(got.Newer) != 0 {
		t.Fatalf("rebased tip must stay visible without claiming ancestry: %+v", got)
	}
	runGit(t, dir, "reset", "--soft", "main")
	runGit(t, dir, "commit", "--allow-empty", "-qm", "Combined work")
	got = checkout(common)
	if got.GraphRoot != repo || !got.Rebased || got.Head == update || got.Anchor != "" {
		t.Fatalf("squashed tip should retain rebase evidence: %+v", got)
	}
}

func TestChatGraphLiveAmendments(t *testing.T) {
	dir, base := graphTestRepo(t)
	runGit(t, dir, "switch", "-qc", "preview")
	source := graphTestCommit(t, dir, "two\n", "Chat change")
	head := func() string { return strings.TrimSpace(testGitOutput(t, dir, "rev-parse", "HEAD")) }
	graphs := []graphDrawing{{GitRoot: dir, Commits: []graphDrawn{{OID: source, Branch: "preview"}, {OID: base, Branch: "preview"}}}}
	checkout := func() graphWorking {
		tree := graphWorking{GitRoot: dir, Branch: "preview", Head: head()}
		tree.linkBranch(t.Context(), "", graphs, true)
		return tree
	}
	runGit(t, dir, "commit", "--amend", "--allow-empty", "-qm", "Draft")
	draft := head()
	if err := os.WriteFile(dir+"/file", []byte("new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "file")
	runGit(t, dir, "commit", "--amend", "-qm", "Current")
	got := checkout()
	if got.Anchor != source || len(got.Amendments) != 2 || got.Amendments[0].OID != got.Head || got.Amendments[0].Added != 1 || got.Amendments[1].OID != draft || len(graphs[0].Commits) != 2 || len(got.Newer) != 0 {
		t.Fatalf("expected both live drafts, newest first, separate from chat evidence: %+v", got)
	}
	amended := got.Head
	runGit(t, dir, "commit", "--allow-empty", "-qm", "Later")
	runGit(t, dir, "commit", "--amend", "--allow-empty", "-qm", "Later edited")
	later := head()
	runGit(t, dir, "commit", "--allow-empty", "-qm", "Follow-up")
	got = checkout()
	if got.Anchor != source || len(got.Amendments) != 2 || got.Amendments[0].OID != amended || len(got.Newer) != 2 || got.Newer[0].OID != got.Head || got.Newer[1].OID != later || got.HistoryNotice != "" {
		t.Fatalf("follow-ups must stay separate from the amended chat commit: %+v", got)
	}
	graphs[0].Commits = graphs[0].Commits[:1]
	runGit(t, dir, "reset", "--soft", draft)
	runGit(t, dir, "commit", "--amend", "-qm", "After reset")
	if got = checkout(); got.Anchor != "" || len(got.Amendments) != 0 {
		t.Fatal("cannot cross a reset")
	}
	runGit(t, dir, "reflog", "expire", "--expire=all", "refs/heads/preview")
	if got = checkout(); got.Anchor != "" || got.GraphRoot != dir || got.HistoryNotice == "" {
		t.Fatal("expired history should leave a separate tip")
	}
}

func TestChatGraphDetachedTip(t *testing.T) {
	repo, base := graphTestRepo(t)
	runGit(t, repo, "switch", "--detach", base)
	source := graphTestCommit(t, repo, "feature\n", "Feature")
	runGit(t, repo, "switch", "main")
	runGit(t, repo, "commit", "--allow-empty", "-qm", "Advance")
	runGit(t, repo, "switch", "--detach", source)
	runGit(t, repo, "rebase", "main")
	head := strings.TrimSpace(testGitOutput(t, repo, "rev-parse", "HEAD"))
	checkout := func() graphWorking {
		tree := graphWorking{GitRoot: repo, Branch: "(detached)", Head: head}
		tree.linkBranch(t.Context(), "", []graphDrawing{{GitRoot: repo, Commits: []graphDrawn{{OID: source, Branch: "detached HEAD"}}}}, true)
		return tree
	}
	if got := checkout(); got.Anchor != source || !got.SamePatch || got.TipAncestor != "" {
		t.Fatalf("detached rebase: %+v", got)
	}
	runGit(t, repo, "switch", "--detach", source)
	runGit(t, repo, "switch", "--detach", head)
	if got := checkout(); got.Anchor != "" || got.SamePatch {
		t.Fatalf("checkout alone must not imply a rebase: %+v", got)
	}
}
