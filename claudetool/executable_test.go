package claudetool

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func executableFixture(t *testing.T, script string) ExecutableTool {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	return ExecutableTool{Name: "read_logs", Description: "Read logs", Path: path, InputSchema: json.RawMessage(`{"type":"object","properties":{"x":{"type":"string"}},"required":["x"],"additionalProperties":false}`)}
}

func TestDescribeExecutable(t *testing.T) {
	valid := `{"name":"read_logs","description":"Read logs","input_schema":{"type":"object"}}`
	d := executableFixture(t, `test "$#" = 1 && test "$1" = --describe && test -z "$(cat)" || exit 1
printf '%s' '`+valid+`'`)
	got, err := DescribeExecutable(t.Context(), d.Path)
	if err != nil || got.Name != "read_logs" {
		t.Fatalf("descriptor: %+v, %v", got, err)
	}
	for _, tc := range []struct{ name, script string }{
		{"malformed", `printf '{'`},
		{"extra", `printf '%s' '{"name":"x","description":"x","input_schema":{"type":"object"},"path":"/bin/cat"}'`},
		{"duplicate", `printf '%s' '{"name":"x","name":"y","description":"x","input_schema":{"type":"object"}}'`},
		{"trailing", `printf '%s' '` + valid + ` {}'`},
		{"schema", `printf '%s' '{"name":"x","description":"x","input_schema":{"type":"string"}}'`},
		{"reserved", `printf '%s' '{"name":"bash","description":"x","input_schema":{"type":"object"}}'`},
		{"exit", `exit 3`},
		{"overflow", `yes x`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := executableFixture(t, tc.script)
			if _, err := DescribeExecutable(t.Context(), d.Path); err == nil {
				t.Fatal("expected error")
			}
		})
	}
	t.Run("timeout", func(t *testing.T) {
		d := executableFixture(t, `while :; do :; done`)
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		if _, err := DescribeExecutable(ctx, d.Path); err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
			t.Fatalf("expected timeout: %v", err)
		}
	})
	if _, err := DescribeExecutable(t.Context(), "relative"); err == nil {
		t.Fatal("expected relative path error")
	}
}

