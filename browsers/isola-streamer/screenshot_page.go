package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A full-page screenshot is cut into parts, because one picture of a long page
// is scaled down until its text cannot be read.
const (
	pageShotPartHeight = 1400
	pageShotMaxParts   = 5
	pageShotPrepare    = 8 * time.Second
	pageShotCapture    = 20 * time.Second
)

// pageShotMu keeps one full-page capture at a time: each one moves the page and
// holds a picture of several thousand rows in memory.
var pageShotMu sync.Mutex

// pageShotPrepareScript scrolls through the part of the page about to be
// captured, so content that loads on scroll is there, then goes to the top,
// where a sticky header is in its own place. It answers with where the page was.
const pageShotPrepareScript = `(async function(from, to, budget){
	var end = Date.now() + budget, root = document.scrollingElement || document.documentElement;
	var was = {url: location.href, x: scrollX, y: scrollY, inner: false};
	function pause(ms){ return new Promise(function(r){ setTimeout(r, ms); }); }
	function drawn(){ return Promise.race([pause(250), new Promise(function(r){ requestAnimationFrame(function(){ requestAnimationFrame(r); }); })]); }
	function go(y){ scrollTo({left: 0, top: y, behavior: 'instant'}); return drawn(); }
	for (var y = from; y < Math.min(to, root.scrollHeight) && Date.now() < end; y += Math.max(innerHeight, 200)) await go(y);
	function loading(){
		return Array.from(document.images).some(function(img){
			var r = img.getBoundingClientRect(), top = r.top + scrollY;
			return !img.complete && r.width > 0 && top < to && top + r.height > from;
		});
	}
	while (Date.now() < end && loading()) await pause(100);
	await go(0);
	await pause(150);
	if (root.scrollHeight <= innerHeight + 1) {
		was.inner = Array.from(document.querySelectorAll('body *')).some(function(el){
			return el.clientHeight > innerHeight / 2 && el.clientWidth > innerWidth / 2 &&
				el.scrollHeight > el.clientHeight + 50 && /auto|scroll/.test(getComputedStyle(el).overflowY);
		});
	}
	return JSON.stringify(was);
})(%d, %d, %d)`

const pageShotRestoreScript = `(function(url, x, y){
	if (location.href === url) scrollTo({left: x, top: y, behavior: 'instant'});
	return '';
})(%s, %g, %g)`

type pageShotPart struct {
	Y          int    `json:"y"`
	Height     int    `json:"height"`
	DataBase64 string `json:"data_base64"`
}

type pageShot struct {
	Format     string         `json:"format"`
	MIME       string         `json:"mime"`
	Width      int            `json:"width"`
	PageHeight int            `json:"page_height"`
	Parts      []pageShotPart `json:"parts"`
	// NextOffset is where the next call continues; 0 means the page ends here.
	NextOffset int `json:"next_offset,omitempty"`
	// InnerScroll reports a page that scrolls inside one of its elements, whose
	// hidden rows are not in the picture.
	InnerScroll bool `json:"inner_scroll,omitempty"`
}

type pageOffsetError struct{ offset, height int }

func (e pageOffsetError) Error() string {
	return fmt.Sprintf("offset %d is past the end of the page, which is %d pixels high", e.offset, e.height)
}

// fullPageScreenshot answers GET /screenshot?full_page=1&offset=N.
func fullPageScreenshot(w http.ResponseWriter, r *http.Request, format string, quality int) {
	offset := 0
	if v := strings.TrimSpace(r.URL.Query().Get("offset")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			http.Error(w, "invalid offset", http.StatusBadRequest)
			return
		}
		offset = n
	}
	pageShotMu.Lock()
	defer pageShotMu.Unlock()
	if r.Context().Err() != nil { // the caller gave up while waiting its turn
		return
	}
	shot, err := capturePage(offset, format, quality)
	if err != nil {
		var past pageOffsetError
		if errors.As(err, &past) {
			http.Error(w, past.Error(), http.StatusBadRequest)
			return
		}
		writeScreenshotError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(shot)
}

func capturePage(offset int, format string, quality int) (*pageShot, error) {
	grab, err := grabPage(offset, pageShotPartHeight*pageShotMaxParts)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(grab.png))
	if err != nil {
		return nil, fmt.Errorf("decode page picture: %w", err)
	}
	parts, err := cutPageShot(img, offset, format, quality)
	if err != nil {
		return nil, err
	}
	shot := &pageShot{
		Format: format, MIME: "image/" + format, Width: img.Bounds().Dx(),
		PageHeight: grab.pageHeight, Parts: parts, InnerScroll: grab.innerScroll,
	}
	if grab.end < grab.pageHeight {
		shot.NextOffset = grab.end
	}
	return shot, nil
}

// pageGrab is one picture of the page from an offset down to end.
type pageGrab struct {
	png             []byte
	pageHeight, end int
	innerScroll     bool
}

