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
var errExecutableRegistryConflict = errors.New("executable tools changed; reload before saving")

func executableRegistryRevision(defs []claudetool.ExecutableTool) (string, error) {
	value, err := json.Marshal(defs)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(value)), nil
}

type executableReceipt struct {
	Tool     claudetool.ExecutableTool  `json:"tool"`
	Expires  int64                      `json:"expires"`
	Previous *claudetool.ExecutableTool `json:"previous,omitempty"`
	Revision *uint64                    `json:"revision,omitempty"`
}

func (s *Server) receiptKey() ([]byte, error) {
	s.executableReceiptOnce.Do(func() {
		_, s.executableReceiptErr = rand.Read(s.executableReceiptKey[:])
	})
	return s.executableReceiptKey[:], s.executableReceiptErr
}

func (s *Server) signExecutableReceipt(def claudetool.ExecutableTool, previous *claudetool.ExecutableTool, revision *uint64) (string, error) {
	key, err := s.receiptKey()
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(executableReceipt{Tool: def, Previous: previous, Revision: revision, Expires: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(encoded))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (s *Server) readExecutableReceipt(receipt string) (executableReceipt, error) {
	var result executableReceipt
	key, err := s.receiptKey()
	if err != nil {
		return result, err
	}
	parts := strings.Split(receipt, ".")
	if len(parts) != 2 {
		return result, errExecutableRegistry
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(parts[0]))
	if err != nil || !hmac.Equal(sig, mac.Sum(nil)) {
		return result, errExecutableRegistry
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(payload, &result) != nil || time.Now().Unix() >= result.Expires {
		return result, errExecutableRegistry
	}
	if err := claudetool.ValidateExecutableTools([]claudetool.ExecutableTool{result.Tool}); err != nil {
		return result, fmt.Errorf("%w: %v", errExecutableRegistry, err)
	}
	return result, nil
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

// ConfigureExecutableTools must be called before serving requests.
// The identity header must be set by an authenticated proxy on a private listener.
func (s *Server) ConfigureExecutableTools(checkPath func(string) error, operator string) error {
	if checkPath == nil || s.requireHeader == "" || operator == "" {
		return errors.New("executable tools require an approved directory, -require-header, and an operator identity")
	}
	s.executableToolPath = checkPath
	s.executableToolsAdmin = func(r *http.Request) bool {
		return !isLocalCLIRequest(r.Context()) && r.Header.Get(s.requireHeader) == operator
	}
	return nil
}

func (s *Server) canManageExecutableTools(r *http.Request) bool {
	return s.executableToolPath != nil && s.executableToolsAdmin != nil && s.executableToolsAdmin(r)
}

func (s *Server) requireExecutableToolsAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !s.canManageExecutableTools(r) {
		http.Error(w, "executable tools are restricted to the configured operator", http.StatusForbidden)
		return false
	}
	return true
}

func (s *Server) executableToolProblem(d claudetool.ExecutableTool) string {
	if err := claudetool.ValidateExecutableTools([]claudetool.ExecutableTool{d}); err != nil {
		return err.Error()
	}
	if err := s.executableToolPath(d.Path); err != nil {
		return err.Error()
	}
	return ""
}

func (s *Server) validateExecutableGrants(ctx context.Context, q *generated.Queries, names []string, base string) error {
	defs, err := readExecutableRegistry(ctx, q)
	if err != nil {
		return err
	}
	revision, err := executableRegistryRevision(defs)
	if err != nil {
		return err
	}
	if base != revision {
		return errExecutableRegistryConflict
	}
	seen := map[string]bool{}
	for _, name := range names {
		i := slices.IndexFunc(defs, func(d claudetool.ExecutableTool) bool { return d.Name == name })
		if seen[name] || i < 0 || s.executableToolProblem(defs[i]) != "" {
			return fmt.Errorf("%w: %q", errExecutableGrant, name)
		}
		seen[name] = true
	}
	return nil
}
func (s *Server) handleGetExecutableTools(w http.ResponseWriter, r *http.Request) {
	if !s.canManageExecutableTools(r) {
		writeJSON(w, http.StatusOK, map[string]any{"tools": []claudetool.ExecutableTool{}, "revision": "", "can_manage": false})
		return
	}
	defs, err := s.executableTools(r.Context())
	if err != nil {
		s.internalError(w, "Load executable tools", err)
		return
	}
	revision, err := executableRegistryRevision(defs)
	if err != nil {
		s.internalError(w, "Hash executable tools", err)
		return
	}
	unavailable := make(map[string]string)
	for _, d := range defs {
		if s.executableToolProblem(d) != "" {
			unavailable[d.Name] = "Unavailable. Remove this entry and re-register a trusted executable."
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tools": defs, "revision": revision, "can_manage": true, "unavailable": unavailable})
}
func (s *Server) handleExecutableHelp(w http.ResponseWriter, r *http.Request) {
	if !s.requireExecutableToolsAdmin(w, r) {
		return
	}
	var body struct {
		Path string `json:"path"`
		Hint string `json:"hint"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	if err := s.executableToolPath(body.Path); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	def, err := claudetool.HelpExecutable(r.Context(), body.Path, body.Hint)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.writeExecutablePreview(w, def, nil, nil)
}

func (s *Server) writeExecutablePreview(w http.ResponseWriter, def claudetool.ExecutableTool, previous *claudetool.ExecutableTool, revision *uint64) {
	receipt, err := s.signExecutableReceipt(def, previous, revision)
	if err != nil {
		s.internalError(w, "Create executable receipt", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		claudetool.ExecutableTool
		Receipt string `json:"receipt"`
	}{def, receipt})
}
func (s *Server) handlePutExecutableTools(w http.ResponseWriter, r *http.Request) {
	if !s.requireExecutableToolsAdmin(w, r) {
		return
	}
	var body struct {
		BaseRevision string   `json:"base_revision"`
		Keep         []string `json:"keep"`
		Receipts     []string `json:"receipts"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	if body.BaseRevision == "" {
		http.Error(w, "base_revision is required", http.StatusBadRequest)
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
		revision, err := executableRegistryRevision(old)
		if err != nil {
			return err
		}
		if revision != body.BaseRevision {
			return errExecutableRegistryConflict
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
			review, err := s.readExecutableReceipt(receipt)
			if err != nil {
				return err
			}
			def := review.Tool
			if problem := s.executableToolProblem(def); problem != "" {
				return fmt.Errorf("%w: %s", errExecutableRegistry, problem)
			}
			i := slices.IndexFunc(old, func(d claudetool.ExecutableTool) bool { return d.Name == def.Name })
			if review.Previous == nil {
				if i >= 0 {
					return fmt.Errorf("%w: tool %q already exists", errExecutableRegistry, def.Name)
				}
			} else if review.Revision == nil || *review.Revision != s.executableRegistryRev || i < 0 || !reflect.DeepEqual(old[i], *review.Previous) || def.Name != review.Previous.Name || def.Path != review.Previous.Path {
				return fmt.Errorf("%w: tool %q changed since preview", errExecutableRegistry, def.Name)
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
		if errors.Is(err, errExecutableRegistryConflict) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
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

// Preview help without approving changes. The receipt binds the previous definition.
func (s *Server) handleRefreshExecutableTool(w http.ResponseWriter, r *http.Request) {
	if !s.requireExecutableToolsAdmin(w, r) {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	s.executableRegistryMu.Lock()
	defs, err := s.executableTools(r.Context())
	rev := s.executableRegistryRev
	s.executableRegistryMu.Unlock()
	if err != nil {
		s.internalError(w, "Refresh executable tool", err)
		return
	}
	i := slices.IndexFunc(defs, func(d claudetool.ExecutableTool) bool { return d.Name == body.Name })
	if i < 0 {
		http.Error(w, "executable tool not found", http.StatusNotFound)
		return
	}
	old := defs[i]
	if s.executableToolProblem(old) != "" {
		http.Error(w, "remove this entry and re-register a trusted executable", http.StatusBadRequest)
		return
	}
	def, err := claudetool.HelpExecutable(r.Context(), old.Path, old.Hint)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.writeExecutablePreview(w, def, &old, &rev)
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
			i := slices.IndexFunc(current, func(d claudetool.ExecutableTool) bool { return d.Name == expected.Name })
			if i < 0 {
				return llm.ToolOut{Error: fmt.Errorf("executable tool %q is no longer granted", expected.Name)}
			}
			if !reflect.DeepEqual(current[i], expected) {
				return llm.ToolOut{Error: fmt.Errorf("executable tool %q definition has changed", expected.Name)}
			}
			if err := s.executableToolPath(expected.Path); err != nil {
				return llm.ToolOut{Error: err}
			}
			return run(ctx, input)
		}
	}
}
