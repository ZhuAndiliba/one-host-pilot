package ohpd

import (
	"net/http"
	"strconv"

	"one-host-pilot/backend/internal/onepanel"
)

func (s *Server) registerOnePanelHistoryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+onePanelHostPath+"/websites/{websiteID}/logs", s.handleOnePanelWebsiteLog)
	mux.HandleFunc("GET "+onePanelHostPath+"/website-backups", onePanelHistoryPage(s, func(c *onepanel.Client, r *http.Request, page int) (onepanel.Page[onepanel.BackupRecord], error) {
		query := r.URL.Query()
		return c.ListWebsiteBackups(r.Context(), query.Get("primaryDomain"), query.Get("alias"), page)
	}))
	mux.HandleFunc("GET "+onePanelHostPath+"/cronjobs", onePanelHistoryPage(s, func(c *onepanel.Client, r *http.Request, page int) (onepanel.Page[onepanel.Cronjob], error) {
		return c.ListCronjobs(r.Context(), page)
	}))
	mux.HandleFunc("GET "+onePanelHostPath+"/cronjobs/{jobID}/runs", onePanelHistoryPage(s, func(c *onepanel.Client, r *http.Request, page int) (onepanel.Page[onepanel.CronjobRun], error) {
		jobID, err := strconv.ParseUint(r.PathValue("jobID"), 10, 63)
		if err != nil {
			return onepanel.Page[onepanel.CronjobRun]{}, onepanel.ErrQuery
		}
		return c.ListCronjobRuns(r.Context(), jobID, page)
	}))
	mux.HandleFunc("GET "+onePanelHostPath+"/cronjobs/{jobID}/backups", onePanelHistoryPage(s, func(c *onepanel.Client, r *http.Request, page int) (onepanel.Page[onepanel.BackupRecord], error) {
		jobID, err := strconv.ParseUint(r.PathValue("jobID"), 10, 63)
		if err != nil {
			return onepanel.Page[onepanel.BackupRecord]{}, onepanel.ErrQuery
		}
		return c.ListCronjobBackups(r.Context(), jobID, page)
	}))
}

func onePanelHistoryPage[T any](s *Server, load func(*onepanel.Client, *http.Request, int) (onepanel.Page[T], error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		session := s.onePanelSessionForHost(w, r)
		if session == nil {
			return
		}
		page, ok := onePanelRequestedPage(w, r)
		if !ok {
			return
		}
		result, err := load(session.client, r, page)
		if err != nil {
			writeOnePanelError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, onePanelScopedPage[T]{result, session.revision})
	}
}

func (s *Server) handleOnePanelWebsiteLog(w http.ResponseWriter, r *http.Request) {
	client := s.onePanelClientForHost(w, r)
	if client == nil {
		return
	}
	websiteID, err := strconv.ParseUint(r.PathValue("websiteID"), 10, 64)
	if err != nil || websiteID == 0 {
		writeError(w, http.StatusBadRequest, "站点 ID 无效。")
		return
	}
	page, ok := onePanelRequestedPage(w, r)
	if !ok {
		return
	}
	result, err := client.ReadWebsiteLog(r.Context(), websiteID, r.URL.Query().Get("kind"), page)
	if err != nil {
		writeOnePanelError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}