// grabPage captures up to span rows of the page and puts the page back where it
// was. The caller holds pageShotMu.
func grabPage(offset, span int) (*pageGrab, error) {
	client := cdpClient
	if client == nil || !client.Available() {
		return nil, errCDPUnavailable
	}

	// A page that breaks the script is still captured as it stands.
	var was struct {
		URL   string  `json:"url"`
		X     float64 `json:"x"`
		Y     float64 `json:"y"`
		Inner bool    `json:"inner"`
	}
	raw, err := client.evaluateStringAwaitTimeout(
		fmt.Sprintf(pageShotPrepareScript, offset, offset+span, pageShotPrepare.Milliseconds()), pageShotPrepare+3*time.Second)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &was)
	}
	if err != nil {
		log.Printf("screenshot: prepare page: %v", err)
	} else {
		defer func() {
			if _, err := client.evaluateString(fmt.Sprintf(pageShotRestoreScript, mustJSON(was.URL), was.X, was.Y)); err != nil {
				log.Printf("screenshot: restore scroll: %v", err)
			}
		}()
	}

	width, height, err := pageSize(client)
	if err != nil {
		return nil, err
	}
	if offset >= height {
		return nil, pageOffsetError{offset, height}
	}
	rows := min(span, height-offset)
	res, err := client.callWithResult("Page.captureScreenshot", map[string]interface{}{
		"format":                "png",
		"fromSurface":           true,
		"captureBeyondViewport": true,
		"clip":                  map[string]interface{}{"x": 0, "y": offset, "width": width, "height": rows, "scale": 1},
	}, pageShotCapture)
	if err != nil {
		return nil, err
	}
	var data struct {
		Data []byte `json:"data"`
	}
	if err := json.Unmarshal(res, &data); err != nil {
		return nil, err
	}
	return &pageGrab{png: data.Data, pageHeight: height, end: offset + rows, innerScroll: was.Inner}, nil
}

// personShotMaxHeight bounds a picture for a person, which stays in one piece.
// It is the tallest one this keeps in memory: 1920 pixels wide, about 150 MB.
const personShotMaxHeight = 20000

// Values of screenshotNoteHeader: why a whole-page picture is not all there.
const (
	screenshotNoteHeader = "X-Isola-Screenshot-Note"
	noteCut              = "cut"
	noteInnerScroll      = "inner_scroll"
)

// screenshotPNGHandler answers GET /screenshot.png with one PNG, for the viewer:
// the visible part, or with full_page=1 the whole page.
func screenshotPNGHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	defer holdProducerCapture()()

	var picture []byte
	if r.URL.Query().Get("full_page") == "1" {
		pageShotMu.Lock()
		defer pageShotMu.Unlock()
		if r.Context().Err() != nil {
			return
		}
		grab, err := grabPage(0, personShotMaxHeight)
		if err != nil {
			writeScreenshotError(w, err)
			return
		}
		switch {
		case grab.end < grab.pageHeight:
			w.Header().Set(screenshotNoteHeader, noteCut)
		case grab.innerScroll:
			w.Header().Set(screenshotNoteHeader, noteInnerScroll)
		}
		picture = grab.png
	} else {
		raw, err := captureScreenshotWithRetry(map[string]interface{}{
			"format": "png", "fromSurface": true, "captureBeyondViewport": false,
		}, screenshotRetryBudget)
		var parsed struct {
			Data []byte `json:"data"`
		}
		if err == nil {
			err = json.Unmarshal(raw, &parsed)
		}
		if err == nil && len(parsed.Data) == 0 {
			err = errors.New("empty picture")
		}
		if err != nil {
			writeScreenshotError(w, err)
			return
		}
		picture = parsed.Data
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(len(picture)))
	_, _ = w.Write(picture)
}

// pageSize is the visible width, without the scrollbar, and the full height.
func pageSize(client *CDPClient) (width, height int, err error) {
	raw, err := client.callWithResult("Page.getLayoutMetrics", nil, 5*time.Second)
	if err != nil {
		return 0, 0, err
	}
	var m struct {
		Viewport struct {
			Width  int `json:"clientWidth"`
			Height int `json:"clientHeight"`
		} `json:"cssLayoutViewport"`
		Content struct {
			Height float64 `json:"height"`
		} `json:"cssContentSize"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return 0, 0, err
	}
	if m.Viewport.Width <= 0 || m.Viewport.Height <= 0 {
		return 0, 0, errors.New("the page has no size")
	}
	return m.Viewport.Width, max(int(m.Content.Height), m.Viewport.Height), nil
}

// cutPageShot encodes the picture in parts of pageShotPartHeight, top to bottom.
// offset is where the picture starts on the page.
func cutPageShot(img image.Image, offset int, format string, quality int) ([]pageShotPart, error) {
	b := img.Bounds()
	var parts []pageShotPart
	for top := b.Min.Y; top < b.Max.Y; top += pageShotPartHeight {
		rect := image.Rect(b.Min.X, top, b.Max.X, min(top+pageShotPartHeight, b.Max.Y))
		part := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
		draw.Draw(part, part.Bounds(), img, rect.Min, draw.Src)
		var buf bytes.Buffer
		var err error
		if format == "jpeg" {
			err = jpeg.Encode(&buf, part, &jpeg.Options{Quality: quality})
		} else {
			err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, part)
		}
		if err != nil {
			return nil, err
		}
		parts = append(parts, pageShotPart{
			Y: offset + top - b.Min.Y, Height: rect.Dy(),
			DataBase64: base64.StdEncoding.EncodeToString(buf.Bytes()),
		})
	}
	return parts, nil
}
