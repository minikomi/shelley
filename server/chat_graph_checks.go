package server

import (
	"cmp"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"shelley.exe.dev/db/generated"
)

type graphCheck struct {
	Earlier   bool   `json:"earlier,omitempty"`
	Name      string `json:"name"`
	Passed    bool   `json:"passed"`
	ID        string `json:"id,omitempty"`
	ToolUseID string `json:"toolUseId,omitempty"`
}

type graphRun struct {
	seq, when            int64
	dir, command, origin string
	check                graphCheck
	beforeCommit         bool
}

type graphPush struct {
	oid    string
	action graphAction
}

// Only simple commands and && chains give us a reliable execution order.
func graphChain(command string) []string {
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil || len(file.Stmts) != 1 {
		return nil
	}
	var calls []string
	var visit func(*syntax.Stmt) bool
	visit = func(s *syntax.Stmt) bool {
		if s.Negated || s.Background || s.Coprocess {
			return false
		}
		if b, ok := s.Cmd.(*syntax.BinaryCmd); ok {
			return b.Op == syntax.AndStmt && visit(b.X) && visit(b.Y)
		}
		c, ok := s.Cmd.(*syntax.CallExpr)
		if !ok || len(c.Args) == 0 {
			return false
		}
		calls = append(calls, command[c.Args[0].Pos().Offset():c.End().Offset()])
		return true
	}
	if !visit(file.Stmts[0]) {
		return nil
	}
	return calls
}

var graphRunCandidate = regexp.MustCompile(`test|type-check|lint|build|push`)
var graphTask = regexp.MustCompile(`^(?:(?:\./)?scripts/with-node )?pnpm (?:--dir[ =](\S+) )?(?:run )?(type-check(?::vue)?|lint|test)(?:\s|$)`)
var graphTasks = map[string]string{"type-check": "Type checks", "type-check:vue": "Type checks", "lint": "Lint", "test": "UI tests"}
var graphGoPass = regexp.MustCompile(`(?m)^ok\s+\S+\s`)
var graphCompileOnly = regexp.MustCompile(`(?:^| )-run[ =](?:'\^\$'|"\^\$"|\^\$)(?: |$)`)
var graphGoFail = regexp.MustCompile(`(?m)^(?:--- )?FAIL\b`)
var graphCD = regexp.MustCompile(`^cd[ \t]+([./\w-]+)$`)
var graphPushTo = regexp.MustCompile(`^git (?:-C \S+ )*push (?:(?:--force-with-lease(?:=\S+)?|--force|-f|-u|--set-upstream|--atomic) )*([\w][\w.-]*)(?:\s|$)`)

var graphUIReport = regexp.MustCompile(`(?m)^(?:[0-9:]+ )?UI: (type-check(?::vue)?|lint)\s*$`)
var graphTestReport = regexp.MustCompile(`(?m)(?:^|[;\n])\s*(?:[A-Za-z_]\w*=\S+\s+)*go test\b(?:[^;\n|'"]|'[^'\n]*'|"[^"\n]*")*(?:$|;|\|\|\s*\{[^}]*\bexit [1-9])`)
var graphChangeDir = regexp.MustCompile(`(?:^|[\s;&|(])(?:cd|pushd|popd|-C|--cwd)(?:[\s=]|$)`)

