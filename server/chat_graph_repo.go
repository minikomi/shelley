package server

import (
	"cmp"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type graphRepo struct {
	dir  string
	work []graphEvidence
}
type graphTarget struct{ ref, oid string }

func graphGitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0")
	return cmd
}

func graphGit(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := graphGitCommand(ctx, dir, args...).Output()
	return strings.TrimSuffix(string(out), "\n"), err
}

// A worktree path can be deleted or reused by a different repository.
func graphSurvivingCheckout(ctx context.Context, common string) string {
	worktrees, err := graphGit(ctx, common, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(worktrees, "\x00") {
		candidate, ok := strings.CutPrefix(line, "worktree ")
		if !ok || !filepath.IsAbs(candidate) || candidate == common {
			continue
		}
		found, err := graphGit(ctx, candidate, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err == nil && found == common {
			return candidate
		}
	}
	return ""
}

// A deleted worktree may have left its objects in another checkout. Never
// resolve a short ID across multiple possible repositories.
func resolveGraphEvidence(ctx context.Context, evidence []graphEvidence) ([]*graphRepo, int) {
	dirs := map[string]*graphRepo{}
	byCommon := map[string]*graphRepo{}
	var repos []*graphRepo
	register := func(dir, common string) *graphRepo {
		if byCommon[common] == nil {
			r := &graphRepo{dir: dir}
			byCommon[common] = r
			repos = append(repos, r)
		} else if r := byCommon[common]; r.dir == common {
			r.dir = dir
		}
		return byCommon[common]
	}
	for _, ev := range evidence {
		if ev.Machine != "" || !filepath.IsAbs(ev.Dir) {
			continue
		}
		if _, ok := dirs[ev.Dir]; ok || len(dirs) >= 64 {
			continue
		}
		dirs[ev.Dir] = nil
		common, err := graphGit(ctx, ev.Dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err == nil && common != "" {
			dirs[ev.Dir] = register(ev.Dir, common)
		}
	}
	// Only look for a replacement when no surviving checkout was seen in chat.
	for _, ev := range evidence {
		common := ev.CommonDir
		if _, tried := byCommon[common]; tried || ev.Machine != "" || !filepath.IsAbs(common) || len(byCommon) >= 64 {
			continue
		}
		byCommon[common] = nil
		if dir := graphSurvivingCheckout(ctx, common); dir != "" {
			register(dir, common)
		}
	}
	missing := 0
	for _, ev := range evidence {
		if ev.OID == "" && !ev.Unresolved {
			continue
		}
		if ev.Unresolved || ev.Machine != "" || !validCommitHash(ev.OID) {
			missing++
			continue
		}
		known := dirs[ev.Dir]
		if ev.CommonDir != "" {
			known = byCommon[ev.CommonDir]
			if known == nil {
				missing++
				continue
			}
		}
		candidates := repos
		if known != nil {
			candidates = []*graphRepo{known}
		}
		var repo *graphRepo
		var oid, title string
		for _, r := range candidates {
			line, err := graphGit(ctx, r.dir, "show", "-s", "--no-notes", "--format=%H %ct%x00%s", "--end-of-options", ev.OID+"^{commit}")
			full, rest, _ := strings.Cut(line, " ")
			stamp, subject, _ := strings.Cut(rest, "\x00")
			if err != nil || !strings.HasPrefix(full, ev.OID) || (ev.Subject != "" && subject != ev.Subject) {
				continue
			}
			if ev.Quiet {
				when, err := strconv.ParseInt(stamp, 10, 64)
				if err != nil || when > ev.Time+1 || ev.Time-when > 120 {
					continue
				}
			}
			if repo != nil {
				repo = nil
				break
			}
			repo, oid, title = r, full, subject
		}
		if repo == nil {
			// A log line is a candidate, not a known missing commit.
			if !ev.Quiet {
				missing++
			}
			continue
		}
		if slices.ContainsFunc(repo.work, func(item graphEvidence) bool { return item.OID == oid }) {
			continue
		}
		ev.OID, ev.Subject = oid, title
		repo.work = append(repo.work, ev)
	}
	return slices.DeleteFunc(repos, func(r *graphRepo) bool { return len(r.work) == 0 }), missing
}

// Compare against a local tracking ref. A graph read never contacts a remote.
func readGraphTarget(ctx context.Context, dir string) (graphTarget, error) {
	refs := []string{"upstream/HEAD", "upstream/main", "upstream/master", "origin/HEAD", "origin/main", "origin/master"}
	args := []string{"for-each-ref", "--format=%(refname:strip=2) %(objectname) %(symref:strip=2)"}
	for _, ref := range refs {
		args = append(args, "refs/remotes/"+ref)
	}
	out, err := graphGit(ctx, dir, args...)
	if err != nil {
		return graphTarget{}, err
	}
	targets := map[string]graphTarget{}
	for line := range strings.SplitSeq(out, "\n") {
		name, rest, _ := strings.Cut(line, " ")
		oid, sym, _ := strings.Cut(rest, " ")
		targets[name] = graphTarget{cmp.Or(sym, name), oid}
	}
	for _, ref := range refs {
		if target, ok := targets[ref]; ok {
			return target, nil
		}
	}
	return graphTarget{}, nil
}

// Resolve all missing branch names in one pass. A commit with several
// branches pointing at it does not identify a single checkout.
func (r graphRepo) branchNames(ctx context.Context) (map[string]string, error) {
	refs, err := graphGit(ctx, r.dir, "for-each-ref", "--format=%(objectname) %(refname:short)", "refs/heads")
	if err != nil {
		return nil, err
	}
	names := make(map[string]string)
	for line := range strings.SplitSeq(refs, "\n") {
		oid, name, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		if _, exists := names[oid]; exists {
			name = ""
		}
		names[oid] = name
	}
	return names, nil
}

// Keep each recorded revision and add each distinct upstream landing once.
// The drawing uses Git ancestry for bases and intervening commits.
func (r graphRepo) commits(ctx context.Context, target graphTarget) ([]graphCommit, error) {
	oids := make([]string, len(r.work))
	for i, w := range r.work {
		oids[i] = w.OID
	}
	var matches map[string]graphLanding
	var matchErr, refsErr error
	if target.oid != "" {
		matches, matchErr = graphLandings(ctx, r.dir, target.oid, oids)
	}
	var branches map[string]string
	if slices.ContainsFunc(r.work, func(w graphEvidence) bool { return w.Branch == "" }) {
		branches, refsErr = r.branchNames(ctx)
	}
	var commits []graphCommit
	seen := make(map[string]bool)
	for _, w := range slices.Backward(r.work) {
		m := matches[w.OID]
		c := graphCommit{OID: w.OID, Subject: w.Subject, Branch: cmp.Or(w.Branch, branches[w.OID]), Role: "work", Landed: m.OID, Kind: m.Kind}
		if m.Kind == "direct" {
			c.Role, c.Branch = "upstream", target.ref
		}
		commits = append(commits, c)
		seen[w.OID] = true
	}
	for _, c := range commits {
		if c.Landed != "" && !seen[c.Landed] {
			commits = append(commits, graphCommit{OID: c.Landed, Branch: target.ref, Role: "upstream"})
			seen[c.Landed] = true
		}
	}
	return commits, errors.Join(matchErr, refsErr)
}
