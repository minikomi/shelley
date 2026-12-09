package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"shelley.exe.dev/claudetool"
	"shelley.exe.dev/db/generated"
	"shelley.exe.dev/llm"
)

func newExecutableProfileEnv(t *testing.T) *profileEnv {
	t.Helper()
	e := newProfileEnv(t)
	e.srv.executableToolPath = func(string) error { return nil }
	e.srv.executableToolsAdmin = func(*http.Request) bool { return true }
	return e
}

func TestExecutableHelpPreview(t *testing.T) {
	e := newExecutableProfileEnv(t)
	path := filepath.Join(t.TempDir(), "preview_tool")
	script := `#!/bin/sh
[ "$#" -eq 1 ] && [ "$1" = --help ] || exit 2
printf '%s' 'Usage: preview_tool [options]'
`
	if err := os.WriteFile(path, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"path": path, "hint": "Preview hint"})
	response := e.want(200, "POST", "/api/executable-tools/help", string(body))
	var preview struct {
		claudetool.ExecutableTool
		Receipt string `json:"receipt"`
	}
	if err := json.Unmarshal([]byte(response), &preview); err != nil || preview.Name != "preview_tool" || preview.Help != "Usage: preview_tool [options]" || preview.Hint != "Preview hint" || preview.Path != path {
		t.Fatalf("unexpected response %q: %v", response, err)
	}
	if got := e.executableRegistry(); len(got.Tools) != 0 {
		t.Fatalf("preview wrote registry: %+v", got)
	}
	e.want(400, "POST", "/api/executable-tools/help", `{"path":"relative"}`)
	e.want(400, "POST", "/api/executable-tools/help", `{"path":"/bin/cat","args":[]}`)
	e.want(400, "PUT", "/api/executable-tools", `[{"name":"preview_tool","help":"Usage: preview_tool","path":"/bin/cat"}]`)
	e.want(400, "PUT", "/api/executable-tools", `{"keep":[],"receipts":["forged"]}`)
	revision := e.executableRegistry().Revision
	e.want(400, "PUT", "/api/executable-tools", fmt.Sprintf(`{"base_revision":%q,"keep":[],"receipts":["forged"]}`, revision))
	e.saveExecutableReceipts(nil, []string{preview.Receipt})
	e.want(200, "POST", "/api/executable-tools/help", string(body))
	e.want(400, "PUT", "/api/executable-tools", fmt.Sprintf(`{"base_revision":%q,"receipts":[%q]}`, e.executableRegistry().Revision, preview.Receipt))
	e.saveExecutableReceipts([]string{"preview_tool"}, nil)
	e.want(400, "PUT", "/api/executable-tools", fmt.Sprintf(`{"base_revision":%q,"keep":["missing"],"receipts":[]}`, e.executableRegistry().Revision))
}

func (e *profileEnv) executableRegistry() (result struct {
	Tools    []claudetool.ExecutableTool `json:"tools"`
	Revision string                      `json:"revision"`
}) {
	e.t.Helper()
	if err := json.Unmarshal([]byte(e.want(200, "GET", "/api/executable-tools", "")), &result); err != nil {
		e.t.Fatal(err)
	}
	return
}

func (e *profileEnv) executableReceipt(name string) string {
	e.t.Helper()
	path := filepath.Join(e.t.TempDir(), name)
	script := `#!/bin/sh
if [ "$1" = --help ]; then printf '%s' 'Usage: tool [args]'; else printf '%s\n' "$@"; cat; fi
`
	if err := os.WriteFile(path, []byte(script), 0755); err != nil {
		e.t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"path": path})
	var result struct {
		Receipt string `json:"receipt"`
	}
	if err := json.Unmarshal([]byte(e.want(200, "POST", "/api/executable-tools/help", string(body))), &result); err != nil {
		e.t.Fatal(err)
	}
	return result.Receipt
}

func (e *profileEnv) saveExecutableReceipts(keep, receipts []string) {
	e.t.Helper()
	body, _ := json.Marshal(map[string]any{"base_revision": e.executableRegistry().Revision, "keep": keep, "receipts": receipts})
	e.want(200, "PUT", "/api/executable-tools", string(body))
}

