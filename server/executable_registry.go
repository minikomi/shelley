package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"shelley.exe.dev/claudetool"
	"shelley.exe.dev/db/generated"
	"shelley.exe.dev/llm"
)

const executableRegistryKey = "executable_tools_registry"

var errExecutableGrant = errors.New("invalid executable tool grant")
var errExecutableRegistry = errors.New("invalid executable registry")
var errExecutableChanged = errors.New("executable registry changed during refresh")
var errExecutableNotFound = errors.New("executable tool not found")

type executableReceipt struct {
	Tool    claudetool.ExecutableTool `json:"tool"`
	Expires int64                     `json:"expires"`
}

func (s *Server) receiptKey() ([]byte, error) {
	s.executableReceiptOnce.Do(func() {
		_, s.executableReceiptErr = rand.Read(s.executableReceiptKey[:])
	})
	return s.executableReceiptKey[:], s.executableReceiptErr
}

func (s *Server) signExecutableReceipt(def claudetool.ExecutableTool) (string, error) {
	key, err := s.receiptKey()
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(executableReceipt{Tool: def, Expires: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(encoded))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (s *Server) readExecutableReceipt(receipt string) (claudetool.ExecutableTool, error) {
	var result executableReceipt
	key, err := s.receiptKey()
	if err != nil {
		return result.Tool, err
	}
	parts := strings.Split(receipt, ".")
	if len(parts) != 2 {
		return result.Tool, errExecutableRegistry
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(parts[0]))
	if err != nil || !hmac.Equal(sig, mac.Sum(nil)) {
		return result.Tool, errExecutableRegistry
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(payload, &result) != nil || time.Now().Unix() >= result.Expires {
		return result.Tool, errExecutableRegistry
	}
	if err := claudetool.ValidateExecutableTools([]claudetool.ExecutableTool{result.Tool}); err != nil {
		return result.Tool, fmt.Errorf("%w: %v", errExecutableRegistry, err)
	}
	return result.Tool, nil
}

func readExecutableRegistry(ctx context.Context, q *generated.Queries) ([]claudetool.ExecutableTool, error) {
	value, err := q.GetSetting(ctx, executableRegistryKey)
	if errors.Is(err, sql.ErrNoRows) {
		return []claudetool.ExecutableTool{}, nil
	}
	if err != nil {
		return nil, err
	}
	var defs []claudetool.ExecutableTool
	if err := json.Unmarshal([]byte(value), &defs); err != nil {
		return nil, err
	}
	if defs == nil {
		defs = []claudetool.ExecutableTool{}
	}
	return defs, nil
}
func (s *Server) executableTools(ctx context.Context) (defs []claudetool.ExecutableTool, err error) {
	err = s.db.Queries(ctx, func(q *generated.Queries) error { var e error; defs, e = readExecutableRegistry(ctx, q); return e })
	return
}
func validateExecutableGrants(ctx context.Context, q *generated.Queries, names []string) error {
	defs, err := readExecutableRegistry(ctx, q)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] || !slices.ContainsFunc(defs, func(d claudetool.ExecutableTool) bool { return d.Name == name }) {
			return fmt.Errorf("%w: %q", errExecutableGrant, name)
		}
		seen[name] = true
	}
	return nil
}
func (s *Server) handleGetExecutableTools(w http.ResponseWriter, r *http.Request) {
	defs, err := s.executableTools(r.Context())
	if err != nil {
		s.internalError(w, "Load executable tools", err)
		return
	}
	writeJSON(w, http.StatusOK, defs)
}
func (s *Server) handleDescribeExecutableTool(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	descriptor, err := claudetool.DescribeExecutable(r.Context(), body.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defs, err := s.executableTools(r.Context())
	if err != nil {
		s.internalError(w, "Load executable tools", err)
		return
	}
	if slices.ContainsFunc(defs, func(d claudetool.ExecutableTool) bool { return d.Name == descriptor.Name }) {
		http.Error(w, "duplicate executable tool "+descriptor.Name, http.StatusBadRequest)
		return
	}
	def := claudetool.ExecutableTool{Name: descriptor.Name, Description: descriptor.Description, InputSchema: descriptor.InputSchema, Path: body.Path}
	receipt, err := s.signExecutableReceipt(def)
	if err != nil {
		s.internalError(w, "Create executable receipt", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		claudetool.ExecutableDescriptor
		Receipt string `json:"receipt"`
	}{descriptor, receipt})
}
func (s *Server) handlePutExecutableTools(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Keep     []string `json:"keep"`
		Receipts []string `json:"receipts"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	s.executableRegistryMu.Lock()
	defer s.executableRegistryMu.Unlock()
	defs := []claudetool.ExecutableTool{}
	err := s.db.QueriesTx(r.Context(), func(q *generated.Queries) error {
		old, err := readExecutableRegistry(r.Context(), q)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, name := range body.Keep {
			i := slices.IndexFunc(old, func(d claudetool.ExecutableTool) bool { return d.Name == name })
			if i < 0 || seen[name] {
				return fmt.Errorf("%w: unknown or duplicate tool %q", errExecutableRegistry, name)
			}
			seen[name] = true
			defs = append(defs, old[i])
		}
		for _, receipt := range body.Receipts {
			def, err := s.readExecutableReceipt(receipt)
			if err != nil {
				return err
			}
			if seen[def.Name] {
				return fmt.Errorf("%w: duplicate tool %q", errExecutableRegistry, def.Name)
			}
			seen[def.Name] = true
			defs = append(defs, def)
		}
		value, err := json.Marshal(defs)
		if err != nil {
			return err
		}
		rows, err := q.ListProfiles(r.Context())
		if err != nil {
			return err
		}
		for _, row := range rows {
			var stored storedProfile
			if err := json.Unmarshal([]byte(row.Settings), &stored); err != nil {
				return err
			}
			names := slices.DeleteFunc(slices.Clone(stored.EnabledExecutableTools), func(name string) bool {
				return !slices.ContainsFunc(defs, func(d claudetool.ExecutableTool) bool { return d.Name == name })
			})
			if reflect.DeepEqual(names, stored.EnabledExecutableTools) {
				continue
			}
			stored.EnabledExecutableTools = names
			b, err := json.Marshal(stored)
			if err != nil {
				return err
			}
			if _, err := q.UpdateProfile(r.Context(), generated.UpdateProfileParams{Name: row.Name, Settings: string(b)}); err != nil {
				return err
			}
		}
		return q.SetSetting(r.Context(), generated.SetSettingParams{Key: executableRegistryKey, Value: string(value)})
	})
	if err != nil {
		if errors.Is(err, errExecutableRegistry) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.internalError(w, "Save executable tools", err)
		return
	}
	s.executableRegistryRev++
	writeJSON(w, http.StatusOK, defs)
}

// Refresh outside the transaction, then update only if the original registry
// entry and revision are unchanged. Grants are keyed by name and untouched.
func (s *Server) refreshExecutableTool(ctx context.Context, name string, expected *claudetool.ExecutableTool) (claudetool.ExecutableTool, error) {
	var old claudetool.ExecutableTool
	s.executableRegistryMu.Lock()
	defs, err := s.executableTools(ctx)
	rev := s.executableRegistryRev
	if err == nil {
		i := slices.IndexFunc(defs, func(d claudetool.ExecutableTool) bool { return d.Name == name })
		if i < 0 {
			err = errExecutableNotFound
		} else {
			old = defs[i]
			if expected != nil && !reflect.DeepEqual(old, *expected) {
				err = errExecutableChanged
			}
		}
	}
	s.executableRegistryMu.Unlock()
	if err != nil {
		return old, err
	}
	if len(old.Args) != 0 {
		return old, fmt.Errorf("%w: tool has unsupported legacy arguments", errExecutableRegistry)
	}
	descriptor, err := claudetool.DescribeExecutable(ctx, old.Path)
	if err != nil {
		return old, fmt.Errorf("%w: %v", errExecutableRegistry, err)
	}
	if descriptor.Name != old.Name {
		return old, fmt.Errorf("%w: descriptor name %q does not match registered name %q", errExecutableRegistry, descriptor.Name, old.Name)
	}
	updated := old
	updated.Description = descriptor.Description
	updated.InputSchema = descriptor.InputSchema
	s.executableRegistryMu.Lock()
	defer s.executableRegistryMu.Unlock()
	if rev != s.executableRegistryRev {
		return old, errExecutableChanged
	}
	err = s.db.QueriesTx(ctx, func(q *generated.Queries) error {
		current, err := readExecutableRegistry(ctx, q)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(current, func(d claudetool.ExecutableTool) bool { return d.Name == name })
		if i < 0 || !reflect.DeepEqual(current[i], old) {
			return errExecutableChanged
		}
		if reflect.DeepEqual(current[i], updated) {
			return nil
		}
		current[i] = updated
		value, err := json.Marshal(current)
		if err != nil {
			return err
		}
		return q.SetSetting(ctx, generated.SetSettingParams{Key: executableRegistryKey, Value: string(value)})
	})
	if err != nil {
		return old, err
	}
	s.executableRegistryRev++
	return updated, nil
}

func (s *Server) handleRefreshExecutableTool(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	def, err := s.refreshExecutableTool(r.Context(), body.Name, nil)
	if err != nil {
		switch {
		case errors.Is(err, errExecutableNotFound):
			http.Error(w, err.Error(), http.StatusNotFound)
		case errors.Is(err, errExecutableChanged):
			http.Error(w, err.Error(), http.StatusConflict)
		case errors.Is(err, errExecutableRegistry):
			http.Error(w, err.Error(), http.StatusBadRequest)
		default:
			s.internalError(w, "Refresh executable tool", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, def)
}

func (s *Server) refreshExecutableToolsOnStartup(ctx context.Context) {
	defs, err := s.executableTools(ctx)
	if err != nil {
		s.logger.Warn("Load executable tools for startup refresh", "error", err)
		return
	}
	for _, def := range defs {
		if ctx.Err() != nil {
			return
		}
		if len(def.Args) != 0 {
			continue
		}
		if _, err := s.refreshExecutableTool(ctx, def.Name, &def); err != nil {
			s.logger.Warn("Refresh executable tool on startup", "name", def.Name, "error", err)
		}
	}
}

// Recheck the current grant and definition when a model calls a previously advertised tool.
func (s *Server) guardExecutableTools(tools []*llm.Tool, profile string, defs []claudetool.ExecutableTool) {
	for _, tool := range tools {
		i := slices.IndexFunc(defs, func(d claudetool.ExecutableTool) bool { return d.Name == tool.Name })
		if i < 0 {
			continue
		}
		expected, run := defs[i], tool.Run
		tool.Run = func(ctx context.Context, input json.RawMessage) llm.ToolOut {
			current, err := s.profileExecutableTools(ctx, profile)
			if err != nil {
				return llm.ToolOut{Error: err}
			}
			if !slices.ContainsFunc(current, func(d claudetool.ExecutableTool) bool { return reflect.DeepEqual(d, expected) }) {
				return llm.ToolOut{Error: fmt.Errorf("executable tool %q is no longer granted", expected.Name)}
			}
			return run(ctx, input)
		}
	}
}
