package api

import (
	"net/http"

	"github.com/company/service-registry/internal/storage"
)

const operationalPath = settingsAPI + "/operational"

func registerOperationalSettings(mux *http.ServeMux, settings *storage.OperationalSettings) {
	mux.HandleFunc("GET "+operationalPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		view := settings.View()
		view.CanEdit = false
		writeJSON(w, 200, view)
	})
}
