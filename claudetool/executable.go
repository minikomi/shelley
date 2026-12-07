package claudetool

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	Args        []string        `json:"args,omitempty"` // Legacy definitions with arguments cannot run.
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
		if len(def.Args) != 0 {
			return nil, fmt.Errorf("executable tool %q has unsupported legacy arguments; remove and rediscover it", def.Name)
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
			return runExecutable(ctx, d.Path, nil, input, workingDir, display)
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

// ExecutableDescriptor is the metadata returned by an opt-in discovery run.
type ExecutableDescriptor struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// DescribeExecutable runs only --describe, with empty stdin, under the normal
// executable output and time limits. It never modifies the registry.
func DescribeExecutable(ctx context.Context, path string) (ExecutableDescriptor, error) {
	var descriptor ExecutableDescriptor
	if !filepath.IsAbs(path) {
		return descriptor, fmt.Errorf("executable tool path must be absolute")
	}
	out := runExecutable(ctx, path, []string{"--describe"}, nil, nil, ExecutableToolDisplay{})
	if out.Error != nil {
		return descriptor, out.Error
	}
	display := out.Display.(ExecutableToolDisplay)
	dec := json.NewDecoder(strings.NewReader(display.Stdout))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return descriptor, fmt.Errorf("descriptor must be a JSON object")
	}
	seen := map[string]bool{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return descriptor, fmt.Errorf("invalid descriptor: %w", err)
		}
		key, ok := token.(string)
		if !ok || seen[key] {
			return descriptor, fmt.Errorf("invalid or duplicate descriptor field %q", key)
		}
		seen[key] = true
		switch key {
		case "name":
			err = dec.Decode(&descriptor.Name)
		case "description":
			err = dec.Decode(&descriptor.Description)
		case "input_schema":
			err = dec.Decode(&descriptor.InputSchema)
		default:
			return descriptor, fmt.Errorf("unknown descriptor field %q", key)
		}
		if err != nil {
			return descriptor, fmt.Errorf("invalid descriptor field %q: %w", key, err)
		}
	}
	if _, err := dec.Token(); err != nil {
		return descriptor, fmt.Errorf("invalid descriptor: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return descriptor, fmt.Errorf("descriptor must contain exactly one JSON object")
	}
	if !seen["name"] || !seen["description"] || !seen["input_schema"] {
		return descriptor, fmt.Errorf("descriptor requires name, description and input_schema")
	}
	if err := ValidateExecutableTools([]ExecutableTool{{Name: descriptor.Name, Description: descriptor.Description, InputSchema: descriptor.InputSchema, Path: path}}); err != nil {
		return descriptor, err
	}
	return descriptor, nil
}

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

func runExecutable(ctx context.Context, path string, args []string, input json.RawMessage, workingDir func() string, display ExecutableToolDisplay) llm.ToolOut {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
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
