package api

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// screenshotTimeout covers scrolling through a long page and one capture; it
// stays above the streamer's own limits for those steps.
const screenshotTimeout = 45 * time.Second

// GetScreenshot handles GET /api/sessions/{id}/screenshot.png: a PNG of the
// visible part of the active tab, or of the whole page with full_page=1.
func (h *Handler) GetScreenshot(w http.ResponseWriter, r *http.Request) {
	session, ok := h.ownedActiveSession(w, r)
	if !ok {
		return
	}
	addr, ok := h.sessionContainerAddr(w, r, session)
	if !ok {
		return
	}
	upstream := "http://" + addr + "/screenshot.png"
	if r.URL.Query().Get("full_page") == "1" {
		upstream += "?full_page=1"
	}
	ctx, cancel := context.WithTimeout(r.Context(), screenshotTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, upstream, nil)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	// The capture may outlast the server's write timeout.
	deadline := time.Now().Add(screenshotTimeout + 30*time.Second)
	if err := http.NewResponseController(w).SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		log.Printf("screenshot: extend write deadline: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("screenshot: streamer request: %v", err)
		respondError(w, http.StatusBadGateway, "screenshot_failed")
		return
	}
	defer resp.Body.Close()
	// An image without this route answers with something else.
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" {
		reason, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		log.Printf("screenshot: streamer returned %d: %s", resp.StatusCode, strings.TrimSpace(string(reason)))
		respondError(w, http.StatusBadGateway, "screenshot_failed")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	// With the length known, a client can tell a cut transfer from a full one.
	for _, name := range []string{"Content-Length", "X-Isola-Screenshot-Note"} {
		if v := resp.Header.Get(name); v != "" {
			w.Header().Set(name, v)
		}
	}
	setSensitiveNoStore(w)
	if _, err := io.Copy(w, resp.Body); err != nil {
		log.Printf("screenshot: copy body: %v", err)
	}
}
