package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func decodePart(t *testing.T, p pageShotPart) image.Image {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(p.DataBase64)
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestCutPageShotKeepsEveryRow(t *testing.T) {
	t.Parallel()
	const height, offset = 2*pageShotPartHeight + 60, 7000
	src := image.NewNRGBA(image.Rect(0, 0, 8, height))
	at := func(y int) color.NRGBA { return color.NRGBA{uint8(y), uint8(y >> 8), 7, 255} }
	for y := 0; y < height; y++ {
		for x := 0; x < 8; x++ {
			src.SetNRGBA(x, y, at(y))
		}
	}
	for _, format := range []string{"png", "jpeg"} {
		parts, err := cutPageShot(src, offset, format, 85, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(parts) != 3 {
			t.Fatalf("%s: %d parts, want 3", format, len(parts))
		}
		next := offset
		for _, p := range parts {
			img := decodePart(t, p)
			if p.Y != next || img.Bounds().Dy() != p.Height || img.Bounds().Dx() != 8 {
				t.Errorf("%s: part y=%d height=%d picture %v, want y=%d", format, p.Y, p.Height, img.Bounds(), next)
			}
			for y := 0; format == "png" && y < p.Height; y++ {
				if got := color.NRGBAModel.Convert(img.At(3, y)); got != at(p.Y-offset+y) {
					t.Fatalf("row %d of the part at %d = %v", y, p.Y, got)
				}
			}
			next += p.Height
		}
		if next != offset+height {
			t.Errorf("%s: parts end at %d, want %d", format, next, offset+height)
		}
	}
}

func TestShrunkPictures(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 1920, 1500))
	if shrinkToWidth(src, 1920) != image.Image(src) || shrinkToWidth(src, 0) != image.Image(src) {
		t.Error("a picture that fits was redrawn")
	}
	parts, err := cutPageShot(src, 0, "jpeg", 85, 1280)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 || parts[1].Y != pageShotPartHeight || parts[1].Height != 100 {
		t.Fatalf("parts are not in page pixels: %d parts, last y=%d height=%d", len(parts), parts[1].Y, parts[1].Height)
	}
	if got := decodePart(t, parts[0]).Bounds().Size(); got != image.Pt(1280, 933) {
		t.Errorf("first part is %v, want 1280x933", got)
	}

	defer setShotScale(1)
	setShotScale(1.5)
	for _, c := range [][4]int{{0, 0, 0, 0}, {1279, 719, 1919, 1079}, {640, 100, 960, 150}, {-1, 5, -1, 8}} {
		if x, y := pointOnPage(c[0], c[1]); x != c[2] || y != c[3] {
			t.Errorf("point %d,%d is %d,%d on the page, want %d,%d", c[0], c[1], x, y, c[2], c[3])
		}
	}
	setShotScale(1)
	if x, y := pointOnPage(-1, 700); x != -1 || y != 700 {
		t.Errorf("a full-size picture moved the point to %d,%d", x, y)
	}
}

// A picture of an unwatched page holds the capture gate open, and two at once
// release it only when both are done.
func TestCaptureGateHeldByScreenshot(t *testing.T) {
	runner, streamer := net.Pipe()
	defer runner.Close()
	tabMu.Lock()
	ctrlConn = streamer
	tabMu.Unlock()
	defer func() {
		tabMu.Lock()
		if ctrlConn == streamer {
			ctrlConn = nil
		}
		tabMu.Unlock()
	}()
	captureMu.Lock()
	captureOn = false
	captureMu.Unlock()

	cmds := make(chan map[string]any, 8)
	go func() {
		dec := json.NewDecoder(runner)
		for {
			var m map[string]any
			if dec.Decode(&m) != nil {
				return
			}
			cmds <- m
		}
	}()

	first, second := holdProducerCapture(), holdProducerCapture()
	if !awaitCaptureCmd(t, cmds) {
		t.Fatal("a held page was paused")
	}
	first()
	select {
	case m := <-cmds:
		t.Fatalf("sent %v while a screenshot is still being taken", m)
	case <-time.After(50 * time.Millisecond):
	}
	second()
	if awaitCaptureCmd(t, cmds) {
		t.Fatal("the page was left drawing after the last screenshot")
	}
}