func (h *graphHistory) recordRun(row generated.Message, toolID, dir, command, output string, success bool) {
	if !graphRunCandidate.MatchString(command) {
		return
	}
	if !filepath.IsAbs(dir) {
		dir = ""
	}
	origin := dir
	add := func(name, cwd string, passed, before bool) {
		check := graphCheck{Name: name, Passed: passed, ID: row.MessageID, ToolUseID: toolID}
		h.runs = append(h.runs, graphRun{row.SequenceID, row.CreatedAt.Unix(), cwd, command, origin, check, before})
	}
	calls := graphChain(command)
	// Compound jobs need a completed report. Exit status alone is ambiguous.
	if len(calls) == 0 && !strings.Contains(command, "<<") {
		if graphChangeDir.MatchString(command) {
			dir, origin = "", ""
		}
		if success && strings.Contains(command, "pnpm --dir ui run") && strings.Contains(command, "exit 1") && strings.Contains(output, "UI checks passed") {
			for _, m := range graphUIReport.FindAllStringSubmatch(output, -1) {
				add(graphTasks[m[1]], dir, true, false)
			}
		}
		if strings.ContainsAny(command, "$`") {
			dir = ""
		}
		if success && strings.Contains(command, "make build") && strings.Contains(output, "UI built in ") && strings.Contains(output, "go build -o bin/shelley ./cmd/shelley") {
			add("Build", dir, true, false)
		}
		failed := graphGoFail.MatchString(output)
		if graphTestReport.MatchString(command) && !strings.Contains(output, "[no tests to run]") && (failed || success && graphGoPass.MatchString(output)) {
			name := "Go tests"
			if strings.Contains(command, "LAZYCUE_INTEGRATION=1") && (strings.Contains(output, "shelley.exe.dev/test") || strings.Contains(output, "--- FAIL: TestE2E")) {
				name = "LazyCUE"
			}
			add(name, dir, !failed, false)
		}
	}
	sawGit := false
	for i, cmd := range calls {
		if strings.HasPrefix(cmd, "git ") {
			sawGit = true
			if success && strings.Count(command, "push ") == 1 && strings.Contains(output, "To ") {
				h.recordPush(row.MessageID, toolID, cmd, output)
			}
			continue
		}
		cwd, name := dir, ""
		switch {
		case strings.HasPrefix(cmd, "cd "), strings.HasPrefix(cmd, "cd\t"), cmd == "cd":
			m := graphCD.FindStringSubmatch(cmd)
			if m == nil || strings.HasPrefix(m[1], "-") {
				dir = ""
			} else if filepath.IsAbs(m[1]) {
				dir = filepath.Clean(m[1])
			} else if dir != "" {
				dir = filepath.Join(dir, m[1])
			}
			continue
		case strings.HasPrefix(cmd, "pushd"), strings.HasPrefix(cmd, "popd"):
			dir = ""
			continue
		case cmd == "go test" || strings.HasPrefix(cmd, "go test "):
			if success && !graphGoPass.MatchString(output) {
				continue
			}
			name = "Go tests"
			if graphCompileOnly.MatchString(cmd) {
				name = "Go compile"
			} else if strings.Contains(command, "LAZYCUE_INTEGRATION=1") && strings.Contains(cmd, "./test") {
				if strings.Contains(output, "[no tests to run]") {
					continue
				}
				name = "LazyCUE"
			}
		case cmd == "make build":
			name = "Build"
		case cmd == "node --test" || strings.HasPrefix(cmd, "node --test "):
			name = "UI tests"
		default:
			task := graphTask.FindStringSubmatch(cmd)
			if task == nil {
				continue
			}
			if task[1] != "" && (!filepath.IsLocal(task[1]) || strings.ContainsAny(task[1], `'"~\`)) {
				cwd = ""
			}
			name = graphTasks[task[2]]
		}
		// Only a failing test report identifies a failure in a longer chain.
		if !success && len(calls) > 1 && !(name == "Go tests" && graphGoFail.MatchString(output) && strings.Count(command, "go test") == 1) {
			continue
		}
		if strings.ContainsAny(command, "$`") || strings.Contains(command, " -C") || strings.Contains(command, " --cwd") {
			cwd = ""
		}
		before := success && toolID != "" && !sawGit && i == len(calls)-2 &&
			strings.HasPrefix(calls[i+1]+" ", "git commit ")
		add(name, cwd, success, before)
	}
}

func (h *graphHistory) recordPush(message, tool, cmd, output string) {
	remote := graphPushTo.FindStringSubmatch(cmd)
	if remote == nil || strings.Contains(cmd, "--dry-run") || slices.Contains(strings.Fields(cmd), "-n") {
		return
	}
	for _, m := range graphPushUpdate.FindAllStringSubmatch(output, -1) {
		label := "Pushed to "
		if strings.HasPrefix(m[0], " + ") {
			label = "Force-pushed to "
		}
		action := graphAction{ID: message, ToolUseID: tool, Label: label + remote[1] + "/" + m[2]}
		h.pushes = append(h.pushes, graphPush{m[1], action})
	}
}

func (h *graphHistory) attachRuns(chat string, data *chatGraph) {
	for _, push := range h.pushes {
		if c := data.uniqueCommit(push.oid); c != nil {
			c.Actions = append(c.Actions, push.action)
		}
	}
	// A run finishing after the last Git action has no following commit.
	var lastAction int64
	for _, ev := range h.evidence {
		if ev.Chat == chat && (ev.OID != "" || ev.Unresolved) {
			lastAction = max(lastAction, ev.Sequence)
		}
	}
	type retry struct {
		dst                *[]graphCheck
		dir, command, name string
	}
	seen := make(map[retry]bool)
	for _, run := range slices.Backward(h.runs) {
		dst := &data.Checks
		if run.seq > lastAction {
			dst = &data.LatestChecks
		} else if c := data.nextCheckCommit(chat, run, h.evidence); c != nil {
			dst = &c.Checks
		}
		key := retry{dst, run.dir, run.command, run.check.Name}
		if (dst == &data.Checks || dst == &data.LatestChecks) && run.check.Name == "Build" {
			key.dir, key.command = cmp.Or(run.dir, run.origin), "make build"
		}
		if dst == &data.LatestChecks && run.check.Name == "Build" && key.dir != "" {
			run.check.Earlier = seen[key] && run.check.Passed
			data.LatestChecks = append(data.LatestChecks, run.check)
			seen[key] = true
			continue
		}
		if key.dir == "" || !seen[key] {
			*dst = append(*dst, run.check)
			seen[key] = true
		}
	}
}

// Keep ambiguous runs in the chat. A rebase in the same job happens after
// the original commit, so pre-commit checks belong with the original.
func (data *chatGraph) nextCheckCommit(chat string, run graphRun, evidence []graphEvidence) *graphDrawn {
	if run.dir == "" {
		return nil
	}
	var first *graphEvidence
	for i := range evidence {
		ev := &evidence[i]
		if ev.Chat != chat || ev.Sequence < run.seq || ev.Machine != "" ||
			ev.OID == "" && !ev.Unresolved || ev.Dir != "" && ev.Dir != run.dir {
			continue
		}
		if first != nil && ev.Sequence != first.Sequence {
			break
		}

		if ev.Dir == "" || ev.Unresolved || ev.Time-run.when > 2*60*60 {
			return nil
		}
		if ev.Sequence == run.seq && (!run.beforeCommit || first != nil || ev.ToolUseID != run.check.ToolUseID) {
			return nil
		}
		if first == nil {
			first = ev
		} else if ev.Action != "Rebased" || first.Action == "Rebased" {
			return nil
		}
	}
	if first == nil {
		return nil
	}
	return data.uniqueCommit(first.OID)
}

func (data *chatGraph) uniqueCommit(prefix string) *graphDrawn {
	var found *graphDrawn
	for _, graph := range data.Graphs {
		for i := range graph.Commits {
			c := &graph.Commits[i]
			if !strings.HasPrefix(c.OID, prefix) {
				continue
			}
			if found != nil || c.Base {
				return nil
			}
			found = c
		}
	}
	return found
}

var graphPushUpdate = regexp.MustCompile(`(?m)^ (?:\+| ) [0-9a-f]{7,64}\.{2,3}([0-9a-f]{7,64}) +\S+ -> (?:refs/heads/)?([a-zA-Z0-9_./-]+)(?: \(forced update\))?\r?$`)
