package server

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// graphDrawing is one connected graph, children before parents.
type graphDrawing struct {
	GitRoot string       `json:"gitRoot"`
	Target  string       `json:"target"`
	Commits []graphDrawn `json:"commits"`
	partial bool
}

type graphAction struct {
	ID        string `json:"id"`
	ToolUseID string `json:"toolUseId,omitempty"`
	Label     string `json:"label"`
}

type graphDrawn struct {
	CopyOf       string `json:"copyOf,omitempty"`
	SupersededBy string `json:"supersededBy,omitempty"`
	RebasedOnto  string `json:"rebasedOnto,omitempty"`

	Rewrite  *graphRewrite `json:"rewrite,omitempty"`
	Actions  []graphAction `json:"actions,omitempty"`
	Checks   []graphCheck  `json:"checks,omitempty"`
	Merges   []string      `json:"merges,omitempty"`
	Chapter  *graphExcerpt `json:"chapter,omitempty"`
	OID      string        `json:"oid"`
	Subject  string        `json:"subject"`
	Detail   string        `json:"detail,omitempty"`
	Branch   string        `json:"branch,omitempty"`
	Added    int           `json:"added"`
	Removed  int           `json:"removed"`
	Main     bool          `json:"main,omitempty"` // on the target's first-parent path
	Base     bool          `json:"base,omitempty"` // only shows where a branch started
	Same     bool          `json:"same,omitempty"` // identical patch to the commit carrying it
	Match    string        `json:"match,omitempty"`
	MatchOID string        `json:"matchOid,omitempty"`

	// Parent is the nearest drawn first-parent ancestor, Skipped the commits
	// between, and Between the newest of those.
	Parent  string           `json:"parent,omitempty"`
	Skipped int              `json:"skipped,omitempty"`
	Between []graphGapCommit `json:"between,omitempty"`
	// Carries are commits whose changes are in this one without being ancestors.
	Carries []string `json:"carries,omitempty"`

	Quote  *graphExcerpt `json:"quote,omitempty"`
	Shots  []string      `json:"shots,omitempty"`
	Result *graphExcerpt `json:"result,omitempty"`

	recorded int64
	when     int64
}

const graphBetweenLimit = 50

type graphAncestry struct {
	parent   map[string]string
	parents  map[string][]string
	patches  map[string]*graphPatch
	drafts   map[string]string
	rewrites map[string]*graphRewrite
	rebases  map[string]string
	subject  map[string]string
	time     map[string]int64
	main     map[string]bool
}

func readGraphAncestry(ctx context.Context, root, target string, oids []string) (graphAncestry, error) {
	a := graphAncestry{parent: map[string]string{}, parents: map[string][]string{}, subject: map[string]string{}, time: map[string]int64{}, main: map[string]bool{}}
	args := append([]string{"log", "--topo-order", "--no-notes", "-n", "20000", "--format=%H%x00%P%x00%ct%x00%s"}, oids...)
	if target != "" {
		args = append(args, target)
	}
	out, err := graphGit(ctx, root, append(args, "--")...)
	if err != nil {
		return a, err
	}
	for line := range strings.SplitSeq(out, "\n") {
		f := strings.SplitN(line, "\x00", 4)
		if len(f) != 4 {
			continue
		}
		a.parent[f[0]], _, _ = strings.Cut(f[1], " ")
		a.parents[f[0]] = strings.Fields(f[1])
		a.time[f[0]], _ = strconv.ParseInt(f[2], 10, 64)
		a.subject[f[0]] = f[3]
	}
	for oid := target; oid != ""; oid = a.parent[oid] {
		a.main[oid] = true
	}
	return a, nil
}