// agentScreenshots runs inside TestSandboxAgentLoop: a long page with a fixed
// header, content that appears only once scrolled to, and a scroll position.
func agentScreenshots(t *testing.T, base string, eval func(string) string) {
	a := agentClient{t: t, base: base, eval: eval}
	// The site's own styles would change the rows' height and colour.
	eval(`(() => {
		document.querySelectorAll('style,link').forEach((el) => el.remove());
		document.body.innerHTML = '';
		document.body.style.cssText = 'margin:0;padding:0';
		document.documentElement.style.scrollBehavior = 'smooth';
		const add = (css) => { const d = document.createElement('div'); d.style.cssText = css; document.body.append(d); return d; };
		add('position:fixed;top:0;left:0;right:0;height:50px;background:rgb(200,0,0);z-index:9');
		const io = new IntersectionObserver((es) => es.forEach((e) => { if (e.isIntersecting) e.target.style.background = 'rgb(0,150,0)'; }));
		for (let i = 0; i < 90; i++) io.observe(add('height:100px;background:rgb(0,0,0)'));
		scrollTo({top: 3000, behavior: 'instant'});
		return 'ok';
	})()`)

	take := func(query string) pageShot {
		t.Helper()
		started := time.Now()
		code, out := a.call(http.MethodGet, "/screenshot?full_page=1"+query, "")
		var shot pageShot
		if code != http.StatusOK || json.Unmarshal([]byte(out), &shot) != nil {
			t.Fatalf("full page%s: %d %.200s", query, code, out)
		}
		t.Logf("full page%s: %d parts in %v", query, len(shot.Parts), time.Since(started).Round(time.Millisecond))
		return shot
	}
	is := func(img image.Image, y int, r, g uint32) bool {
		gotR, gotG, _, _ := img.At(100, y).RGBA()
		return gotR>>8 == r && gotG>>8 == g
	}

	shot := take("&format=png")
	const describe = `JSON.stringify({height: document.documentElement.scrollHeight, width: innerWidth, rows: document.body.children.length,
		row: document.body.children[1].getBoundingClientRect().height, body: document.body.getBoundingClientRect().height,
		top: document.body.getBoundingClientRect().top + scrollY, sheets: document.styleSheets.length})`
	if height := eval(`String(document.documentElement.scrollHeight)`); height != strconv.Itoa(shot.PageHeight) {
		t.Errorf("page_height %d, the page says %s", shot.PageHeight, height)
	}
	if shot.PageHeight != 9000 || len(shot.Parts) != 5 || shot.NextOffset != 7000 || shot.InnerScroll {
		t.Fatalf("page %d high, %d parts, next %d, inner %v; want 9000, 5, 7000, false; page: %s", shot.PageHeight, len(shot.Parts), shot.NextOffset, shot.InnerScroll, eval(describe))
	}
	for i, p := range shot.Parts {
		img := decodePart(t, p)
		if header := is(img, 20, 200, 0); header != (i == 0) {
			t.Errorf("part %d shows the fixed header: %v", i, header)
		}
		for y := 60; y < p.Height; y += 100 {
			if !is(img, y, 0, 150) {
				t.Errorf("row %d of the page did not load on scroll", p.Y+y)
			}
		}
	}
	a.eventually("scroll position kept", `String(scrollY)`, "3000")

	rest := take("&format=png&offset=7000")
	if len(rest.Parts) != 2 || rest.Parts[0].Y != 7000 || rest.Parts[1].Height != 600 || rest.NextOffset != 0 {
		t.Errorf("rest of the page: %d parts, next %d", len(rest.Parts), rest.NextOffset)
	}
	if code, out := a.call(http.MethodGet, "/screenshot?full_page=1&offset=9000", ""); code != http.StatusBadRequest {
		t.Errorf("offset past the end: %d %.100s, want 400", code, out)
	}

	// A person gets one PNG.
	picture := func(query string) (image.Rectangle, string) {
		t.Helper()
		resp, err := http.Get(base + "/screenshot.png" + query)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		img, format, err := image.Decode(resp.Body)
		if err != nil || format != "png" || resp.Header.Get("Content-Type") != "image/png" {
			t.Fatalf("screenshot.png%s: %d %s %v", query, resp.StatusCode, format, err)
		}
		return img.Bounds(), resp.Header.Get(screenshotNoteHeader)
	}
	if b, note := picture("?full_page=1"); b.Dy() != 9000 || note != "" {
		t.Errorf("whole page in one picture: %v, note %q", b, note)
	}
	if b, note := picture(""); strconv.Itoa(b.Dy()) != eval(`String(innerHeight)`) || note != "" {
		t.Errorf("visible part: %v, note %q", b, note)
	}
	a.eventually("scroll position kept", `String(scrollY)`, "3000")
	eval(`(() => { const d = document.createElement('div'); d.style.height = '15000px'; document.body.append(d); return 'ok'; })()`)
	if b, note := picture("?full_page=1"); b.Dy() != personShotMaxHeight || note != noteCut {
		t.Errorf("a very long page: %v, note %q", b, note)
	}

	eval(`(() => { document.body.innerHTML = '<div style="height:100vh;overflow:auto"><div style="height:4000px">app</div></div>'; return 'ok'; })()`)
	if shot := take(""); !shot.InnerScroll || len(shot.Parts) != 1 {
		t.Errorf("page scrolling inside an element: inner=%v parts=%d", shot.InnerScroll, len(shot.Parts))
	}

	if _, note := picture("?full_page=1"); note != noteInnerScroll {
		t.Errorf("page scrolling inside an element: note %q", note)
	}

	// An unwatched page is drawn once a second; a picture must not wait for that.
	started := time.Now()
	if code, _ := a.call(http.MethodGet, "/screenshot", ""); code != http.StatusOK {
		t.Errorf("plain screenshot: %d", code)
	}
	if took := time.Since(started); took > 1500*time.Millisecond {
		t.Errorf("plain screenshot of an unwatched page took %v", took)
	}
}
