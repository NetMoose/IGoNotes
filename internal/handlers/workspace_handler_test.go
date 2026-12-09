package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"IGoNotes/internal/model"
	"IGoNotes/internal/repository"
	"IGoNotes/internal/service"
)

func TestWorkspaceHTTPContract(t *testing.T) {
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	notes := service.NewNoteService(repository.NewNoteRepository(db), t.TempDir(), service.NewBaseOperationCoordinator())
	defer notes.Close()
	h := NewWorkspaceHandler(service.NewWorkspaceService(notes, repository.NewWorkspaceRepository(db)))
	get := httptest.NewRecorder()
	h.Get(get, httptest.NewRequest("GET", "/api/workspace", nil))
	var first model.WorkspaceResponse
	if get.Code != 200 || json.Unmarshal(get.Body.Bytes(), &first) != nil || first.BaseToken == "" {
		t.Fatal(get.Code, get.Body.String())
	}
	if get.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("cacheable workspace")
	}
	raw, _ := json.Marshal(first)
	put := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.Put(w, httptest.NewRequest("PUT", "/api/workspace", strings.NewReader(body)))
		return w
	}
	if w := put(string(raw)); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, bad := range []string{string(raw) + " {}", `{"base_token":"x","workspace":{},"content":"secret"}`, strings.Replace(string(raw), `"version":1`, `"version":2`, 1), strings.Replace(string(raw), `"tabs":[]`, `"tabs":[],"undo":[]`, 1)} {
		if w := put(bad); w.Code != 400 {
			t.Fatalf("bad request: %d %s", w.Code, w.Body.String())
		}
	}
	notes.SwitchBase(t.TempDir())
	if w := put(string(raw)); w.Code != 409 {
		t.Fatal("stale token", w.Code, w.Body.String())
	}
	if w := put(strings.Repeat(" ", service.MaxWorkspaceBytes+1)); w.Code != 413 {
		t.Fatal("body limit", w.Code)
	}
	db.Close()
	w := httptest.NewRecorder()
	h.Get(w, httptest.NewRequest("GET", "/api/workspace", nil))
	if w.Code != 500 || strings.Contains(w.Body.String(), "database") {
		t.Fatal("unsafe storage error", w.Code, w.Body.String())
	}
}
func TestWorkspaceRoutesGuards(t *testing.T) {
	for _, route := range []string{"/api/workspace", "/api/workspace/preferences"} {
		mux := http.NewServeMux()
		RegisterWorkspaceRoutes(mux, NewWorkspaceHandler(nil), &gitRouteSetupState{})
		for _, check := range []struct {
			method, origin string
			code           int
		}{{"POST", "", 405}, {"GET", "https://evil.example", 403}, {"GET", "", 428}} {
			r := newLocalRouterRequest(check.method, route, nil)
			if check.origin != "" {
				r.Header.Set("Origin", check.origin)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != check.code {
				t.Fatal(route, check, w.Code, w.Body.String())
			}
		}
	}
}

func TestWorkspaceClientsPreferencesAndCorruptStorage(t *testing.T) {
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	base := t.TempDir()
	notes := service.NewNoteService(repository.NewNoteRepository(db), base, service.NewBaseOperationCoordinator())
	defer notes.Close()
	h := NewWorkspaceHandler(service.NewWorkspaceService(notes, repository.NewWorkspaceRepository(db)))
	get := func() model.WorkspaceResponse {
		w := httptest.NewRecorder()
		h.Get(w, httptest.NewRequest("GET", "/api/workspace", nil))
		var value model.WorkspaceResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &value) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return value
	}
	a, b := get(), get()
	for _, value := range []*model.WorkspaceResponse{&a, &b} {
		value.Workspace.Search.Query = map[*model.WorkspaceResponse]string{&a: "first", &b: "last"}[value]
		raw, _ := json.Marshal(value)
		w := httptest.NewRecorder()
		h.Put(w, httptest.NewRequest("PUT", "/api/workspace", strings.NewReader(string(raw))))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if got := get(); got.Workspace.Search.Query != "last" {
		t.Fatal("not last successful snapshot", got)
	}
	for _, test := range []struct {
		body   string
		status int
	}{
		{`{"warning_enabled":false,"warning_threshold":50}`, 200},
		{`{"warning_enabled":false,"warning_threshold":0}`, 400},
		{`{"warning_enabled":true,"warning_threshold":1.5}`, 400},
		{`{"warning_threshold":20}`, 400},
		{`{"warning_enabled":null,"warning_threshold":20}`, 400},
		{`{"warning_enabled":true,"warning_threshold":20,"content":"no"}`, 400},
	} {
		w := httptest.NewRecorder()
		h.SavePreferences(w, httptest.NewRequest("PUT", "/api/workspace/preferences", strings.NewReader(test.body)))
		if w.Code != test.status {
			t.Fatal(test, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	h.Preferences(w, httptest.NewRequest("GET", "/api/workspace/preferences", nil))
	if !strings.Contains(w.Body.String(), `"warning_threshold":50`) || !strings.Contains(w.Body.String(), `"warning_enabled":false`) {
		t.Fatal("preferences partial write", w.Body.String())
	}
	if _, err := db.Exec(`UPDATE workspace_snapshots SET snapshot_json='{"version":2,"tabs":[]}' WHERE base_root=?`, base); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	h.Get(w, httptest.NewRequest("GET", "/api/workspace", nil))
	if w.Code != 500 || !strings.Contains(w.Body.String(), "workspace_storage_error") {
		t.Fatal("corruption disguised as empty snapshot", w.Code, w.Body.String())
	}
	var raw string
	if err := db.QueryRow("SELECT snapshot_json FROM workspace_snapshots WHERE base_root=?", base).Scan(&raw); err != nil || !strings.Contains(raw, `"version":2`) {
		t.Fatal("failed GET changed storage", raw, err)
	}
}
