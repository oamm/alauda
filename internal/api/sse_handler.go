package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/company/service-registry/internal/storage"
	"google.golang.org/protobuf/encoding/protojson"
)

func registerEventSSE(mux *http.ServeMux, eventRepo *storage.EventRepository) {
	registerEventStream(mux, newEventFeed(eventRepo))
}

func registerEventStream(mux *http.ServeMux, feed *eventFeed) {
	mux.HandleFunc("/api/v1/events/watch", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		filters := storage.EventFilters{
			EnvironmentID: firstQueryValue(r, "environmentId", "environment_id"),
			ServiceID:     firstQueryValue(r, "serviceId", "service_id"),
			DeploymentID:  firstQueryValue(r, "deploymentId", "deployment_id"),
			InstanceID:    firstQueryValue(r, "instanceId", "instance_id"),
		}
		flusher.Flush()
		err := feed.watch(r.Context(), filters, r.Header.Get("Last-Event-ID"), r.URL.Query().Get("replay") == "true",
			func(item storage.StreamEvent) error {
				payload, err := protojson.Marshal(item.Event)
				if err != nil {
					return err
				}
				id := item.Event.GetId()
				if strings.ContainsAny(id, "\r\n\x00") {
					return errors.New("event ID cannot be used as a stream cursor")
				}
				if _, err = fmt.Fprintf(w, "id: %s\nevent: registry-event\ndata: %s\n\n", id, payload); err != nil {
					return err
				}
				flusher.Flush()
				return nil
			})
		if errors.Is(err, sql.ErrNoRows) && r.Context().Err() == nil {
			fmt.Fprint(w, "id:\nevent: stream-reset\ndata: {}\n\n")
			flusher.Flush()
		}
	})
}

func firstQueryValue(r *http.Request, names ...string) string {
	for _, name := range names {
		if value := r.URL.Query().Get(name); value != "" {
			return value
		}
	}
	return ""
}