// wantGrant supplies the snapshots required by a grant mutation.
func (e *profileEnv) wantGrant(status int, method, path, body, base string) string {
	e.t.Helper()
	var request map[string]any
	if err := json.Unmarshal([]byte(body), &request); err != nil {
		e.t.Fatal(err)
	}
	request["executable_registry_revision"] = e.executableRegistry().Revision
	if method == "PUT" {
		var grants []string
		if err := json.Unmarshal([]byte(base), &grants); err != nil {
			e.t.Fatal(err)
		}
		request["base_executable_tools"] = grants
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		e.t.Fatal(err)
	}
	return e.want(status, method, path, string(encoded))
}

func TestExecutableRegistryRejectsStaleSave(t *testing.T) {
	e := newExecutableProfileEnv(t)
	stale := e.executableRegistry().Revision
	receipt := e.executableReceipt("new_tool")
	e.saveExecutableReceipts(nil, []string{receipt})
	e.wantGrant(201, "POST", "/api/profiles", `{"name":"Reader","enabled_executable_tools":["new_tool"]}`, "")
	e.want(409, "PUT", "/api/executable-tools", fmt.Sprintf(`{"base_revision":%q,"keep":[],"receipts":[]}`, stale))
	registry := e.executableRegistry()
	if len(registry.Tools) != 1 || registry.Tools[0].Name != "new_tool" || len(e.profiles()["Reader"].EnabledExecutableTools) != 1 {
		t.Fatalf("stale save changed registry or grants: %+v", registry)
	}
}

func assertExecutableResult(t *testing.T, rows []generated.Message, expected string, failed bool) {
	t.Helper()
	for _, row := range rows {
		if row.LlmData == nil {
			continue
		}
		var msg llm.Message
		if err := json.Unmarshal([]byte(*row.LlmData), &msg); err != nil {
			t.Fatal(err)
		}
		for _, c := range msg.Content {
			if c.Type == llm.ContentTypeToolResult && c.ToolUseID == "exec-call" {
				if c.ToolError != failed || len(c.ToolResult) != 1 || c.ToolResult[0].Text != expected {
					t.Fatalf("unexpected executable result: %+v", c)
				}
				return
			}
		}
	}
	t.Fatal("no executable result")
}

type executableCallService struct{ llm.Service }

func (s executableCallService) Do(ctx context.Context, req *llm.Request) (*llm.Response, error) {
	if len(req.Messages) > 0 {
		last := req.Messages[len(req.Messages)-1]
		if last.Role == llm.MessageRoleUser && strings.Contains(lastRequestUserText(req), "invoke executable") {
			for _, c := range last.Content {
				if c.Type == llm.ContentTypeText {
					return &llm.Response{Role: llm.MessageRoleAssistant, StopReason: llm.StopReasonToolUse, Content: []llm.Content{{Type: llm.ContentTypeToolUse, ID: "exec-call", ToolName: "read_logs", ToolInput: json.RawMessage(`{"args":["two words","--option"],"stdin":"hello"}`)}}}, nil
				}
			}
		}
	}
	return s.Service.Do(ctx, req)
}

