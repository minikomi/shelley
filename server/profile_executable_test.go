package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shelley.exe.dev/claudetool"
	"shelley.exe.dev/db/generated"
	"shelley.exe.dev/llm"
)

func TestDescribeExecutablePreview(t *testing.T) {
	e := newProfileEnv(t)
	path := filepath.Join(t.TempDir(), "tool")
	script := `#!/bin/sh
printf '%s' '{"name":"preview_tool","description":"Preview","input_schema":{"type":"object"}}'
`
	if err := os.WriteFile(path, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"path": path})
	response := e.want(200, "POST", "/api/executable-tools/describe", string(body))
	var descriptor struct {
		claudetool.ExecutableDescriptor
		Receipt string `json:"receipt"`
	}
	if err := json.Unmarshal([]byte(response), &descriptor); err != nil || descriptor.Name != "preview_tool" {
		t.Fatalf("unexpected response %q: %v", response, err)
	}
	if got := e.executableRegistry(); len(got.Tools) != 0 {
		t.Fatalf("preview wrote registry: %+v", got)
	}
	e.want(400, "POST", "/api/executable-tools/describe", `{"path":"relative"}`)
	e.want(400, "POST", "/api/executable-tools/describe", `{"path":"/bin/cat","args":[]}`)
	e.want(400, "PUT", "/api/executable-tools", `[{"name":"preview_tool","description":"Existing","input_schema":{"type":"object"},"path":"/bin/cat"}]`)
	e.want(400, "PUT", "/api/executable-tools", `{"keep":[],"receipts":["forged"]}`)
	revision := e.executableRegistry().Revision
	e.want(400, "PUT", "/api/executable-tools", fmt.Sprintf(`{"base_revision":%q,"keep":[],"receipts":["forged"]}`, revision))
	e.saveExecutableReceipts(nil, []string{descriptor.Receipt})
	e.want(400, "POST", "/api/executable-tools/describe", string(body))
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

func (e *profileEnv) executableReceipt(name, schema string) string {
	e.t.Helper()
	path := filepath.Join(e.t.TempDir(), "tool")
	descriptor, _ := json.Marshal(map[string]any{"name": name, "description": "read", "input_schema": json.RawMessage(schema)})
	script := "#!/bin/sh\nif [ \"$1\" = --describe ]; then printf '%s' '" + string(descriptor) + "'; else cat; fi\n"
	if err := os.WriteFile(path, []byte(script), 0755); err != nil {
		e.t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"path": path})
	var result struct {
		Receipt string `json:"receipt"`
	}
	if err := json.Unmarshal([]byte(e.want(200, "POST", "/api/executable-tools/describe", string(body))), &result); err != nil {
		e.t.Fatal(err)
	}
	return result.Receipt
}

func (e *profileEnv) saveExecutableReceipts(keep, receipts []string) {
	e.t.Helper()
	body, _ := json.Marshal(map[string]any{"base_revision": e.executableRegistry().Revision, "keep": keep, "receipts": receipts})
	e.want(200, "PUT", "/api/executable-tools", string(body))
}

func TestExecutableRegistryRejectsStaleSave(t *testing.T) {
	e := newProfileEnv(t)
	stale := e.executableRegistry().Revision
	receipt := e.executableReceipt("new_tool", `{"type":"object"}`)
	e.saveExecutableReceipts(nil, []string{receipt})
	e.want(201, "POST", "/api/profiles", `{"name":"Reader","enabled_executable_tools":["new_tool"]}`)
	e.want(409, "PUT", "/api/executable-tools", fmt.Sprintf(`{"base_revision":%q,"keep":[],"receipts":[]}`, stale))
	registry := e.executableRegistry()
	if len(registry.Tools) != 1 || registry.Tools[0].Name != "new_tool" || len(e.profiles()["Reader"].EnabledExecutableTools) != 1 {
		t.Fatalf("stale save changed registry or grants: %+v", registry)
	}
}

func TestExecutableLegacyArgumentsFailClosed(t *testing.T) {
	e := newProfileEnv(t)
	legacy := `[{"name":"legacy","description":"read","input_schema":{"type":"object"},"path":"/bin/cat","args":["--restricted"]}]`
	if err := e.database.QueriesTx(t.Context(), func(q *generated.Queries) error {
		return q.SetSetting(t.Context(), generated.SetSettingParams{Key: executableRegistryKey, Value: legacy})
	}); err != nil {
		t.Fatal(err)
	}
	e.saveExecutableReceipts([]string{"legacy"}, nil)
	defs, err := e.srv.executableTools(t.Context())
	if err != nil || len(defs) != 1 || len(defs[0].Args) != 1 {
		t.Fatalf("legacy definition changed: %+v, %v", defs, err)
	}
	if _, err := claudetool.NewExecutableTools(defs, nil); err == nil {
		t.Fatal("legacy arguments were silently dropped")
	}
	e.saveExecutableReceipts(nil, nil)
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
					return &llm.Response{Role: llm.MessageRoleAssistant, StopReason: llm.StopReasonToolUse, Content: []llm.Content{{Type: llm.ContentTypeToolUse, ID: "exec-call", ToolName: "read_logs", ToolInput: json.RawMessage(`{"query":"hello"}`)}}}, nil
				}
			}
		}
	}
	return s.Service.Do(ctx, req)
}