func drawGraphForRepo(ctx context.Context, root string, target graphTarget, work []graphCommit) (graphDrawing, error) {
	graph := graphDrawing{GitRoot: root, Target: target.ref}
	revs := make([]string, len(work))
	var credited, included []string
	drafts := make(map[string][]string)
	for i, c := range work {
		revs[i] = c.OID
		if c.Kind == "sourced" {
			credited = append(credited, c.OID, c.Landed)
		} else if c.Kind == "absorbed" {
			included = append(included, c.OID)
		} else if c.Landed == "" && c.Subject != "" {
			drafts[c.Subject] = append(drafts[c.Subject], c.OID)
		}
	}
	a, err := readGraphAncestry(ctx, root, target.oid, revs)
	if err != nil {
		return graph, err
	}
	if len(included) > 1 && slices.ContainsFunc(work, func(c graphCommit) bool { return c.Kind == "sourced" || c.Kind == "equivalent" }) {
		credited = append(credited, included...)
	}
	// Repeated subjects only narrow the comparison. Never connect copies by ancestry.
	for _, ids := range drafts {
		if len(ids) > 1 {
			credited = append(credited, ids...)
		}
	}
	if len(credited) > 0 {
		a.patches, graph.partial, err = graphPatchesBounded(ctx, root, credited...)
		if err != nil {
			return graph, err
		}
	}
	a.drafts = make(map[string]string)
	a.rewrites, a.rebases = graphRewrites(ctx, root, work, a, target.oid)
	graph.Commits = drawGraph(work, a)
	copies := make(map[string]string)
	for i := range graph.Commits {
		c := &graph.Commits[i]
		if c.Main || c.Match != "" || c.SupersededBy != "" || len(drafts[c.Subject]) < 2 {
			continue
		}
		if p := a.patches[c.OID]; p != nil && !p.unsupported && p.id != "" {
			key := p.id + c.Subject
			if first := copies[key]; first == "" {
				copies[key] = c.OID
			} else if r := a.rewrites[first]; len(c.Carries) == 0 && (r == nil || r.From != c.OID) {
				c.CopyOf = first
			}
		}
	}
	return graph, addGraphSizes(ctx, root, graph.Commits)
}

func drawGraph(ordered []graphCommit, a graphAncestry) []graphDrawn {
	nodes := map[string]*graphDrawn{}
	for _, c := range ordered {
		nodes[c.OID] = &graphDrawn{OID: c.OID, Subject: cmp.Or(c.Subject, a.subject[c.OID]), Branch: c.Branch, Main: a.main[c.OID], when: a.time[c.OID]}
	}
	for _, c := range ordered {
		oid := c.OID
		n := nodes[oid]
		n.RebasedOnto = a.rebases[oid]
		n.SupersededBy = a.drafts[oid]
		if c.Landed != "" {
			n.Match, n.MatchOID = c.Kind, c.Landed
			if n.Match == "direct" {
				n.Match = "ancestor"
			}
		}
		if from := nodes[n.MatchOID]; from != nil && from != n {
			from.Carries = append(from.Carries, oid)
			n.Same = n.Match == "equivalent"
			if n.Match == "sourced" {
				p, q := a.patches[oid], a.patches[from.OID]
				n.Same = p != nil && q != nil && p.id != "" && p.id == q.id
			}
		}
	}
	for id, r := range a.rewrites {
		if nodes[id] == nil {
			nodes[id] = &graphDrawn{OID: id, Subject: a.subject[id], Branch: nodes[r.From].Branch, when: a.time[id]}
		}
	}
	// Connect the oldest visible node of each branch to its base on main.
	for _, n := range nodes {
		if !n.Main {
			oid := a.parent[n.OID]
			for oid != "" && nodes[oid] == nil && !a.main[oid] {
				oid = a.parent[oid]
			}
			if a.main[oid] && nodes[oid] == nil {
				nodes[oid] = &graphDrawn{OID: oid, Subject: a.subject[oid], Main: true, Base: true, when: a.time[oid]}
			}
		}
	}
	for _, n := range nodes {
		slices.Sort(n.Carries)
		var between []graphGapCommit
		for oid, skipped := a.parent[n.OID], 0; oid != ""; oid, skipped = a.parent[oid], skipped+1 {
			if nodes[oid] != nil {
				n.Parent, n.Skipped, n.Between = oid, skipped, between
				break
			}
			if skipped < graphBetweenLimit {
				between = append(between, graphGapCommit{oid, a.subject[oid]})
			}
		}
		// Follow each non-first-parent path until its nearest drawn ancestor.
		seen := map[string]bool{n.Parent: true}
		for i, parent := range a.parents[n.OID] {
			if i == 0 {
				continue
			}
			queue := []string{parent}
			for len(queue) > 0 {
				oid := queue[0]
				queue = queue[1:]
				if seen[oid] {
					continue
				}
				seen[oid] = true
				if nodes[oid] == nil {
					queue = append(queue, a.parents[oid]...)
				} else if !slices.Contains(n.Carries, oid) {
					n.Carries = append(n.Carries, oid)
					n.Merges = append(n.Merges, oid)
				}
			}
		}
	}
	for id, r := range a.rewrites {
		n := nodes[id]
		n.Rewrite = r
		if !slices.Contains(n.Carries, r.From) {
			n.Carries = append(n.Carries, r.From)
		}
	}
	// A replay on a new base can change the patch ID. Only fold an older
	// contribution if it repeats the edits of a verified amendment's source.
	for _, n := range nodes {
		if !n.Same || n.Branch == "" || n.Rewrite == nil || n.Rewrite.Combined || n.Rewrite.Onto != "" {
			continue
		}
		from := nodes[n.Rewrite.From]
		p := a.patches[from.OID]
		if p == nil || p.unsupported || p.distinctive < 2 || from.MatchOID != n.MatchOID {
			continue
		}
		for _, old := range nodes {
			q := a.patches[old.OID]
			if old.Match == "absorbed" && old.MatchOID == n.MatchOID && old.Branch == n.Branch && old.when < from.when &&
				a.parent[old.OID] != a.parent[from.OID] && old.SupersededBy == "" && q != nil && !q.unsupported && maps.Equal(p.lines, q.lines) {
				old.SupersededBy = from.OID
			}
		}
	}
	return orderGraph(nodes)
}