func TestExecutableValidation(t *testing.T) {
	base := executableFixture(t, "cat")
	for _, tc := range []struct {
		name   string
		change func(*ExecutableTool)
	}{
		{"invalid name", func(d *ExecutableTool) { d.Name = "bad name" }},
		{"reserved", func(d *ExecutableTool) { d.Name = "bash" }},
		{"alias", func(d *ExecutableTool) { d.Name = "apply_patch" }},
		{"parent", func(d *ExecutableTool) { d.Name = "message_parent" }},
		{"relative path", func(d *ExecutableTool) { d.Path = "tool" }},
		{"legacy arguments", func(d *ExecutableTool) { d.Args = []string{"--limited"} }},
		{"description", func(d *ExecutableTool) { d.Description = " " }},
		{"malformed", func(d *ExecutableTool) { d.InputSchema = json.RawMessage(`{`) }},
		{"nonobject", func(d *ExecutableTool) { d.InputSchema = json.RawMessage(`{"type":"string"}`) }},
		{"invalid schema", func(d *ExecutableTool) { d.InputSchema = json.RawMessage(`{"type":"object","required":"x"}`) }},
		{"remote ref", func(d *ExecutableTool) {
			d.InputSchema = json.RawMessage(`{"type":"object","properties":{"x":{"$ref":"https://example.com/schema"}}}`)
		}},
		{"remote dynamic ref", func(d *ExecutableTool) {
			d.InputSchema = json.RawMessage(`{"type":"object","properties":{"x":{"$dynamicRef":"https://example.com/schema#x"}}}`)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := base
			tc.change(&d)
			if err := ValidateExecutableTools([]ExecutableTool{d}); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	if err := ValidateExecutableTools([]ExecutableTool{base, base}); err == nil {
		t.Fatal("duplicate accepted")
	}
	if err := ValidateExecutableTools([]ExecutableTool{base}); err != nil {
		t.Fatal(err)
	}
	base.InputSchema = json.RawMessage(`{"type":"object","$defs":{"str":{"type":"string"}},"properties":{"x":{"$ref":"#/$defs/str"}}}`)
	if err := ValidateExecutableTools([]ExecutableTool{base}); err != nil {
		t.Fatalf("local reference: %v", err)
	}
	base.InputSchema = json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object"}`)
	if err := ValidateExecutableTools([]ExecutableTool{base}); err != nil {
		t.Fatalf("standard schema dialect: %v", err)
	}
}

func TestExecutableRun(t *testing.T) {
	t.Setenv("SHELLEY_TEST_PROVIDER_SECRET", "private")
	d := executableFixture(t, `test -z "${SHELLEY_TEST_PROVIDER_SECRET+x}" || exit 1
printf '%s\n' "$#"; cat; printf 'warning' >&2`)
	tools, err := NewExecutableTools([]ExecutableTool{d}, func() string { return filepath.Dir(d.Path) })
	if err != nil {
		t.Fatal(err)
	}
	out := tools[0].Run(context.Background(), json.RawMessage(`{ "x": "hello" }`))
	if out.Error != nil {
		t.Fatal(out.Error)
	}
	display := out.Display.(ExecutableToolDisplay)
	if display.Kind != "executable_tool" || display.Stdout != "0\n{ \"x\": \"hello\" }" || display.Stderr != "warning" {
		t.Fatalf("display: %+v", display)
	}
	if len(out.LLMContent) != 1 || out.LLMContent[0].Text != display.Stdout {
		t.Fatalf("model content: %+v", out.LLMContent)
	}
	for _, input := range []string{`{}`, `{"x":3}`, `oops`} {
		out = tools[0].Run(context.Background(), json.RawMessage(input))
		if out.Error == nil || out.Display.(ExecutableToolDisplay).Kind != "executable_tool" {
			t.Fatalf("input %s: %+v", input, out)
		}
	}
}

func TestExecutableErrors(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"exit", `echo fail >&2; exit 7`, "exit status 7"},
		{"output limit", `head -c 70000 /dev/zero`, "exceeds"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := executableFixture(t, tc.script)
			tools, err := NewExecutableTools([]ExecutableTool{d}, nil)
			if err != nil {
				t.Fatal(err)
			}
			out := tools[0].Run(context.Background(), json.RawMessage(`{"x":"a"}`))
			if out.Error == nil || !strings.Contains(out.Error.Error(), tc.want) {
				t.Fatalf("error: %v", out.Error)
			}
			display := out.Display.(ExecutableToolDisplay)
			if len(display.Stdout)+len(display.Stderr) > executableOutputLimit {
				t.Fatal("output not bounded")
			}
		})
	}
	d := executableFixture(t, `cat`)
	d.Path = filepath.Join(t.TempDir(), "missing")
	tools, err := NewExecutableTools([]ExecutableTool{d}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out := tools[0].Run(context.Background(), json.RawMessage(`{"x":"a"}`)); out.Error == nil {
		t.Fatal("expected start error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if out := tools[0].Run(ctx, json.RawMessage(`{"x":"a"}`)); out.Error == nil || !strings.Contains(out.Error.Error(), "interrupted") {
		t.Fatalf("cancellation: %v", out.Error)
	}
}

func TestExecutableCancelsProcessGroup(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("checks Linux process state")
	}
	pidPath := filepath.Join(t.TempDir(), "pid")
	d := executableFixture(t, `sh -c 'echo $$ > "$1"; while :; do :; done' sh '`+pidPath+`' & wait`)
	tools, err := NewExecutableTools([]ExecutableTool{d}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	out := tools[0].Run(ctx, json.RawMessage(`{"x":"a"}`))
	if out.Error == nil || !strings.Contains(out.Error.Error(), "deadline exceeded") {
		t.Fatalf("cancellation: %v", out.Error)
	}
	pidBytes, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
		if os.IsNotExist(err) || err == nil && strings.Contains(string(stat), ") Z ") {
			break
		}
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("child %d survived group cancellation: %s, %v", pid, stat, err)
		}
		runtime.Gosched()
	}
}

func TestToolSetExecutableTools(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "key"), []byte(testSecret), 0600); err != nil {
		t.Fatal(err)
	}
	d := executableFixture(t, "cat key; exit 1")
	ts := NewToolSet(t.Context(), ToolSetConfig{DisableAllTools: true})
	defer ts.Cleanup()
	ts.WorkingDir().Set(dir)
	if err := ts.AddExecutableTools([]ExecutableTool{d}, testSecrets{}); err != nil {
		t.Fatal(err)
	}
	if len(ts.Tools()) != 1 || ts.Tools()[0].Name != d.Name {
		t.Fatalf("tools: %+v", ts.Tools())
	}
	out := ts.Tools()[0].Run(t.Context(), json.RawMessage(`{"x":"a"}`))
	if out.Error == nil || strings.Contains(out.Error.Error(), testSecret) || !strings.Contains(out.Error.Error(), testMarker) {
		t.Fatalf("redacted error: %v", out.Error)
	}
	display, err := json.Marshal(out.Display)
	if err != nil || strings.Contains(string(display), testSecret) || !strings.Contains(string(display), testMarker) {
		t.Fatalf("redacted display: %s, %v", display, err)
	}
	if err := ts.AddExecutableTools([]ExecutableTool{d}, nil); err == nil || len(ts.Tools()) != 1 {
		t.Fatalf("duplicate addition: %v", err)
	}
	success := executableFixture(t, "cat key")
	success.Name = "read_other"
	if err := ts.AddExecutableTools([]ExecutableTool{success}, testSecrets{}); err != nil {
		t.Fatal(err)
	}
	out = ts.Tools()[1].Run(t.Context(), json.RawMessage(`{"x":"a"}`))
	if out.Error != nil || len(out.LLMContent) != 1 || out.LLMContent[0].Text != testMarker {
		t.Fatalf("redacted result: %+v", out)
	}
	display, err = json.Marshal(out.Display)
	if err != nil || strings.Contains(string(display), testSecret) || !strings.Contains(string(display), testMarker) {
		t.Fatalf("redacted success display: %s, %v", display, err)
	}
}