func TestProfileExecutableToolsLifecycle(t *testing.T) {
	e := newProfileEnv(t)
	e.srv.llmManager.(*twoModelLLMManager).use(executableCallService{e.ps})
	tool := `[{"name":"read_logs","description":"read","input_schema":{"type":"object","properties":{"query":{"type":"string"}}},"path":"/bin/cat","args":[]}]`
	receipt := e.executableReceipt("read_logs", `{"type":"object","properties":{"query":{"type":"string"}}}`)
	e.saveExecutableReceipts(nil, []string{receipt})
	e.want(201, "POST", "/api/profiles", `{"name":"RolloutReader","tools_default_off":true,"enabled_executable_tools":["read_logs"]}`)
	e.want(400, "POST", "/api/profiles", `{"name":"Bad","enabled_executable_tools":["missing"]}`)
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
	assertExecutableResult(t, listMessages(t, e.database, started.ConversationID), `{"query":"hello"}`, false)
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
	chat("+RolloutReader invoke executable", `{"query":"hello"}`, false)
	req := e.lastTurnRequest()
	if !hasTool(req, "read_logs") || hasTool(req, "bash") {
		t.Fatal("temporary profile tools incorrect")
	}
	chat("invoke executable", "Tool 'read_logs' not found", true)
	e.want(200, "POST", "/api/conversation/"+id+"/settings", `{"profile":"RolloutReader"}`)
	chat("invoke executable", `{"query":"hello"}`, false)
	e.want(200, "POST", "/api/conversation/"+id+"/settings", `{"profile":"Default"}`)
	chat("invoke executable", "Tool 'read_logs' not found", true)
	e.want(200, "POST", "/api/conversation/"+id+"/settings", `{"profile":"RolloutReader"}`)
	chat("invoke executable", `{"query":"hello"}`, false)
	e.want(200, "PUT", "/api/profiles/RolloutReader", `{"tools_default_off":true,"enabled_executable_tools":[]}`)
	chat("invoke executable", "Tool 'read_logs' not found", true)
	e.want(400, "POST", "/api/conversation/"+id+"/settings", `{"executable_tools":`+tool+`}`)
	e.want(200, "PUT", "/api/profiles/RolloutReader", `{"tools_default_off":true,"enabled_executable_tools":["read_logs"]}`)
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

func TestProfileExecutableStaleCall(t *testing.T) {
	e := newProfileEnv(t)
	receipt := e.executableReceipt("read_logs", `{"type":"object"}`)
	e.saveExecutableReceipts(nil, []string{receipt})
	e.want(201, "POST", "/api/profiles", `{"name":"Reader","enabled_executable_tools":["read_logs"]}`)
	defs, err := e.srv.profileExecutableTools(t.Context(), "Reader")
	if err != nil {
		t.Fatal(err)
	}
	tools, err := claudetool.NewExecutableTools(defs, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.guardExecutableTools(tools, "Reader", defs)
	e.want(200, "PUT", "/api/profiles/Reader", `{"enabled_executable_tools":[]}`)
	if out := tools[0].Run(t.Context(), json.RawMessage(`{}`)); out.Error == nil {
		t.Fatal("revoked tool ran")
	}
}

func TestExecutableRefreshRequiresSave(t *testing.T) {
	e := newProfileEnv(t)
	path := filepath.Join(t.TempDir(), "tool")
	write := func(name, description string) {
		t.Helper()
		descriptor, _ := json.Marshal(map[string]any{"name": name, "description": description, "input_schema": map[string]any{"type": "object"}})
		if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '%s' '"+string(descriptor)+"'\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write("refresh_tool", "before")
	body, _ := json.Marshal(map[string]string{"path": path})
	var preview struct {
		Receipt     string `json:"receipt"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal([]byte(e.want(200, "POST", "/api/executable-tools/describe", string(body))), &preview); err != nil {
		t.Fatal(err)
	}
	e.saveExecutableReceipts(nil, []string{preview.Receipt})
	e.want(201, "POST", "/api/profiles", `{"name":"RefreshProfile","enabled_executable_tools":["refresh_tool"]}`)
	approved, err := e.srv.profileExecutableTools(t.Context(), "RefreshProfile")
	if err != nil {
		t.Fatal(err)
	}
	tools, err := claudetool.NewExecutableTools(approved, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.guardExecutableTools(tools, "RefreshProfile", approved)
	write("refresh_tool", "after")
	defs, err := e.srv.executableTools(t.Context())
	if err != nil || defs[0].Description != "before" {
		t.Fatalf("approved tool changed: %+v %v", defs, err)
	}
	response := e.want(200, "POST", "/api/executable-tools/refresh", `{"name":"refresh_tool"}`)
	if err := json.Unmarshal([]byte(response), &preview); err != nil || preview.Description != "after" || preview.Receipt == "" {
		t.Fatalf("bad preview: %s %v", response, err)
	}
	defs, _ = e.srv.executableTools(t.Context())
	if defs[0].Description != "before" {
		t.Fatal("preview wrote registry")
	}
	stale := preview.Receipt
	e.saveExecutableReceipts(nil, []string{preview.Receipt})
	defs, _ = e.srv.executableTools(t.Context())
	if defs[0].Description != "after" || defs[0].Path != path {
		t.Fatalf("bad saved tool: %+v", defs)
	}
	if len(e.profiles()["RefreshProfile"].EnabledExecutableTools) != 1 {
		t.Fatal("refresh removed grant")
	}
	if out := tools[0].Run(t.Context(), json.RawMessage(`{}`)); out.Error == nil || !strings.Contains(out.Error.Error(), "definition has changed") {
		t.Fatalf("stale tool call did not report definition change: %v", out.Error)
	}
	save, _ := json.Marshal(map[string]any{"base_revision": e.executableRegistry().Revision, "keep": []string{}, "receipts": []string{stale}})
	e.want(400, "PUT", "/api/executable-tools", string(save))
	write("other_name", "changed")
	e.want(400, "POST", "/api/executable-tools/refresh", `{"name":"refresh_tool"}`)
}
