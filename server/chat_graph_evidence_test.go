package server

import (
	"encoding/json"
	"testing"
	"time"

	"shelley.exe.dev/db/generated"
	"shelley.exe.dev/llm"
)

func TestChatGraphCommitRecorded(t *testing.T) {
	local := `[{"display":{"git_evidence":[{"worktree":"/src","commits":[{"oid":"123abcd"}]}]}}]`
	vm := `[{"display":{"git_evidence":[{"machine":"other","commits":[{"oid":"123abcd"}]}]}}]`
	notice := `{"background_job_id":"job","git_evidence":[{"commits":[{"oid":"123abcd"}]}]}`
	unresolved := `[{"display":{"git_evidence":[{"unresolved":true}]}}]`
	if !graphCommitRecorded(generated.Message{Type: "user", DisplayData: &local}) ||
		!graphCommitRecorded(generated.Message{Type: "user", UserData: &notice}) {
		t.Fatal("missing local or background commit")
	}
	for _, m := range []generated.Message{
		{Type: "user", DisplayData: &vm},
		{Type: "user", DisplayData: &unresolved},
		{Type: "user", DisplayData: &local, ForkedFromMessageID: &local},
		{Type: "gitinfo", UserData: &notice},
	} {
		if graphCommitRecorded(m) {
			t.Errorf("unexpected prewarm: %+v", m)
		}
	}
}

func TestChatGraphEvidence(t *testing.T) {
	display := `[{"tool_use_id":"bash","display":{"workingDir":"/repo","git_evidence":[{"machine":"vm","worktree":"/repo","common_dir":"/main/.git","commits":[{"oid":"0123456789abcdef","subject":"ship it","branch":"feature"}]}]}}]`
	for _, tc := range []struct {
		display              *string
		oid, machine, common string
	}{
		{&display, "0123456789abcdef", "vm", "/main/.git"},
		{nil, "0123456", "", ""},
	} {
		message := llm.Message{Content: []llm.Content{
			{Type: llm.ContentTypeToolUse, ID: "bash", ToolName: "bash", ToolInput: json.RawMessage(`{"command":"cd /repo && git commit -m x"}`)},
			{Type: llm.ContentTypeToolResult, ToolUseID: "bash", ToolResult: llm.TextContent("[feature 0123456] ship it")},
		}}
		raw, _ := json.Marshal(message)
		var h graphHistory
		h.scan("chat", []generated.Message{{Type: "user", LlmData: stringPtr(string(raw)), DisplayData: tc.display, CreatedAt: time.Unix(123, 0)}}, true)
		if len(h.evidence) != 1 {
			t.Fatalf("evidence: %+v", h.evidence)
		}
		ev := h.evidence[0]
		if ev.OID != tc.oid || ev.Machine != tc.machine || ev.CommonDir != tc.common ||
			ev.Time != 123 || ev.ToolUseID != "bash" || ev.Subject != "ship it" ||
			ev.Branch != "feature" || ev.Dir != "/repo" {
			t.Fatalf("evidence: %+v", ev)
		}
	}
}

func stringPtr(value string) *string { return &value }

func TestChatGraphActionSources(t *testing.T) {
	var h graphHistory
	row := generated.Message{MessageID: "results"}
	h.addCommitOutput("chat", row, "amend", `git -C "$WT" commit --amend`, "[branch 0123456] subject", "/other", true, nil)
	if len(h.evidence) != 1 || h.evidence[0].Dir != "" || h.evidence[0].OID != "0123456" {
		t.Fatalf("expected unscoped candidate: %+v", h.evidence)
	}
	h.recordRun(row, "push", "/repo", "git push origin main", "To example\n   1234567..0123456  main -> main", true)
	graph := graphDrawing{Commits: []graphDrawn{{OID: "0123456"}}}
	h.annotate("chat", graph, h.evidence)
	h.attachRuns("chat", &chatGraph{Graphs: []graphDrawing{graph}})
	actions := graph.Commits[0].Actions
	if len(actions) != 2 || actions[0].ToolUseID != "amend" || actions[1].ToolUseID != "push" {
		t.Fatalf("actions: %+v", actions)
	}
	h.addCommitOutput("chat", row, "quiet", `cd "$WT" && git commit -q`, "", "/other", true, nil)
	if len(h.evidence) != 2 || !h.evidence[1].Unresolved {
		t.Fatalf("missing unresolved commit: %+v", h.evidence)
	}
}