func TestProfileExecutableToolsLifecycle(t *testing.T) {
	e := newExecutableProfileEnv(t)
	e.srv.llmManager.(*twoModelLLMManager).use(executableCallService{e.ps})
	tool := `[{"name":"read_logs","help":"Usage: read_logs","path":"/bin/cat"}]`
	receipt := e.executableReceipt("read_logs")
	e.saveExecutableReceipts(nil, []string{receipt})
	e.wantGrant(201, "POST", "/api/profiles", `{"name":"RolloutReader","tools_default_off":true,"enabled_executable_tools":["read_logs"]}`, "")
	e.wantGrant(400, "POST", "/api/profiles", `{"name":"Bad","enabled_executable_tools":["missing"]}`, "")
	if len(e.profiles()["RolloutReader"].EnabledExecutableTools) != 1 {
		t.Fatal("profile did not persist tools")
	}
	e.want(200, "PUT", "/api/profiles/RolloutReader", `{"tools_default_off":true}`)
	if len(e.profiles()["RolloutReader"].EnabledExecutableTools) != 1 {
		t.Fatal("omitted tools were erased")
	}
	start := fmt.Sprintf(`{"message":"invoke executable","cwd":%q,"conversation_options":{"profile":"RolloutReader"}}`, t.TempDir())
	var started struct {
		ConversationID string `json:"conversation_id"`
	}
	if err := json.Unmarshal([]byte(e.want(201, "POST", "/api/conversations/new", start)), &started); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(started.ConversationID, 0)
	if req := e.lastTurnRequest(); !hasTool(req, "read_logs") || hasTool(req, "bash") {
		t.Fatal("started profile tools incorrect")
	}
	assertExecutableResult(t, listMessages(t, e.database, started.ConversationID), "two words\n--option\nhello", false)
	var created struct {
		ConversationID string `json:"conversation_id"`
	}
	body := fmt.Sprintf(`{"message":"hello","cwd":%q}`, t.TempDir())
	if err := json.Unmarshal([]byte(e.want(201, "POST", "/api/conversations/new", body)), &created); err != nil {
		t.Fatal(err)
	}
	id := created.ConversationID
	e.waitTurn(id, 0)
	chat := func(message string, expected string, failed bool) {
		t.Helper()
		before := len(listMessages(t, e.database, id))
		e.want(202, "POST", "/api/conversation/"+id+"/chat", fmt.Sprintf(`{"message":%q}`, message))
		e.waitTurn(id, before)
		if expected == "" {
			return
		}
		assertExecutableResult(t, listMessages(t, e.database, id)[before:], expected, failed)
	}
	chat("+RolloutReader invoke executable", "two words\n--option\nhello", false)
	req := e.lastTurnRequest()
	if !hasTool(req, "read_logs") || hasTool(req, "bash") {
		t.Fatal("temporary profile tools incorrect")
	}
	chat("invoke executable", "Tool 'read_logs' not found", true)
	e.want(200, "POST", "/api/conversation/"+id+"/settings", `{"profile":"RolloutReader"}`)
	chat("invoke executable", "two words\n--option\nhello", false)
	e.want(200, "POST", "/api/conversation/"+id+"/settings", `{"profile":"Default"}`)
	chat("invoke executable", "Tool 'read_logs' not found", true)
	e.want(200, "POST", "/api/conversation/"+id+"/settings", `{"profile":"RolloutReader"}`)
	chat("invoke executable", "two words\n--option\nhello", false)
	e.wantGrant(200, "PUT", "/api/profiles/RolloutReader", `{"tools_default_off":true,"enabled_executable_tools":[]}`, `["read_logs"]`)
	chat("invoke executable", "Tool 'read_logs' not found", true)
	e.want(400, "POST", "/api/conversation/"+id+"/settings", `{"executable_tools":`+tool+`}`)
	e.wantGrant(200, "PUT", "/api/profiles/RolloutReader", `{"tools_default_off":true,"enabled_executable_tools":["read_logs"]}`, `[]`)
	e.saveExecutableReceipts(nil, nil)
	if len(e.profiles()["RolloutReader"].EnabledExecutableTools) != 0 {
		t.Fatal("registry deletion did not revoke grants")
	}
	e.saveExecutableReceipts(nil, []string{receipt})
	if len(e.profiles()["RolloutReader"].EnabledExecutableTools) != 0 {
		t.Fatal("recreated tool revived grant")
	}
	chat("invoke executable", "Tool 'read_logs' not found", true)
}

