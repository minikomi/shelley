package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"

	"shelley.exe.dev/claudetool"
	"shelley.exe.dev/db/generated"
	"shelley.exe.dev/llm"
)

const executableRegistryKey = "executable_tools_registry"

var errExecutableGrant = errors.New("invalid executable tool grant")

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
func (s *Server) handlePutExecutableTools(w http.ResponseWriter, r *http.Request) {
	var defs []claudetool.ExecutableTool
	if !decodeStrict(w, r, &defs) {
		return
	}
	if defs == nil {
		http.Error(w, "expected an array", http.StatusBadRequest)
		return
	}
	if err := claudetool.ValidateExecutableTools(defs); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	value, err := json.Marshal(defs)
	if err != nil {
		s.internalError(w, "Encode executable tools", err)
		return
	}
	err = s.db.QueriesTx(r.Context(), func(q *generated.Queries) error {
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
		s.internalError(w, "Save executable tools", err)
		return
	}
	writeJSON(w, http.StatusOK, defs)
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
