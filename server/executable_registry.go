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
var errExecutableNotFound = errors.New("executable tool not found")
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
	revision, err := executableRegistryRevision(defs)
	if err != nil {
		s.internalError(w, "Hash executable tools", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Tools    []claudetool.ExecutableTool `json:"tools"`
		Revision string                      `json:"revision"`
	}{defs, revision})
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
	receipt, err := s.signExecutableReceipt(def, nil, nil)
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

// Describe without approving changes. The receipt binds the previous definition.
func (s *Server) refreshExecutableTool(ctx context.Context, name string) (claudetool.ExecutableTool, claudetool.ExecutableTool, uint64, error) {
	s.executableRegistryMu.Lock()
	defs, err := s.executableTools(ctx)
	rev := s.executableRegistryRev
	s.executableRegistryMu.Unlock()
	if err != nil {
		return claudetool.ExecutableTool{}, claudetool.ExecutableTool{}, rev, err
	}
	i := slices.IndexFunc(defs, func(d claudetool.ExecutableTool) bool { return d.Name == name })
	if i < 0 {
		return claudetool.ExecutableTool{}, claudetool.ExecutableTool{}, rev, errExecutableNotFound
	}
	old := defs[i]
	if len(old.Args) != 0 {
		return old, old, rev, fmt.Errorf("%w: tool has unsupported legacy arguments", errExecutableRegistry)
	}
	descriptor, err := claudetool.DescribeExecutable(ctx, old.Path)
	if err != nil {
		return old, old, rev, fmt.Errorf("%w: %v", errExecutableRegistry, err)
	}
	if descriptor.Name != old.Name {
		return old, old, rev, fmt.Errorf("%w: descriptor name %q does not match registered name %q", errExecutableRegistry, descriptor.Name, old.Name)
	}
	updated := old
	updated.Description = descriptor.Description
	updated.InputSchema = descriptor.InputSchema
	return old, updated, rev, nil
}

func (s *Server) handleRefreshExecutableTool(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	old, def, rev, err := s.refreshExecutableTool(r.Context(), body.Name)
	if err != nil {
		switch {
		case errors.Is(err, errExecutableNotFound):
			http.Error(w, err.Error(), http.StatusNotFound)
		case errors.Is(err, errExecutableRegistry):
			http.Error(w, err.Error(), http.StatusBadRequest)
		default:
			s.internalError(w, "Refresh executable tool", err)
		}
		return
	}
	receipt, err := s.signExecutableReceipt(def, &old, &rev)
	if err != nil {
		s.internalError(w, "Create executable receipt", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		claudetool.ExecutableDescriptor
		Receipt string `json:"receipt"`
	}{claudetool.ExecutableDescriptor{Name: def.Name, Description: def.Description, InputSchema: def.InputSchema}, receipt})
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
			return run(ctx, input)
		}
	}
}
