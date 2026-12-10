package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/storage"
)

func executionRequestError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, storage.ErrMonitorNotSynchronized):
		publicError(w, 409, "AgentMonitorNotSynchronized", err.Error(), nil)
	case errors.Is(err, storage.ErrAgentQueueFull):
		publicError(w, 429, "AgentQueueFull", err.Error(), nil)
	default:
		return false
	}
	return true
}

func allowAgentPoll(w http.ResponseWriter, r *http.Request, db *storage.Database, id, access string, schedule bool) bool {
	err := db.AcquireAgentPoll(r.Context(), id, access, schedule)
	if errors.Is(err, sql.ErrNoRows) {
		w.Header().Set("Retry-After", "2")
		http.Error(w, "AgentPollTooFrequent", http.StatusTooManyRequests)
		return false
	}
	return !adminError(w, err)
}

func registerExecutionRequests(manage func(string, http.HandlerFunc), db *storage.Database) {
	manage("GET "+agentsAPI+"/{id}/monitors", func(w http.ResponseWriter, r *http.Request) {
		rows, err := db.AgentMonitorSynchronization(r.Context(), r.PathValue("id"))
		if !adminError(w, err) {
			writeJSON(w, 200, rows)
		}
	})
	manage("PUT "+agentsAPI+"/{id}/runtime", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			RequestPollSeconds int `json:"requestPollSeconds"`
		}
		if agentBody(w, r, &input) && !adminError(w, db.SetAgentRequestPoll(r.Context(), adminActor(r), r.PathValue("id"), input.RequestPollSeconds)) {
			w.WriteHeader(204)
		}
	})
	queue := settingsAPI + "/execution-requests"
	manage("GET "+queue, func(w http.ResponseWriter, r *http.Request) {
		size, offset, ok := adminPage(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		filter := storage.ExecutionRequestFilter{Agent: q.Get("agent"), Environment: q.Get("environment"), Search: q.Get("search"),
			Status: q.Get("status"), Limit: size + 1, Offset: offset}
		for _, bound := range []struct {
			name  string
			value *int64
		}{{"from", &filter.From}, {"to", &filter.To}} {
			if raw := q.Get(bound.name); raw != "" {
				value, err := strconv.ParseInt(raw, 10, 64)
				if err != nil || value <= 0 {
					adminError(w, storage.ErrAdminInvalid)
					return
				}
				*bound.value = value
			}
		}
		if len(filter.Search) > 128 || len(filter.Status) > 24 || filter.From > filter.To && filter.To != 0 {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		rows, err := db.ExecutionRequests(r.Context(), filter)
		if adminError(w, err) {
			return
		}
		next := ""
		if len(rows) > size {
			rows = rows[:size]
			next = strconv.Itoa(offset + size)
		}
		countsFilter := filter
		countsFilter.Status = ""
		counts, err := db.ExecutionRequestCounts(r.Context(), countsFilter)
		if !adminError(w, err) {
			writeJSON(w, 200, map[string]any{"items": rows, "nextPageToken": next, "counts": counts})
		}
	})
	manage("GET "+queue+"/{request}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("request")
		if !agentwire.ID(id) {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		rows, err := db.ExecutionRequests(r.Context(), storage.ExecutionRequestFilter{ID: id, Limit: 1})
		if err == nil && len(rows) == 0 {
			err = sql.ErrNoRows
		}
		if !adminError(w, err) {
			writeJSON(w, 200, rows[0])
		}
	})
	manage("POST "+queue+"/{request}/cancel", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("request")
		if !agentwire.ID(id) {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		if !adminError(w, db.CancelExecutionRequest(r.Context(), adminActor(r), id)) {
			w.WriteHeader(204)
		}
	})
}
