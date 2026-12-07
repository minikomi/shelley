package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"shelley.exe.dev/db/generated"
	"shelley.exe.dev/llm"
)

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
	e.want(201, "POST", "/api/profiles", `{"name":"RolloutReader","tools_default_off":true,"executable_tools":`+tool+`}`)
	e.want(400, "POST", "/api/profiles", `{"name":"Bad","executable_tools":[{"name":"bash","description":"x","input_schema":{"type":"object"},"path":"/bin/cat"}]}`)
	if len(e.profiles()["RolloutReader"].ExecutableTools) != 1 {
		t.Fatal("profile did not persist tools")
	}
	e.want(200, "PUT", "/api/profiles/RolloutReader", `{"tools_default_off":true}`)
	if len(e.profiles()["RolloutReader"].ExecutableTools) != 1 {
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
	e.want(200, "PUT", "/api/profiles/RolloutReader", `{"tools_default_off":true,"executable_tools":[]}`)
	chat("invoke executable", "Tool 'read_logs' not found", true)
	e.want(400, "POST", "/api/conversation/"+id+"/settings", `{"executable_tools":`+tool+`}`)
}
