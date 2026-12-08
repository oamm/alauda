package api

import (
	"encoding/json"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/storage"
	"net/http/httptest"
	"testing"
)

func TestStatusDraftNeverPublishesOrPersists(t *testing.T) {
	f := newPublicFixture(t)
	ctx := t.Context()
	before, err := f.db.PublicStatusSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	draft := before
	draft.Title = "Unpublished draft title"
	draft.Groups = []storage.StatusPresentationGroup{}
	draft.Environments = []storage.StatusPublishedEnvironment{}
	raw, _ := json.Marshal(map[string]any{"settings": draft, "public": true})
	w := f.request("POST", statusSettingsPath+"/preview", string(raw))
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("draft preview failed", w.Code)
	}
	after, err := f.db.PublicStatusSettings(ctx)
	if err != nil || after.Revision != before.Revision || after.Title != before.Title {
		t.Fatal("preview persisted draft")
	}
	req := httptest.NewRequest("GET", publicStatusPath, nil)
	anonymous := httptest.NewRecorder()
	f.mux.ServeHTTP(anonymous, req)
	if anonymous.Code != 404 {
		t.Fatal("draft became public")
	}
	key, err := auth.NewRepository(f.db).CreateApplicationKey(ctx, auth.CreateApplicationKeyInput{Name: "health reader", Scopes: []auth.Scope{auth.ScopeHealthRead}})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{statusSettingsPath + "/catalog", statusSettingsPath + "/preview"} {
		req = httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+key.Secret)
		out := httptest.NewRecorder()
		f.mux.ServeHTTP(out, req)
		if out.Code != 403 {
			t.Fatal("machine identity read administrative draft", out.Code)
		}
	}
}
