package server

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestResolveGraphEvidenceRecoversDeletedWorktree(t *testing.T) {
	t.Parallel()
	dir, base := graphTestRepo(t)
	worktree := filepath.Join(t.TempDir(), "worktree")
	runGit(t, dir, "worktree", "add", "-q", "-b", "feature", worktree, base)
	common, err := graphGit(t.Context(), worktree, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "worktree", "remove", "-f", worktree)

	repos, missing := resolveGraphEvidence(t.Context(), []graphEvidence{
		{Dir: worktree}, // The chat's cwd hint comes before the recorded commit.
		{Dir: worktree, CommonDir: common, OID: base},
	})
	if missing != 0 || len(repos) != 1 || repos[0].dir != dir || len(repos[0].work) != 1 {
		t.Fatalf("repos = %+v, missing = %d", repos, missing)
	}
}

func TestChatGraphDrawsSharedLandingOnce(t *testing.T) {
	t.Parallel()
	dir, base := graphTestRepo(t)
	first := graphTestCommit(t, dir, "two\n", "first copy")
	runGit(t, dir, "branch", "preview", first)
	runGit(t, dir, "reset", "-q", "--hard", base)
	second := graphTestCommit(t, dir, "two\n", "second copy")
	runGit(t, dir, "reset", "-q", "--hard", base)
	target := graphTarget{"upstream/main", graphTestCommit(t, dir, "two\n", "landing")}

	r := graphRepo{dir: dir, work: []graphEvidence{{OID: first}, {OID: second}}}
	work, err := r.commits(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := drawGraphForRepo(t.Context(), dir, target, work)
	if err != nil {
		t.Fatal(err)
	}
	if len(work) != 3 || len(graph.Commits) != 4 {
		t.Fatalf("want two revisions, one landing and one base, got %+v", graph.Commits)
	}
	landing := graph.Commits[0]
	if landing.OID != target.oid || !landing.Main || landing.Subject != "landing" ||
		!slices.Contains(landing.Carries, first) || !slices.Contains(landing.Carries, second) {
		t.Fatalf("landing = %+v", landing)
	}
	if !slices.ContainsFunc(graph.Commits, func(c graphDrawn) bool {
		return c.OID == first && c.Branch == "preview" && c.Parent == base && c.Same
	}) {
		t.Fatalf("missing branch and base on original revision: %+v", graph.Commits)
	}
}

func TestChatGraphRewrites(t *testing.T) {
	dir, base := graphTestRepo(t)
	runGit(t, dir, "checkout", "-qb", "topic")
	first := graphTestCommit(t, dir, "original\n", "Feature")
	runGit(t, dir, "checkout", "main")
	if err := os.WriteFile(filepath.Join(dir, "other"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "other")
	main := graphTestCommit(t, dir, "one\n", "Advance main")
	runGit(t, dir, "checkout", "topic")
	runGit(t, dir, "rebase", "main")
	head := func() string {
		h, err := graphGit(t.Context(), dir, "rev-parse", "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	rebased := head()
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("revised\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "commit", "-a", "--amend", "-qm", "New title")
	amended := head()
	draw := func(branch string, ids ...string) map[string]graphDrawn {
		var work []graphCommit
		for _, id := range ids {
			work = append(work, graphCommit{OID: id, Branch: branch, Role: "work"})
		}
		g, err := drawGraphForRepo(t.Context(), dir, graphTarget{"origin/main", main}, work)
		if err != nil {
			t.Fatal(err)
		}
		byID := map[string]graphDrawn{}
		for _, c := range g.Commits {
			byID[c.OID] = c
		}
		return byID
	}
	runGit(t, dir, "switch", "-qc", "follow", rebased)
	next := graphTestCommit(t, dir, "more\n", "Follow-up")
	runGit(t, dir, "switch", "topic")
	got := draw("topic", amended, rebased, first)
	if r := got[rebased].Rewrite; r == nil || r.From != first || r.Onto != main || !r.Target || !slices.Contains(got[rebased].Carries, first) {
		t.Fatalf("rebase: %+v", r)
	}
	if r := got[amended].Rewrite; r == nil || r.From != rebased || r.Onto != "" || got[amended].Parent != main || got[first].Parent != base {
		t.Fatalf("amend: %+v", r)
	}
	runGit(t, dir, "commit", "--amend", "-qm", "Final title")
	final := head()
	chain := draw("topic", next, first)
	if chain[next].Parent != rebased || chain[rebased].Rewrite == nil || chain[rebased].Rewrite.From != first || chain[rebased].Parent != main {
		t.Fatalf("missing intermediate rebase: %+v", chain)
	}
	gap := draw("topic", final, first)
	if gap[first].RebasedOnto != main || gap[final].Rewrite != nil || slices.Contains(gap[final].Carries, first) {
		t.Fatalf("lost rebase or invented an edge across missing drafts: %+v", gap)
	}
	compact := draw("topic", final, amended, rebased, first)
	if r := compact[final].Rewrite; r == nil || r.From != amended || compact[amended].Rewrite != nil || compact[rebased].Rewrite == nil ||
		compact[amended].SupersededBy != final || compact[rebased].SupersededBy != amended {
		t.Fatalf("consecutive amends: %+v", r)
	}
	runGit(t, dir, "branch", "reset-only", first)
	runGit(t, dir, "branch", "-f", "reset-only", rebased)
	for _, row := range draw("reset-only", rebased, first) {
		if row.Rewrite != nil || row.RebasedOnto != "" || row.SupersededBy != "" {
			t.Fatalf("invented rewrite: %+v", row.Rewrite)
		}
	}
}

func TestChatGraphRebaseOntoLanding(t *testing.T) {
	dir, _ := graphTestRepo(t)
	runGit(t, dir, "switch", "-qc", "topic")
	original := graphTestCommit(t, dir, "feature\n", "Local")
	runGit(t, dir, "switch", "main")
	landed := graphTestCommit(t, dir, "feature\n", "Upstream")
	runGit(t, dir, "switch", "topic")
	runGit(t, dir, "rebase", "main")
	g, err := drawGraphForRepo(t.Context(), dir, graphTarget{"upstream/main", landed}, []graphCommit{
		{OID: original, Branch: "topic", Role: "work", Landed: landed, Kind: "equivalent"},
		{OID: landed, Branch: "upstream/main", Role: "upstream"},
	})
	if err != nil {
		t.Fatal(err)
	}
	tree := graphWorking{GitRoot: dir, Branch: "topic", Head: landed}
	tree.linkBranch(t.Context(), "", []graphDrawing{g}, true)
	if tree.Rebased || !slices.ContainsFunc(g.Commits, func(c graphDrawn) bool {
		return c.OID == original && c.RebasedOnto == landed
	}) {
		t.Fatalf("expected rebase on the source only: %+v %+v", tree, g.Commits)
	}
}

func TestChatGraphCombinedPatch(t *testing.T) {
	dir, base := graphTestRepo(t)
	runGit(t, dir, "checkout", "-qb", "topic")
	graphTestCommit(t, dir, "draft\n", "Start")
	old := graphTestCommit(t, dir, "done\n", "Finish")
	for _, contents := range []string{"done \n", "done\n"} {
		runGit(t, dir, "reset", "--hard", base)
		next := graphTestCommit(t, dir, contents, "Finish")
		g, err := drawGraphForRepo(t.Context(), dir, graphTarget{"main", base}, []graphCommit{
			{OID: old, Branch: "topic", Role: "work"}, {OID: next, Branch: "topic", Role: "work"},
		})
		if err != nil {
			t.Fatal(err)
		}
		got := slices.ContainsFunc(g.Commits, func(c graphDrawn) bool {
			return c.OID == next && c.Rewrite != nil && c.Rewrite.Combined && c.Rewrite.From == old && slices.Contains(c.Carries, old)
		})
		if got != (contents == "done\n") {
			t.Fatalf("combined %q = %v", contents, got)
		}
		runGit(t, dir, "reset", "--hard", old)
	}
}

func TestChatGraphPatchCopies(t *testing.T) {
	dir, base := graphTestRepo(t)
	one := graphTestCommit(t, dir, "two\n", "Update")
	runGit(t, dir, "switch", "--detach", base)
	runGit(t, dir, "commit", "--allow-empty", "-qm", "Advance")
	two := graphTestCommit(t, dir, "two\n", "Update")
	other := graphTestCommit(t, dir, "three\n", "Update")
	g, err := drawGraphForRepo(t.Context(), dir, graphTarget{}, []graphCommit{{OID: one, Subject: "Update", Branch: "main"}, {OID: two, Subject: "Update", Branch: "topic"}, {OID: other, Subject: "Update"}})
	if err != nil {
		t.Fatal(err)
	}
	var copies int
	for _, c := range g.Commits {
		if c.CopyOf != "" {
			copies++
			if c.OID == other || c.CopyOf == other || c.Parent == c.CopyOf {
				t.Fatalf("incorrect patch copy: %+v", c)
			}
		}
	}
	if copies != 1 {
		t.Fatalf("wanted one copy, got %v", g.Commits)
	}
}