func TestChatGraphCheckSources(t *testing.T) {
	raw, err := json.Marshal(llm.Message{Content: []llm.Content{
		{Type: llm.ContentTypeToolUse, ID: "go", ToolName: "bash", ToolInput: json.RawMessage(`{"command":"go test ./..."}`)},
		{Type: llm.ContentTypeToolUse, ID: "other", ToolName: "bash", ToolInput: json.RawMessage(`{"command":"pwd"}`)},
		{Type: llm.ContentTypeToolResult, ToolUseID: "go", ToolResult: llm.TextContent("ok  example/pkg 0.1s")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	message := string(raw)
	job := `{"background_job_id":"job","command":"pnpm run type-check","tail":"$ tsc --noEmit","exit_code":0}`
	var h graphHistory
	h.scan("chat", []generated.Message{
		{Type: "user", SequenceID: 1, CreatedAt: time.Unix(1, 0), MessageID: "calls", LlmData: &message,
			DisplayData: stringPtr(`[{"tool_use_id":"go","display":{"workingDir":"/repo"}}]`)},
		{Type: "user", SequenceID: 4, MessageID: "notice", UserData: &job},
	}, true)
	h.evidence = []graphEvidence{
		{Chat: "chat", Dir: "/other", OID: "other", Sequence: 2, Time: 2},
		{Chat: "chat", Dir: "/repo", OID: "tip", Sequence: 3, Time: 3},
	}
	h.recordRun(generated.Message{SequenceID: 1, MessageID: "unknown"}, "cd", "/repo", `cd "$WT" && go test ./...`, "FAIL", false)
	h.recordRun(generated.Message{SequenceID: 5, MessageID: "failed"}, "a", "/repo", "go test ./...", "FAIL", false)
	h.recordRun(generated.Message{SequenceID: 6, MessageID: "rerun"}, "b", "/repo", "go test ./...", "ok  example/pkg 0.1s", true)
	rows := []graphDrawn{{OID: "tip"}, {OID: "other"}}
	data := chatGraph{Graphs: []graphDrawing{{Commits: rows}}}
	h.attachRuns("chat", &data)
	if len(rows[1].Checks) != 0 || len(rows[0].Checks) != 1 || rows[0].Checks[0] != (graphCheck{Name: "Go tests", Passed: true, ID: "calls", ToolUseID: "go"}) {
		t.Fatalf("pre-commit checks: %+v", rows[0].Checks)
	}
	if len(data.Checks) != 1 || data.Checks[0].ID != "unknown" || len(data.LatestChecks) != 2 ||
		data.LatestChecks[0] != (graphCheck{Name: "Go tests", Passed: true, ID: "rerun", ToolUseID: "b"}) ||
		data.LatestChecks[1] != (graphCheck{Name: "Type checks", Passed: true, ID: "notice"}) {
		t.Fatalf("incorrect check links: %+v", data)
	}
}

func TestChatGraphUnresolvedActionStopsCheck(t *testing.T) {
	var h graphHistory
	h.recordRun(generated.Message{SequenceID: 1, CreatedAt: time.Unix(11, 0), MessageID: "test"}, "go", "/repo", "go test ./...", "ok  example/pkg 0.1s", true)
	h.capture("chat", generated.Message{Type: "user", SequenceID: 2, CreatedAt: time.Unix(12, 0),
		DisplayData: stringPtr(`[{"display":{"git_evidence":[{"worktree":"/repo","unresolved":true}]}}]`)}, true)
	h.evidence = append(h.evidence, graphEvidence{Chat: "chat", Dir: "/repo", OID: "later", Sequence: 3, Time: 13})
	rows := []graphDrawn{{OID: "later"}}
	data := chatGraph{Graphs: []graphDrawing{{Commits: rows}}}
	h.attachRuns("chat", &data)
	if len(rows[0].Checks) != 0 || len(data.Checks) != 1 || data.Checks[0].ID != "test" {
		t.Fatalf("later commit: %v, unlinked: %v", rows[0].Checks, data.Checks)
	}
}

func TestChatGraphCheckAttribution(t *testing.T) {
	const check = "scripts/with-node pnpm --dir ui run type-check"
	const chain = "sed -i 's/10/100/' history.go && go test ./... && git commit -am change"
	for _, tc := range []struct {
		command      string
		seq          int64
		tool, linked string
	}{
		{chain, 1, "call", "Go tests"},
		{chain, 1, "sibling", ""},
		{"git commit -am change && go test ./...", 1, "call", ""},
		{"go test ./... && edit && git commit -am change", 1, "call", ""},
		{"cd elsewhere && " + chain, 1, "call", ""},
		{"cd /repo && go test ./...", 2, "", "Go tests"},
		{check + " 2>&1 &&\n" + check + ":vue", 2, "", "Type checks"},
		{"pnpm --dir ../other run type-check", 2, "", ""},
		{`pnpm --dir "/other" run type-check`, 2, "", ""},
		{"make build", 2, "", "Build"},
		{"pnpm --dir ui run lint", 2, "", "Lint"},
		{"LAZYCUE_INTEGRATION=1 go test ./test", 2, "", "LazyCUE"},
	} {
		h := graphHistory{evidence: []graphEvidence{{Chat: "chat", Dir: "/repo", OID: "tip", Sequence: tc.seq, ToolUseID: tc.tool}}}
		h.recordRun(generated.Message{SequenceID: 1, CreatedAt: time.Unix(11, 0)}, "call", "/repo", tc.command, "ok  example/pkg 0.1s", true)
		rows := []graphDrawn{{OID: "tip"}}
		data := chatGraph{Graphs: []graphDrawing{{Commits: rows}}}
		h.attachRuns("chat", &data)
		linked := rows[0].Checks
		if len(linked)+len(data.Checks) != 1 || (len(linked) == 0) != (tc.linked == "") ||
			len(linked) == 1 && (!linked[0].Passed || linked[0].Name != tc.linked) {
			t.Errorf("%s: linked %v, unlinked %v", tc.command, linked, data.Checks)
		}
	}
}

func TestChatGraphDistinctChecks(t *testing.T) {
	var h graphHistory
	row := generated.Message{SequenceID: 1, MessageID: "results"}
	h.recordRun(row, "server", "/a", "go test ./server", "FAIL", false)
	h.recordRun(row, "other", "/b", "go test ./db", "FAIL", false)
	h.recordRun(row, "db", "/a", "go test ./db", "ok  example/db 0.1s", true)
	h.recordRun(row, "pass", "/a", "pnpm run type-check", "$ tsc --noEmit", true)
	h.recordRun(row, "fail", "/a", "pnpm run type-check", "$ tsc --noEmit", false)
	h.recordRun(row, "pipe", "/a", "pnpm run type-check | tail", "$ tsc --noEmit\nerror TS1234: broken", true)
	h.recordRun(row, "masked", "/a", "go test ./... || true", "ok  example/pkg 0.1s", true)
	h.recordRun(row, "lint", "/a", "pnpm run lint", "errors", false)
	var data chatGraph
	h.attachRuns("chat", &data)
	checks := data.LatestChecks
	if len(checks) != 5 || checks[0].Name != "Lint" || checks[0].Passed || checks[1].Passed ||
		!checks[2].Passed || checks[3].Passed || checks[4].Passed {
		t.Fatalf("incorrect retry or failure: %+v", checks)
	}
}

func TestChatGraphBuildRetries(t *testing.T) {
	h := graphHistory{evidence: []graphEvidence{{Chat: "chat", Sequence: 2, OID: "tip"}}}
	for _, dir := range []string{"/a", "/b", "/a"} {
		h.recordRun(generated.Message{SequenceID: 1}, "build", dir, "make build; echo $PWD", "UI built in 1s\ngo build -o bin/shelley ./cmd/shelley", true)
	}
	h.recordRun(generated.Message{SequenceID: 1}, "build", "/a", "cd /c && make build", "", true)
	var data chatGraph
	h.attachRuns("chat", &data)
	if len(data.Checks) != 3 {
		t.Fatalf("expected one build per checkout: %v", data.Checks)
	}
	h.evidence = nil
	h.recordRun(generated.Message{SequenceID: 2}, "fail", "/a", "make build", "", false)
	h.recordRun(generated.Message{SequenceID: 3}, "retry", "/a", "make build", "", true)
	h.attachRuns("chat", &data)
	rows := data.LatestChecks
	if len(rows) != 6 || rows[0].ToolUseID != "retry" || rows[0].Earlier || rows[1].Earlier || rows[2].Earlier || !rows[3].Earlier || rows[4].Earlier || !rows[5].Earlier {
		t.Fatalf("expected latest builds per checkout and failures, with all links retained: %v", rows)
	}
}

func TestChatGraphInvestigationSources(t *testing.T) {
	var sources graphSources
	sources.add(generated.Message{Type: "user", MessageID: "question"}, llm.UserStringMessage("why did it stall?<view_context path='private'/>"))
	sources.add(generated.Message{Type: "agent", MessageID: "first"}, llm.Message{Content: llm.TextContent("Repeated syntax checks.")})
	sources.add(generated.Message{Type: "agent", MessageID: "last"}, llm.Message{Content: llm.TextContent("Checks now pass.")})
	sources.add(generated.Message{Type: "user", MessageID: "command"}, llm.UserStringMessage("/help"))
	sources.add(generated.Message{Type: "agent", MessageID: "help"}, llm.Message{Content: llm.TextContent("Command list.")})
	turns := sources.selectTurns(true)
	if len(turns) != 2 || turns[0].Text != "why did it stall?" || turns[1].AnswerID != "last" {
		t.Fatalf("turns = %+v", turns)
	}
	g := new(chatGraph)
	in := g.graphInput(turns)
	g.applyPicks(in, graphPicks{Findings: []int{2, 1, 99}})
	if len(g.Investigation) != 1 || g.Investigation[0].ID != "first" {
		t.Fatalf("investigation = %+v", g.Investigation)
	}
	sources.add(generated.Message{Type: "user", MessageID: "choice"}, llm.UserStringMessage("1"))
	sources.add(generated.Message{Type: "agent", MessageID: "measured"}, llm.Message{Content: llm.TextContent("Stalls fell from 8 to 0.")})
	if final := sources.selectTurns(false); len(final) != 2 || final[0].AnswerID != "last" || final[1].AnswerID != "measured" {
		t.Fatalf("commit sources = %+v", final)
	}
}
