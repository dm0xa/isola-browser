package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFullPageScreenshot(t *testing.T) {
	t.Parallel()
	var query url.Values
	payload := map[string]any{
		"format": "jpeg", "mime": "image/jpeg", "width": 1265, "page_height": 9000,
		"parts": []map[string]any{
			{"y": 1400, "height": 1400, "data_base64": tinyPNGBase64},
			{"y": 2800, "height": 1400, "data_base64": tinyPNGBase64},
		},
		"next_offset": 4200, "inner_scroll": true,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		_ = json.NewEncoder(w).Encode(payload)
	}))
	t.Cleanup(srv.Close)
	id := uuid.New().String()
	svc := newStreamerService(t, id, srv.Listener.Addr().String())

	res, _, err := svc.toolScreenshot(context.Background(), nil, &screenshotParams{SessionID: id, FullPage: true, Offset: 1400})
	if err != nil {
		t.Fatal(err)
	}
	if got := query.Encode(); got != "format=jpeg&full_page=1&max_width=1280&offset=1400" {
		t.Errorf("streamer query = %s", got)
	}
	if len(res.Content) != 3 {
		t.Fatalf("%d content blocks, want the text and 2 images", len(res.Content))
	}
	for _, c := range res.Content[1:] {
		if img, ok := c.(*mcp.ImageContent); !ok || img.MIMEType != "image/jpeg" || len(img.Data) == 0 {
			t.Errorf("block = %+v, want a jpeg", c)
		}
	}
	text := textOf(res)
	for _, want := range []string{`"page_height":9000`, `"y":2800`, "4800 pixels left; continue with offset=4200", "scrolls inside"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q: %s", want, text)
		}
	}
	if strings.Contains(text, tinyPNGBase64) {
		t.Error("the text block repeats the picture")
	}

	// An older sandbox image answers with one plain picture.
	payload = map[string]any{"format": "jpeg", "width": 1280, "height": 720, "data_base64": tinyPNGBase64}
	if _, _, err := svc.toolScreenshot(context.Background(), nil, &screenshotParams{SessionID: id, FullPage: true}); err == nil || !strings.Contains(err.Error(), "does not support full_page") {
		t.Errorf("old image: err = %v", err)
	}
	if _, _, err := svc.toolScreenshot(context.Background(), nil, &screenshotParams{SessionID: id, Offset: 10}); err == nil {
		t.Error("offset without full_page was accepted")
	}
}
