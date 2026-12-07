package claudetool

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"shelley.exe.dev/llm"
)

// ExecutableTool is an author-configured program exposed as a tool.
type ExecutableTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
	Path        string          `json:"path"`
	Args        []string        `json:"args"`
}

var executableName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// ValidateExecutableTools checks definitions before they are stored or used.
func ValidateExecutableTools(defs []ExecutableTool) error {
	_, err := NewExecutableTools(defs, nil)
	return err
}

// NewExecutableTools compiles definitions into runnable tools. workingDir is
// read at invocation time; nil inherits the server's working directory.
func NewExecutableTools(defs []ExecutableTool, workingDir func() string) ([]*llm.Tool, error) {
	tools := make([]*llm.Tool, 0, len(defs))
	seen := make(map[string]bool)
	for _, def := range defs {
		if !executableName.MatchString(def.Name) {
			return nil, fmt.Errorf("invalid executable tool name %q", def.Name)
		}
		if _, ok := ToolInfoByName(def.Name); ok || def.Name == messageParentName {
			return nil, fmt.Errorf("executable tool %q collides with a built-in tool", def.Name)
		}
		if seen[def.Name] {
			return nil, fmt.Errorf("duplicate executable tool %q", def.Name)
		}
		seen[def.Name] = true
		if strings.TrimSpace(def.Description) == "" {
			return nil, fmt.Errorf("executable tool %q requires a description", def.Name)
		}
		if !filepath.IsAbs(def.Path) {
			return nil, fmt.Errorf("executable tool %q path must be absolute", def.Name)
		}
		var schema jsonschema.Schema
		if err := json.Unmarshal(def.InputSchema, &schema); err != nil {
			return nil, fmt.Errorf("executable tool %q schema: %w", def.Name, err)
		}
		if schema.Type != "object" {
			return nil, fmt.Errorf("executable tool %q schema must have type object", def.Name)
		}
		resolved, err := schema.Resolve(nil)
		if err != nil {
			return nil, fmt.Errorf("executable tool %q schema: %w", def.Name, err)
		}
		d := def
		d.InputSchema = append(json.RawMessage(nil), def.InputSchema...)
		d.Args = append([]string(nil), def.Args...)
		tools = append(tools, &llm.Tool{Name: d.Name, Description: d.Description, InputSchema: d.InputSchema, Run: func(ctx context.Context, input json.RawMessage) llm.ToolOut {
			display := ExecutableToolDisplay{Kind: "executable_tool", Name: d.Name}
			fail := func(err error) llm.ToolOut { return llm.ToolOut{Error: err, Display: display} }
			var value any
			if err := json.Unmarshal(input, &value); err != nil {
				return fail(fmt.Errorf("invalid tool input: %w", err))
			}
			if err := resolved.Validate(value); err != nil {
				return fail(fmt.Errorf("invalid tool input: %w", err))
			}
			return runExecutable(ctx, d, input, workingDir, display)
		}})
	}
	return tools, nil
}

// ExecutableToolDisplay is the shared display payload for successes and errors.
type ExecutableToolDisplay struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
}

const executableOutputLimit = 65536

type executableOutput struct {
	mu             sync.Mutex
	stdout, stderr bytes.Buffer
	size           int
	overflow       bool
	cancel         context.CancelFunc
}
type executableWriter struct {
	output *executableOutput
	stderr bool
}

func (w executableWriter) Write(p []byte) (int, error) {
	o := w.output
	o.mu.Lock()
	defer o.mu.Unlock()
	n := len(p)
	remain := executableOutputLimit - o.size
	if len(p) > remain {
		p = p[:remain]
		o.overflow = true
		o.cancel()
	}
	if w.stderr {
		_, _ = o.stderr.Write(p)
	} else {
		_, _ = o.stdout.Write(p)
	}
	o.size += len(p)
	return n, nil
}

func runExecutable(ctx context.Context, d ExecutableTool, input json.RawMessage, workingDir func() string, display ExecutableToolDisplay) llm.ToolOut {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, d.Path, d.Args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	if workingDir != nil {
		cmd.Dir = workingDir()
	}
	cmd.Stdin = bytes.NewReader(input)
	output := &executableOutput{cancel: cancel}
	cmd.Stdout = executableWriter{output: output}
	cmd.Stderr = executableWriter{output: output, stderr: true}
	err := cmd.Run()
	display.Stdout, display.Stderr = output.stdout.String(), output.stderr.String()
	if output.overflow {
		err = fmt.Errorf("executable tool output exceeds %d bytes", executableOutputLimit)
	} else if ctx.Err() != nil {
		err = fmt.Errorf("executable tool interrupted: %w", ctx.Err())
	} else if err != nil {
		err = fmt.Errorf("executable tool failed: %w", err)
	}
	if err != nil {
		if display.Stdout != "" {
			err = fmt.Errorf("%w\nstdout:\n%s", err, display.Stdout)
		}
		if display.Stderr != "" {
			err = fmt.Errorf("%w\nstderr:\n%s", err, display.Stderr)
		}
		return llm.ToolOut{Error: err, Display: display}
	}
	return llm.ToolOut{LLMContent: llm.TextContent(display.Stdout), Display: display}
}