func TestProfileExecutableToolsStayTopLevel(t *testing.T) {
	e := newExecutableProfileEnv(t)
	held := newHeldLLMService()
	e.srv.llmManager.(*twoModelLLMManager).use(held)
	t.Cleanup(func() { stopActiveConversationLoops(e.srv) })

	receipt := e.executableReceipt("read_logs")
	e.saveExecutableReceipts(nil, []string{receipt})
	e.wantGrant(201, "POST", "/api/profiles", `{"name":"Coordinator","tools_default_off":true,"tool_overrides":{"subagent":"on"},"enabled_executable_tools":["read_logs"]}`, "")
	e.wantGrant(201, "POST", "/api/profiles", `{"name":"RolloutReader","tools_default_off":true,"tool_overrides":{"read_code":"on"},"enabled_executable_tools":["read_logs"]}`, "")

	var created struct {
		ConversationID string `json:"conversation_id"`
	}
	body := fmt.Sprintf(`{"message":"echo: parent","cwd":%q,"conversation_options":{"profile":"Coordinator"}}`, t.TempDir())
	if err := json.Unmarshal([]byte(e.want(201, "POST", "/api/conversations/new", body)), &created); err != nil {
		t.Fatal(err)
	}
	parent, err := e.database.GetConversationByID(t.Context(), created.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	call := held.waitCall(t, "echo: parent")
	if !requestHasTool(call.request, "read_logs") {
		t.Fatal("parent lacks its executable grant")
	}
	tool := subagentToolOf(t, call.request)
	if slices.Contains(advertisedTools(t, tool, "RolloutReader"), "read_logs") {
		t.Fatal("named child advertised an executable grant")
	}
	for _, child := range []struct{ slug, profile string }{{"named", "RolloutReader"}, {"unnamed", ""}} {
		prompt := "inspect " + child.slug
		input, err := json.Marshal(map[string]string{"slug": child.slug, "profile": child.profile, "prompt": prompt})
		if err != nil {
			t.Fatal(err)
		}
		if out := tool.Run(t.Context(), input); out.Error != nil {
			t.Fatal(out.Error)
		}
		childCall := held.waitCall(t, parentMessage(parent, prompt))
		if requestHasTool(childCall.request, "read_logs") {
			t.Fatalf("%s child received an executable grant", child.slug)
		}
		childCall.Release()
	}
	call.Release()
}

func TestProfileExecutableStaleCall(t *testing.T) {
	e := newExecutableProfileEnv(t)
	receipt := e.executableReceipt("read_logs")
	e.saveExecutableReceipts(nil, []string{receipt})
	e.wantGrant(201, "POST", "/api/profiles", `{"name":"Reader","enabled_executable_tools":["read_logs"]}`, "")
	defs, err := e.srv.profileExecutableTools(t.Context(), "Reader")
	if err != nil {
		t.Fatal(err)
	}
	tools, err := claudetool.NewExecutableTools(defs, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.guardExecutableTools(tools, "Reader", defs)
	e.wantGrant(200, "PUT", "/api/profiles/Reader", `{"enabled_executable_tools":[]}`, `["read_logs"]`)
	if out := tools[0].Run(t.Context(), json.RawMessage(`{"args":[]}`)); out.Error == nil {
		t.Fatal("revoked tool ran")
	}
}

func TestExecutableRefreshRequiresSave(t *testing.T) {
	e := newExecutableProfileEnv(t)
	path := filepath.Join(t.TempDir(), "refresh_tool")
	write := func(help string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("#!/bin/sh\n[ \"$1\" = --help ] || exit 2\nprintf '%s' '"+help+"'\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write("before")
	body, _ := json.Marshal(map[string]string{"path": path, "hint": "kept"})
	var preview struct {
		claudetool.ExecutableTool
		Receipt string `json:"receipt"`
	}
	if err := json.Unmarshal([]byte(e.want(200, "POST", "/api/executable-tools/help", string(body))), &preview); err != nil {
		t.Fatal(err)
	}
	e.saveExecutableReceipts(nil, []string{preview.Receipt})
	e.wantGrant(201, "POST", "/api/profiles", `{"name":"RefreshProfile","enabled_executable_tools":["refresh_tool"]}`, "")
	approved, err := e.srv.profileExecutableTools(t.Context(), "RefreshProfile")
	if err != nil {
		t.Fatal(err)
	}
	tools, err := claudetool.NewExecutableTools(approved, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.guardExecutableTools(tools, "RefreshProfile", approved)
	write("after")
	defs, err := e.srv.executableTools(t.Context())
	if err != nil || defs[0].Help != "before" {
		t.Fatalf("approved tool changed: %+v %v", defs, err)
	}
	response := e.want(200, "POST", "/api/executable-tools/refresh", `{"name":"refresh_tool"}`)
	if err := json.Unmarshal([]byte(response), &preview); err != nil || preview.Help != "after" || preview.Hint != "kept" || preview.Receipt == "" {
		t.Fatalf("bad preview: %s %v", response, err)
	}
	defs, _ = e.srv.executableTools(t.Context())
	if defs[0].Help != "before" {
		t.Fatal("preview wrote registry")
	}
	stale := preview.Receipt
	e.saveExecutableReceipts(nil, []string{preview.Receipt})
	defs, _ = e.srv.executableTools(t.Context())
	if defs[0].Help != "after" || defs[0].Path != path {
		t.Fatalf("bad saved tool: %+v", defs)
	}
	if len(e.profiles()["RefreshProfile"].EnabledExecutableTools) != 1 {
		t.Fatal("refresh removed grant")
	}
	if out := tools[0].Run(t.Context(), json.RawMessage(`{"args":[]}`)); out.Error == nil || !strings.Contains(out.Error.Error(), "definition has changed") {
		t.Fatalf("stale tool call did not report definition change: %v", out.Error)
	}
	save, _ := json.Marshal(map[string]any{"base_revision": e.executableRegistry().Revision, "keep": []string{}, "receipts": []string{stale}})
	e.want(400, "PUT", "/api/executable-tools", string(save))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	e.want(400, "POST", "/api/executable-tools/refresh", `{"name":"refresh_tool"}`)
}

func TestProfileGrantPreconditions(t *testing.T) {
	e := newExecutableProfileEnv(t)
	receipt := e.executableReceipt("safe_tool")
	e.saveExecutableReceipts(nil, []string{receipt})
	revision := e.executableRegistry().Revision
	e.want(409, "POST", "/api/profiles", `{"name":"Missing","enabled_executable_tools":["safe_tool"]}`)
	e.want(400, "POST", "/api/profiles", fmt.Sprintf(`{"name":"Invalid","enabled_executable_tools":["missing"],"executable_registry_revision":%q}`, revision))
	e.want(201, "POST", "/api/profiles", `{"name":"Reader"}`)
	e.want(409, "PUT", "/api/profiles/Reader", `{"enabled_executable_tools":["safe_tool"]}`)
	e.want(409, "PUT", "/api/profiles/Reader", fmt.Sprintf(`{"enabled_executable_tools":["safe_tool"],"executable_registry_revision":%q}`, revision))
	e.want(409, "PUT", "/api/profiles/Reader", `{"enabled_executable_tools":[],"base_executable_tools":[]}`)
	e.want(400, "PUT", "/api/profiles/Reader", fmt.Sprintf(`{"enabled_executable_tools":["missing"],"base_executable_tools":[],"executable_registry_revision":%q}`, revision))
	e.wantGrant(200, "PUT", "/api/profiles/Reader", `{"enabled_executable_tools":["safe_tool"]}`, `[]`)
	e.want(409, "PUT", "/api/profiles/Reader", fmt.Sprintf(`{"enabled_executable_tools":[],"base_executable_tools":[],"executable_registry_revision":%q}`, revision))
	e.want(200, "PUT", "/api/profiles/Reader", `{"tools_default_off":true}`)
	if got := e.profiles()["Reader"].EnabledExecutableTools; !slices.Equal(got, []string{"safe_tool"}) {
		t.Fatalf("omitted grants changed: %v", got)
	}
}

func TestProfileRejectsStaleGrantAfterRegistryChanges(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(fmt.Sprintf("replace=%t", replace), func(t *testing.T) {
			e := newExecutableProfileEnv(t)
			receipt := e.executableReceipt("safe_tool")
			e.saveExecutableReceipts(nil, []string{receipt})
			e.wantGrant(201, "POST", "/api/profiles", `{"name":"Reader","enabled_executable_tools":["safe_tool"]}`, "")
			old := e.executableRegistry()
			e.saveExecutableReceipts(nil, nil)
			if replace {
				replacement := e.executableReceipt("safe_tool")
				e.saveExecutableReceipts(nil, []string{replacement})
				current := e.executableRegistry()
				if len(current.Tools) != 1 || current.Tools[0].Path == old.Tools[0].Path {
					t.Fatal("replacement path did not change")
				}
			}
			body := fmt.Sprintf(`{"enabled_executable_tools":["safe_tool"],"base_executable_tools":["safe_tool"],"executable_registry_revision":%q}`, old.Revision)
			e.want(409, "PUT", "/api/profiles/Reader", body)
			if got := e.profiles()["Reader"].EnabledExecutableTools; len(got) != 0 {
				t.Fatalf("stale edit restored grants: %v", got)
			}
		})
	}
}

func TestExecutableToolsDisabledAndUnauthorized(t *testing.T) {
	e := newProfileEnv(t)
	checkDenied := func() {
		t.Helper()
		var registry struct {
			Tools     []claudetool.ExecutableTool `json:"tools"`
			Revision  string                      `json:"revision"`
			CanManage bool                        `json:"can_manage"`
		}
		if err := json.Unmarshal([]byte(e.want(200, "GET", "/api/executable-tools", "")), &registry); err != nil {
			t.Fatal(err)
		}
		if registry.CanManage || len(registry.Tools) != 0 || registry.Revision != "" {
			t.Fatalf("registry exposed: %+v", registry)
		}
		e.want(403, "POST", "/api/executable-tools/help", `{"path":"/not/allowed"}`)
		e.want(403, "PUT", "/api/executable-tools", `{}`)
		e.want(403, "POST", "/api/profiles", `{"name":"Denied","enabled_executable_tools":["tool"],"executable_registry_revision":"x"}`)
		e.want(403, "PUT", "/api/profiles/Reader", `{"enabled_executable_tools":[],"base_executable_tools":[],"executable_registry_revision":"x"}`)
	}
	e.want(201, "POST", "/api/profiles", `{"name":"Reader"}`)
	checkDenied()
	e.srv.executableToolPath = func(string) error { return nil }
	e.srv.executableToolsAdmin = func(*http.Request) bool { return false }
	checkDenied()
	e.srv.executableToolsAdmin = func(*http.Request) bool { return true }
	e.srv.executableToolPath = func(string) error { return errors.New("path denied") }
	e.want(400, "POST", "/api/executable-tools/help", `{"path":"/not/allowed"}`)
}

func TestLegacyInvalidExecutableDoesNotBlockProfileTurns(t *testing.T) {
	e := newExecutableProfileEnv(t)
	receipt := e.executableReceipt("legacy_tool")
	e.saveExecutableReceipts(nil, []string{receipt})
	e.wantGrant(201, "POST", "/api/profiles", `{"name":"Reader","enabled_executable_tools":["legacy_tool"]}`, "")
	defs := e.executableRegistry().Tools
	defs[0].Help = ""
	raw, err := json.Marshal(defs)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.database.QueriesTx(t.Context(), func(q *generated.Queries) error {
		return q.SetSetting(t.Context(), generated.SetSettingParams{Key: executableRegistryKey, Value: string(raw)})
	}); err != nil {
		t.Fatal(err)
	}
	var registry struct {
		Unavailable map[string]string `json:"unavailable"`
	}
	if err := json.Unmarshal([]byte(e.want(200, "GET", "/api/executable-tools", "")), &registry); err != nil {
		t.Fatal(err)
	}
	if registry.Unavailable["legacy_tool"] == "" {
		t.Fatal("invalid legacy tool not marked unavailable")
	}
	var started struct {
		ConversationID string `json:"conversation_id"`
	}
	body := fmt.Sprintf(`{"message":"hello","cwd":%q,"conversation_options":{"profile":"Reader"}}`, t.TempDir())
	if err := json.Unmarshal([]byte(e.want(201, "POST", "/api/conversations/new", body)), &started); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(started.ConversationID, 0)
	if hasTool(e.lastTurnRequest(), "legacy_tool") {
		t.Fatal("invalid legacy tool exposed to model")
	}
	before := len(listMessages(t, e.database, started.ConversationID))
	e.want(202, "POST", "/api/conversation/"+started.ConversationID+"/chat", `{"message":"hello again"}`)
	e.waitTurn(started.ConversationID, before)
	if hasTool(e.lastTurnRequest(), "legacy_tool") {
		t.Fatal("invalid legacy tool exposed on later turn")
	}
}
