package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	"IGoNotes/internal/model"
	"IGoNotes/internal/service"
)

type WorkspaceHandler struct{ service *service.WorkspaceService }

func NewWorkspaceHandler(s *service.WorkspaceService) *WorkspaceHandler { return &WorkspaceHandler{s} }
func (h *WorkspaceHandler) Get(w http.ResponseWriter, r *http.Request) {
	result, err := h.service.Get(r.Context())
	if err != nil {
		workspaceHTTPError(w, err)
		return
	}
	searchJSON(w, result)
}
func (h *WorkspaceHandler) Put(w http.ResponseWriter, r *http.Request) {
	var request model.WorkspaceResponse
	if !decodeWorkspace(w, r, &request) {
		return
	}
	if err := h.service.Put(r.Context(), request.BaseToken, request.Workspace); err != nil {
		workspaceHTTPError(w, err)
		return
	}
	searchJSON(w, map[string]bool{"ok": true})
}
func (h *WorkspaceHandler) Preferences(w http.ResponseWriter, r *http.Request) {
	result, err := h.service.Preferences(r.Context())
	if err != nil {
		workspaceHTTPError(w, err)
		return
	}
	searchJSON(w, result)
}
func (h *WorkspaceHandler) SavePreferences(w http.ResponseWriter, r *http.Request) {
	var request struct {
		WarningEnabled   *bool `json:"warning_enabled"`
		WarningThreshold int   `json:"warning_threshold"`
	}
	if !decodeWorkspace(w, r, &request) {
		return
	}
	if request.WarningEnabled == nil {
		workspaceHTTPError(w, service.ErrInvalidWorkspace)
		return
	}
	prefs := model.WorkspacePreferences{WarningEnabled: *request.WarningEnabled, WarningThreshold: request.WarningThreshold}
	if err := h.service.SavePreferences(r.Context(), prefs); err != nil {
		workspaceHTTPError(w, err)
		return
	}
	searchJSON(w, prefs)
}
func decodeWorkspace(w http.ResponseWriter, r *http.Request, target any) bool {
	w.Header().Set("Cache-Control", "no-store")
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, service.MaxWorkspaceBytes))
	if err == nil && !utf8.Valid(raw) {
		err = service.ErrInvalidWorkspace
	}
	if err == nil {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(target)
		if err == nil {
			var extra any
			err = decoder.Decode(&extra)
			if err == io.EOF {
				return true
			}
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		WriteAPIError(w, 413, "workspace_too_large", "Workspace exceeds the request size limit", "")
	} else {
		workspaceHTTPError(w, service.ErrInvalidWorkspace)
	}
	return false
}
func workspaceHTTPError(w http.ResponseWriter, err error) {
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case errors.Is(err, service.ErrInvalidWorkspace):
		WriteAPIError(w, 400, "workspace_invalid", "Invalid workspace metadata", "")
	case errors.Is(err, service.ErrWorkspaceBaseChanged):
		WriteAPIError(w, 409, "workspace_base_changed", "The open base changed; reload its workspace", "")
	case errors.Is(err, service.ErrSetupRequired):
		writeServiceError(w, err)
	default:
		WriteAPIError(w, 500, "workspace_storage_error", "Unable to read or save workspace metadata", "")
	}
}
func RegisterWorkspaceRoutes(mux *http.ServeMux, h *WorkspaceHandler, state SetupState) {
	for route, verbs := range map[string]map[string]http.Handler{
		"/api/workspace":             {http.MethodGet: http.HandlerFunc(h.Get), http.MethodPut: http.HandlerFunc(h.Put)},
		"/api/workspace/preferences": {http.MethodGet: http.HandlerFunc(h.Preferences), http.MethodPut: http.HandlerFunc(h.SavePreferences)},
	} {
		guarded := map[string]http.Handler{}
		for method, handler := range verbs {
			guarded[method] = RequireSetup(state, handler)
		}
		handler := RequireLocalOrigin(methods(guarded))
		mux.Handle(route, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			handler.ServeHTTP(w, r)
		}))
	}
}
