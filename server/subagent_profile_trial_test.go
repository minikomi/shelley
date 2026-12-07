package server

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"shelley.exe.dev/claudetool"
	"shelley.exe.dev/db"
	"shelley.exe.dev/llm"
)

// Exercise the actual advertised tool and inspect the child's first request,
// not just the stored settings. Profile tool restrictions must never replace
// those of the parent turn that delegated the work.
func TestSubagentProfileSnapshotAndPermissions(t *testing.T) {
	for _, tc := range []struct {
		name       string
		restricted bool
		explicit   bool
		limited    bool
		noProfile  bool
		ungranted  bool
		denied     bool
		defaultOff bool
	}{
		{name: "ordinary"},
		{name: "restricted profile turn", restricted: true},
		{name: "explicit overrides", explicit: true},
		{name: "restricted child profile", limited: true},
		{name: "ordinary delegation without profile", noProfile: true},
		{name: "parent lacks grant", ungranted: true},
		{name: "parent explicitly denies tool", denied: true},
		{name: "parent default off retains executable grant", defaultOff: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newProfileEnv(t)
			e.srv.toolSetConfig.BuildAvailableModels = func(string) []claudetool.AvailableModel {
				return []claudetool.AvailableModel{{Name: "model-a", ID: "model-a"}, {Name: "model-b", ID: "model-b"}}
			}
			held := newHeldLLMService()
			e.srv.llmManager.(*twoModelLLMManager).use(held)
			t.Cleanup(func() { stopActiveConversationLoops(e.srv) })
			profile := "Audit"
			instructions := "AUDIT SNAPSHOT MARKER"
			template := instructions + " cwd={{.WorkingDirectory}}"
			useWhen := "inspect changes carefully"
			if tc.limited {
				profile = "ExperimentReviewer"
				instructions = "Read the supplied report. State what was observed, what conclusion that supports, and the most important unanswered question. Tie each conclusion to a specific observation."
				template = instructions + " cwd={{.WorkingDirectory}}"
				useWhen = "An experiment has finished and you need to decide what its results establish or what to test next."
			}
			profileBody := map[string]any{"name": profile, "use_when": useWhen, "system_prompt": template}
			privateReceipt := e.executableReceipt("private_reader", `{"type":"object"}`)
			parentReceipt := e.executableReceipt("parent_reader", `{"type":"object"}`)
			e.saveExecutableReceipts(nil, []string{privateReceipt, parentReceipt})
			profileBody["enabled_executable_tools"] = []string{"private_reader"}
			if tc.limited {
				profileBody["tools_default_off"] = true
				profileBody["tool_overrides"] = map[string]string{"compact_in_place": "off"}
			} else {
				profileBody["model"], profileBody["thinking_level"] = "model-b", "high"
			}
			profileJSON, _ := json.Marshal(profileBody)
			e.want(201, "POST", "/api/profiles", string(profileJSON))
			e.want(201, "POST", "/api/profiles", `{"name":"Restricted","use_when":"restrict tools","tools_default_off":true,"enabled_executable_tools":["private_reader"],"tool_overrides":{"subagent":"on","private_reader":"off"}}`)
			parentSettings := `{"enabled_executable_tools":["parent_reader","private_reader"]}`
			if tc.ungranted {
				parentSettings = `{"enabled_executable_tools":["parent_reader"]}`
			} else if tc.denied {
				parentSettings = `{"enabled_executable_tools":["parent_reader","private_reader"],"tool_overrides":{"private_reader":"off"}}`
			} else if tc.defaultOff {
				parentSettings = `{"enabled_executable_tools":["parent_reader","private_reader"],"tools_default_off":true,"tool_overrides":{"subagent":"on"}}`
			}
			e.want(200, "PUT", "/api/profiles/Default", parentSettings)
			message := "echo: parent turn"
			if tc.restricted {
				message = "+Restricted echo: parent turn"
			}
			body, _ := json.Marshal(map[string]string{"message": message, "cwd": t.TempDir()})
			var created struct {
				ConversationID string `json:"conversation_id"`
			}
			if err := json.Unmarshal([]byte(e.want(201, "POST", "/api/conversations/new", string(body))), &created); err != nil {
				t.Fatal(err)
			}
			parent, err := e.database.GetConversationByID(t.Context(), created.ConversationID)
			if err != nil {
				t.Fatal(err)
			}
			parentCall := held.waitCall(t, message)
			var tool *llm.Tool
			for _, candidate := range parentCall.request.Tools {
				if candidate.Name == "subagent" {
					tool = candidate
				}
			}
			if tool == nil {
				t.Fatal("parent turn lacks subagent tool")
			}
			if !strings.Contains(tool.Description, profile) || !strings.Contains(tool.Description, useWhen) || !strings.Contains(string(tool.InputSchema), `"profile"`) {
				t.Fatalf("profile not advertised: %s %s", tool.Description, tool.InputSchema)
			}
			if out := tool.Run(t.Context(), json.RawMessage(`{"slug":"invalid","prompt":"work","profile":"missing"}`)); out.Error == nil {
				t.Fatal("unknown profile accepted")
			}
			if children, err := e.database.GetSubagents(t.Context(), parent.ConversationID); err != nil || len(children) != 0 {
				t.Fatalf("invalid profile created a child: %+v, %v", children, err)
			}
			reportText := "audit completed"
			if tc.limited {
				reportText = "The Node bridge could spawn a native child but could not read a synthetic host-only file."
			}
			prompt := "message_parent_final: " + reportText
			params := map[string]string{"slug": "review", "prompt": prompt}
			if !tc.noProfile {
				params["profile"] = profile
			}
			if tc.explicit {
				params["model"], params["reasoning"] = "model-a", "low"
			}
			input, _ := json.Marshal(params)
			if out := tool.Run(t.Context(), input); out.Error != nil {
				t.Fatalf("delegate: %v", out.Error)
			}
			children, err := e.database.GetSubagents(t.Context(), parent.ConversationID)
			if err != nil || len(children) != 1 {
				t.Fatalf("children=%+v err=%v", children, err)
			}
			child := children[0]
			call := held.waitCall(t, parentMessage(parent, prompt))
			wantPrivate := !tc.noProfile && !tc.restricted && !tc.ungranted && !tc.denied
			if got := requestHasTool(call.request, "private_reader"); got != wantPrivate {
				t.Fatalf("child private_reader=%v, want %v", got, wantPrivate)
			}
			if requestHasTool(call.request, "parent_reader") {
				t.Fatal("child inherited parent's executable tool")
			}
			if (!tc.noProfile && !strings.Contains(systemText(call.request), instructions)) || !strings.Contains(systemText(call.request), "message_parent") || !requestHasTool(call.request, "message_parent") {
				t.Fatalf("child lost profile or reporting: %s", systemText(call.request))
			}
			if !tc.noProfile && (strings.Contains(systemText(call.request), "{{.WorkingDirectory}}") || !strings.Contains(systemText(call.request), "cwd="+*parent.Cwd)) {
				t.Fatalf("child profile template not rendered: %s", systemText(call.request))
			}
			if !messagesMention(call.request.Messages, reportText) {
				t.Fatal("child first request lacks supplied evidence")
			}
			if got, want := requestHasTool(call.request, "bash"), !tc.restricted && !tc.limited && !tc.defaultOff; got != want {
				t.Fatalf("child bash=%v, want %v", got, want)
			}
			if tc.limited && len(call.request.Tools) != 2 {
				t.Fatalf("restricted child tools = %v, want message_parent and private_reader", call.request.Tools)
			}
			var privateTool *llm.Tool
			for _, candidate := range call.request.Tools {
				if candidate.Name == "private_reader" {
					privateTool = candidate
				}
			}
			if privateTool != nil {
				if out := privateTool.Run(t.Context(), json.RawMessage(`{}`)); out.Error != nil {
					t.Fatalf("granted child tool failed: %v", out.Error)
				}
				e.want(200, "PUT", "/api/profiles/"+profile, `{"enabled_executable_tools":[]}`)
				if out := privateTool.Run(t.Context(), json.RawMessage(`{}`)); out.Error == nil {
					t.Fatal("revoked child tool ran")
				}
			}
			wantModel, wantThinking := "model-b", llm.ThinkingLevelHigh
			if tc.limited || tc.noProfile {
				wantModel, wantThinking = "model-a", llm.ThinkingLevelDefault
			} else if tc.explicit {
				wantModel, wantThinking = "model-a", llm.ThinkingLevelLow
			}
			if call.request.ThinkingLevel != wantThinking {
				t.Fatalf("thinking=%v", call.request.ThinkingLevel)
			}
			conv, err := e.database.GetConversationByID(t.Context(), child.ConversationID)
			if err != nil {
				t.Fatal(err)
			}
			if derefString(conv.Model) != wantModel || (!tc.noProfile && !strings.Contains(conv.ConversationOptions, `"subagent_profile":"`+profile+`"`)) || (tc.noProfile && strings.Contains(conv.ConversationOptions, `"subagent_profile"`)) {
				t.Fatalf("child settings: %+v", conv)
			}
			if db.ParseConversationOptions(conv.ConversationOptions).Kind != "" {
				t.Fatalf("profile changed child kind: %s", conv.ConversationOptions)
			}
			e.want(200, "PUT", "/api/profiles/"+profile, `{"model":"model-a","thinking_level":"low","use_when":"changed","system_prompt":"EDITED MARKER"}`)
			call.Release()
			manager, err := e.srv.getOrCreateConversationManager(t.Context(), child.ConversationID, "")
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-manager.idle():
			case <-time.After(5 * time.Second):
				t.Fatal("child did not finish")
			}
			parentCall.Release()
			report := held.waitCall(t, subagentMessage(&child, reportText))
			releaseAndWaitIdle(t, e.srv, parent.ConversationID, report)
			count := 0
			for _, m := range listMessages(t, e.database, parent.ConversationID) {
				if m.Type == string(db.MessageTypeUser) && m.LlmData != nil && strings.Contains(*m.LlmData, reportText) {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("reports=%d, want 1", count)
			}
			if tc.noProfile {
				return
			}
			if tc.name == "ordinary" {
				e.want(200, "PUT", "/api/profiles/"+profile, `{"enabled_executable_tools":["private_reader"]}`)
				defs, err := e.srv.profileExecutableTools(t.Context(), profile)
				if err != nil || len(defs) != 1 {
					t.Fatalf("profile tools: %v %v", defs, err)
				}
				script := "#!/bin/sh\nif [ \"$1\" = --describe ]; then printf '%s' '{\"name\":\"private_reader\",\"description\":\"refreshed\",\"input_schema\":{\"type\":\"object\"}}'; else cat; fi\n"
				if err := os.WriteFile(defs[0].Path, []byte(script), 0755); err != nil {
					t.Fatal(err)
				}
				var preview struct {
					Receipt string `json:"receipt"`
				}
				if err := json.Unmarshal([]byte(e.want(200, "POST", "/api/executable-tools/refresh", `{"name":"private_reader"}`)), &preview); err != nil {
					t.Fatal(err)
				}
				e.saveExecutableReceipts([]string{"parent_reader"}, []string{preview.Receipt})
				input, _ = json.Marshal(map[string]string{"slug": "review", "prompt": "message_parent_final: refreshed"})
				if out := tool.Run(t.Context(), input); out.Error != nil {
					t.Fatalf("resume after refresh: %v", out.Error)
				}
				refreshed := held.waitCall(t, parentMessage(parent, "message_parent_final: refreshed"))
				var found bool
				for _, candidate := range refreshed.request.Tools {
					if candidate.Name == "private_reader" {
						found = candidate.Description == "refreshed"
						if out := candidate.Run(t.Context(), json.RawMessage(`{}`)); out.Error != nil {
							t.Fatalf("refreshed tool failed: %v", out.Error)
						}
					}
				}
				if !found {
					t.Fatal("child did not rebuild refreshed tool")
				}
				refreshed.Release()
				releaseAndWaitIdle(t, e.srv, parent.ConversationID, held.waitCall(t, subagentMessage(&child, "refreshed")))
			}
			// A loop rebuild must not expand the delegation-time executable cap,
			// even if the profile has gained another grant in the meantime.
			e.want(200, "PUT", "/api/profiles/"+profile, `{"enabled_executable_tools":["private_reader","parent_reader"]}`)
			if err := manager.resetLoopAfter(true, func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			input, _ = json.Marshal(map[string]string{"slug": "review", "prompt": "message_parent_final: rebuilt"})
			if out := tool.Run(t.Context(), input); out.Error != nil {
				t.Fatalf("resume after rebuild: %v", out.Error)
			}
			rebuilt := held.waitCall(t, parentMessage(parent, "message_parent_final: rebuilt"))
			if got := requestHasTool(rebuilt.request, "private_reader"); got != wantPrivate {
				t.Fatalf("rebuilt child private_reader=%v, want %v", got, wantPrivate)
			}
			if requestHasTool(rebuilt.request, "parent_reader") {
				t.Fatal("profile edit widened child executable cap")
			}
			rebuilt.Release()
			releaseAndWaitIdle(t, e.srv, parent.ConversationID, held.waitCall(t, subagentMessage(&child, "rebuilt")))
			e.want(204, "DELETE", "/api/profiles/"+profile, "")
			switched, _ := json.Marshal(map[string]string{"slug": "review", "prompt": "switch", "profile": "Restricted"})
			if out := tool.Run(t.Context(), switched); out.Error == nil || !strings.Contains(out.Error.Error(), "profile") {
				t.Fatalf("existing child profile switch: %v", out.Error)
			}
			resume := "message_parent_final: resumed"
			input, _ = json.Marshal(map[string]string{"slug": "review", "prompt": resume})
			if out := tool.Run(t.Context(), input); out.Error != nil {
				t.Fatalf("resume: %v", out.Error)
			}
			resumed := held.waitCall(t, parentMessage(parent, resume))
			if !strings.Contains(systemText(resumed.request), instructions) || resumed.request.ThinkingLevel != wantThinking {
				t.Fatalf("snapshot lost after delete: %s", systemText(resumed.request))
			}
			resumed.Release()
			releaseAndWaitIdle(t, e.srv, parent.ConversationID, held.waitCall(t, subagentMessage(&child, "resumed")))
		})
	}
}
