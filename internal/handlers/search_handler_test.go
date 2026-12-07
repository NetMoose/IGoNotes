package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"IGoNotes/internal/repository"
	"IGoNotes/internal/service"
)

func TestSearchHTTPContract(t *testing.T) {
	base := t.TempDir()
	os.WriteFile(filepath.Join(base, "one.md"), []byte("GET /api/notes"), 0600)
	db, err := repository.InitDB(filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n := service.NewNoteService(repository.NewNoteRepository(db), base, service.NewBaseOperationCoordinator())
	defer n.Close()
	n.SyncFS()
	s := service.NewSearchService(n, repository.NewSearchRepository(db), repository.NewClipImportRepository(db))
	defer s.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := s.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	h := NewSearchHandler(s)
	request := func(route string, handler http.HandlerFunc) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		handler(r, httptest.NewRequest("GET", route, nil))
		return r
	}
	r := request("/api/search/status", h.Status)
	var st service.SearchStatus
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &st) != nil || st.State != "ready" {
		t.Fatal(r.Code, r.Body.String())
	}
	r = request("/api/search?q="+url.QueryEscape(`"/api/notes"`)+"&scope="+st.Scope, h.Search)
	var page service.SearchPage
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &page) != nil || len(page.Items) != 1 {
		t.Fatal(r.Code, r.Body.String())
	}
	for _, suffix := range []string{"&limit=0", "&limit=101", "&limit=wat", "&cursor=bogus"} {
		r = request("/api/search?q=GET&scope="+st.Scope+suffix, h.Search)
		if r.Code == 200 {
			t.Fatal("bad parameter accepted", suffix)
		}
	}
	r = request("/api/search?q=GET&scope=other", h.Search)
	if r.Code != 409 {
		t.Fatal(r.Code, r.Body.String())
	}
	r = request("/api/search?q="+url.QueryEscape(`"bad`)+"&scope="+st.Scope, h.Search)
	if r.Code != 400 {
		t.Fatal(r.Code, r.Body.String())
	}
	r = request("/api/search/locate?q=GET&scope="+st.Scope+"&id=one.md", h.Locate)
	var located service.SearchLocation
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &located) != nil || located.Content != "GET /api/notes" || located.FirstMatch.From != 0 {
		t.Fatal(r.Code, r.Body.String())
	}
	r = request("/api/search/locate?q=GET&scope="+st.Scope+"&id=missing.md", h.Locate)
	if r.Code != 404 {
		t.Fatal(r.Code, r.Body.String())
	}
}

func TestSearchRoutesRespectMethodOriginAndSetup(t *testing.T) {
	for _, route := range []string{"/api/search", "/api/search/status", "/api/search/locate"} {
		mux := http.NewServeMux()
		RegisterSearchRoutes(mux, NewSearchHandler(nil), &gitRouteSetupState{})
		for _, check := range []struct {
			method, origin string
			code           int
		}{{"POST", "", 405}, {"GET", "https://evil.example", 403}, {"GET", "", 428}} {
			req := newLocalRouterRequest(check.method, route, nil)
			if check.origin != "" {
				req.Header.Set("Origin", check.origin)
			}
			r := httptest.NewRecorder()
			mux.ServeHTTP(r, req)
			if r.Code != check.code {
				t.Fatalf("%s %s => %d %s", check.method, route, r.Code, r.Body.String())
			}
		}
	}
}
