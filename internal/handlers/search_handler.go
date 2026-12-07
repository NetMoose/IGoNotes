package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	searchquery "IGoNotes/internal/search"
	"IGoNotes/internal/service"
)

type SearchHandler struct{ search *service.SearchService }

func NewSearchHandler(s *service.SearchService) *SearchHandler { return &SearchHandler{s} }
func (h *SearchHandler) Status(w http.ResponseWriter, r *http.Request) {
	searchJSON(w, h.search.Status())
}
func (h *SearchHandler) Search(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw, ok := r.URL.Query()["limit"]; ok {
		var err error
		if len(raw) != 1 {
			searchHTTPError(w, &service.SearchError{Code: "search_invalid_query"})
			return
		}
		limit, err = strconv.Atoi(raw[0])
		if err != nil || limit < 1 || limit > 100 {
			searchHTTPError(w, &service.SearchError{Code: "search_invalid_query"})
			return
		}
	}
	q := r.URL.Query()
	if len(q.Get("cursor")) > 12000 || len(q.Get("scope")) > 128 {
		searchHTTPError(w, &service.SearchError{Code: "search_invalid_query"})
		return
	}
	page, err := h.search.Search(r.Context(), q.Get("q"), q.Get("scope"), q.Get("cursor"), limit)
	if err != nil {
		searchHTTPError(w, err)
		return
	}
	searchJSON(w, page)
}
func (h *SearchHandler) Locate(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if len(q.Get("scope")) > 128 || len(q.Get("id")) > 4096 {
		searchHTTPError(w, &service.SearchError{Code: "search_invalid_query"})
		return
	}
	result, err := h.search.Locate(r.Context(), q.Get("q"), q.Get("scope"), q.Get("id"))
	if err != nil {
		searchHTTPError(w, err)
		return
	}
	searchJSON(w, result)
}
func searchJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(value)
}
func searchHTTPError(w http.ResponseWriter, err error) {
	code, status, message := "search_index_error", http.StatusInternalServerError, "Ошибка поиска. Обновите заметки и повторите поиск."
	var e *service.SearchError
	switch {
	case errors.Is(err, searchquery.ErrInvalidQuery):
		code, status, message = "search_invalid_query", 400, "Проверьте запрос: слова и буквальные подстроки в двойных кавычках."
	case errors.As(err, &e):
		code = e.Code
		status = 409
		message = "Поиск изменился или ещё не готов. Обновите результаты."
		if code == "search_invalid_query" {
			status = 400
			message = "Некорректные параметры поиска."
		}
		if code == "search_result_missing" {
			status = 404
			message = "Заметка больше не существует."
		}
		if code == "search_result_changed" {
			message = "Заметка изменилась и больше не совпадает с запросом."
		}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		code, status, message = "search_canceled", 408, "Поиск отменён или занял слишком много времени. Уточните запрос."
	}
	WriteAPIError(w, status, code, message, "")
}
func RegisterSearchRoutes(mux *http.ServeMux, h *SearchHandler, state SetupState) {
	for pattern, handler := range map[string]http.HandlerFunc{"/api/search": h.Search, "/api/search/status": h.Status, "/api/search/locate": h.Locate} {
		mux.Handle(pattern, RequireLocalOrigin(methods(map[string]http.Handler{http.MethodGet: RequireSetup(state, handler)})))
	}
	// Prevent unknown nested search URLs from falling through to the SPA.
	mux.Handle("/api/search/", RequireLocalOrigin(RequireSetup(state, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/search/") {
			WriteAPIError(w, 404, "not_found", "Not found", "")
		}
	}))))
}
