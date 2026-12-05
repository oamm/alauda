package api

import "net/http"

func (a secretAdmin) providerUsages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rows, err := a.db.Query(r.Context(), `SELECT DISTINCT b.check_id FROM secret_references r JOIN health_secret_bindings b ON b.credential_id=r.id OR b.username_id=r.id WHERE r.provider_id=? ORDER BY b.check_id`, id)
	if adminError(w, err) {
		return
	}
	defer rows.Close()
	items := []string{}
	for rows.Next() {
		var check string
		if err = rows.Scan(&check); adminError(w, err) {
			return
		}
		items = append(items, check)
	}
	if !adminError(w, rows.Err()) {
		writeJSON(w, 200, map[string]any{"items": items})
	}
}
