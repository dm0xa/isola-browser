package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/dm0xa/isola-browser/backend/pkg/config"
	"github.com/dm0xa/isola-browser/backend/pkg/models"
	"github.com/dm0xa/isola-browser/backend/pkg/orchestrator"
)

// TestCreateSessionMode pins that hostile stays the default, that a limit is
// never silently dropped, and that the stored session says what was asked for.
func TestCreateSessionMode(t *testing.T) {
	for _, tc := range []struct {
		name      string
		req       models.CreateSessionRequest
		wantCode  string
		wantMode  string
		wantSites []string
	}{
		{name: "default", req: models.CreateSessionRequest{}},
		{name: "hostile by name", req: models.CreateSessionRequest{Mode: "hostile"}},
		{name: "restricted", req: models.CreateSessionRequest{Mode: "restricted"}, wantMode: "restricted"},
		{name: "former name", req: models.CreateSessionRequest{Mode: "everyday"}, wantCode: "invalid_mode"},
		{
			name:     "restricted with sites",
			req:      models.CreateSessionRequest{Mode: "restricted", AllowedSites: []string{"Example.com", "shop.test"}},
			wantMode: "restricted", wantSites: []string{"example.com", "shop.test"},
		},
		{name: "unknown mode", req: models.CreateSessionRequest{Mode: "Restricted"}, wantCode: "invalid_mode"},
		{name: "sites without restricted", req: models.CreateSessionRequest{AllowedSites: []string{"example.com"}}, wantCode: "invalid_allowed_sites"},
		{name: "bad site", req: models.CreateSessionRequest{Mode: "restricted", AllowedSites: []string{"*.com"}}, wantCode: "invalid_allowed_sites"},
		{name: "url elsewhere", req: models.CreateSessionRequest{Mode: "restricted", AllowedSites: []string{"shop.test"}}, wantCode: "url_outside_allowed_sites"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, st := newCapacityTestHandler(t, &config.Config{
				BrowserType:          "chromium",
				Browsers:             map[string]config.BrowserEntry{"chromium": {Enabled: true}},
				DisableURLValidation: true,
			})
			tc.req.URL = "https://www.example.com"
			body, _ := json.Marshal(tc.req)
			w := httptest.NewRecorder()
			h.CreateSession(w, httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(body)))

			if tc.wantCode != "" {
				var resp models.ErrorResponse
				_ = json.Unmarshal(w.Body.Bytes(), &resp)
				if w.Code != http.StatusBadRequest || resp.Error.Code != tc.wantCode || resp.Error.Message == tc.wantCode {
					t.Fatalf("got %d %s, want 400 %s with a message", w.Code, w.Body, tc.wantCode)
				}
				return
			}
			var resp models.CreateSessionResponse
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != http.StatusAccepted {
				t.Fatalf("got %d %s", w.Code, w.Body)
			}
			sess, err := st.GetSession(context.Background(), uuid.MustParse(resp.ID))
			if err != nil {
				t.Fatal(err)
			}
			if sess.Mode != tc.wantMode || len(sess.AllowedSites) != len(tc.wantSites) ||
				(len(tc.wantSites) > 0 && !reflect.DeepEqual(sess.AllowedSites, tc.wantSites)) {
				t.Errorf("stored mode %q sites %v, want %q %v", sess.Mode, sess.AllowedSites, tc.wantMode, tc.wantSites)
			}
		})
	}
}

func TestSessionCreateErrorCodeModeUnsupported(t *testing.T) {
	if got := sessionCreateErrorCode(orchestrator.ErrModeUnsupported); got != "mode_unsupported" {
		t.Errorf("code = %q", got)
	}
}