// orderGraph returns children before their drawn parents.
func orderGraph(nodes map[string]*graphDrawn) []graphDrawn {
	all := slices.SortedFunc(maps.Values(nodes), func(a, b *graphDrawn) int {
		return cmp.Or(cmp.Compare(b.when, a.when), strings.Compare(a.OID, b.OID))
	})
	// A landing and its branch rejoin. Search their shared history only once.
	reaches := func(from, to string) bool {
		seen := make(map[string]bool)
		stack := []string{from}
		for len(stack) > 0 {
			i := len(stack) - 1
			id := stack[i]
			stack = stack[:i]
			if id == to {
				return true
			}
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			n := nodes[id]
			stack = append(stack, n.Parent)
			stack = append(stack, n.Carries...)
		}
		return false
	}
	waiting := map[string]int{}
	for _, n := range all {
		waiting[n.Parent]++
		carries := n.Carries
		n.Carries = nil
		for _, c := range carries {
			if !reaches(c, n.OID) && !reaches(n.Parent, c) {
				n.Carries = append(n.Carries, c)
				waiting[c]++
			}
		}
	}
	out := make([]graphDrawn, 0, len(all))
	// Prefer continuing the last branch. Otherwise start the newest ready tip.
	var next *graphDrawn
	for len(out) < len(all) {
		if next == nil {
			next = all[slices.IndexFunc(all, func(c *graphDrawn) bool { return waiting[c.OID] == 0 })]
		}
		if next.Rewrite != nil && !slices.Contains(next.Carries, next.Rewrite.From) {
			next.Rewrite = nil
		}
		out = append(out, *next)
		waiting[next.OID] = -1
		parents := append([]string{next.Parent}, next.Carries...)
		next = nil
		for _, id := range parents {
			waiting[id]--
			if next == nil && waiting[id] == 0 {
				next = nodes[id]
			}
		}
	}
	return out
}

// Show one concrete sentence from the commit itself when the chat has no
// measured result. Don't promote trailers, lists of commands or fragments.
func graphDetail(body string) string {
	lines := strings.Split(strings.TrimSpace(body), "\n")
	for i, line := range lines {
		if bullet, ok := strings.CutPrefix(line, "- "); ok {
			lines = []string{bullet}
			break
		}
		if i == 3 {
			break
		}
	}
	paragraph, _, _ := strings.Cut(strings.Join(lines, "\n"), "\n\n")
	text := strings.Join(strings.Fields(paragraph), " ")
	// A second sentence often explains the exception or consequence.
	if first, rest, ok := strings.Cut(text, ". "); ok {
		text = first + "."
		second, _, complete := strings.Cut(rest, ". ")
		if complete {
			second += "."
		}
		if strings.HasSuffix(second, ".") && len(text)+len(second)+1 <= 230 {
			text += " " + second
		}
	}
	if len(text) < 18 || len(text) > 230 || strings.Contains(text, "://") || strings.Contains(text, "@") ||
		!strings.HasSuffix(text, ".") || graphPrivateText(text) {
		return ""
	}
	return text
}

func addGraphSizes(ctx context.Context, root string, commits []graphDrawn) error {
	args := []string{"log", "--no-walk=unsorted", "--no-notes", "--numstat", "--no-renames", "--format=%x01%H%x00%b%x00"}
	byOID := make(map[string]*graphDrawn, len(commits))
	for i := range commits {
		c := &commits[i]
		args = append(args, c.OID)
		byOID[c.OID] = c
	}
	out, err := graphGit(ctx, root, args...)
	if err != nil {
		return err
	}
	for _, entry := range strings.Split(out, "\x01")[1:] {
		oid, rest, _ := strings.Cut(entry, "\x00")
		body, stats, _ := strings.Cut(rest, "\x00")
		c := byOID[oid]
		if c == nil {
			continue
		}
		if !c.Base {
			c.Detail = graphDetail(body)
		}
		c.Added, c.Removed, _ = parseDiffStat(stats)
	}
	return nil
}
