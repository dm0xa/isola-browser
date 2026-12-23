package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
)

func screenshotHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "png"
	}
	if format != "png" && format != "jpeg" {
		http.Error(w, "format must be png or jpeg", http.StatusBadRequest)
		return
	}
	quality := 85
	if n, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("quality"))); err == nil && n >= 1 && n <= 100 {
		quality = n
	}

	// max_width shrinks wider pictures, which cost an agent more tokens.
	maxWidth := 0
	if v := strings.TrimSpace(r.URL.Query().Get("max_width")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < minShotWidth {
			http.Error(w, "invalid max_width", http.StatusBadRequest)
			return
		}
		maxWidth = n
	}

	// An unwatched page is drawn once a second, and a picture waits for up to
	// three of those frames.
	defer holdProducerCapture()()

	if r.URL.Query().Get("full_page") == "1" {
		fullPageScreenshot(w, r, format, quality, maxWidth)
		return
	}
	captureFormat := format
	if maxWidth > 0 {
		captureFormat = "png" // encoded once more below, so keep it lossless
	}
	params := map[string]interface{}{
		"format":                captureFormat,
		"fromSurface":           true,
		"captureBeyondViewport": false,
	}
	if captureFormat == "jpeg" {
		params["quality"] = quality
	}

	raw, err := captureScreenshotWithRetry(params, screenshotRetryBudget)
	if err != nil {
		writeScreenshotError(w, err)
		return
	}
	var parsed struct {
		Data []byte `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Data) == 0 {
		http.Error(w, "screenshot empty", http.StatusInternalServerError)
		return
	}

	width, height := currentCaptureSize()
	scale := 1.0
	if maxWidth > 0 {
		img, err := png.Decode(bytes.NewReader(parsed.Data))
		if err != nil {
			writeScreenshotError(w, fmt.Errorf("decode picture: %w", err))
			return
		}
		small := shrinkToWidth(img, maxWidth)
		if small != img || format != "png" {
			if parsed.Data, err = encodePicture(small, format, quality); err != nil {
				writeScreenshotError(w, err)
				return
			}
		}
		if small != img {
			width, height = small.Bounds().Dx(), small.Bounds().Dy()
			scale = float64(img.Bounds().Dx()) / float64(width)
		}
	}
	setShotScale(scale)
	mime := "image/png"
	if format == "jpeg" {
		mime = "image/jpeg"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"format":      format,
		"mime":        mime,
		"width":       width,
		"height":      height,
		"data_base64": parsed.Data,
	})
}

// minShotWidth keeps max_width from asking for a picture nobody can read.
const minShotWidth = 100

// shotScale is how many page pixels one pixel of the last screenshot covers.
// An agent reads click points off that picture.
var (
	shotScaleMu sync.Mutex
	shotScale   = 1.0
)

func setShotScale(scale float64) {
	shotScaleMu.Lock()
	shotScale = scale
	shotScaleMu.Unlock()
}

// pointOnPage turns a point of the last screenshot into one of the page area:
// the middle of the page pixels that the picture's pixel stands for.
func pointOnPage(x, y int) (int, int) {
	shotScaleMu.Lock()
	scale := shotScale
	shotScaleMu.Unlock()
	at := func(v int) int { return int(math.Floor((float64(v) + 0.5) * scale)) }
	return at(x), at(y)
}

// shrinkToWidth returns img itself when it is not wider than maxWidth.
func shrinkToWidth(img image.Image, maxWidth int) image.Image {
	b := img.Bounds()
	if maxWidth <= 0 || b.Dx() <= maxWidth {
		return img
	}
	height := max(int(math.Round(float64(b.Dy())*float64(maxWidth)/float64(b.Dx()))), 1)
	small := image.NewRGBA(image.Rect(0, 0, maxWidth, height))
	xdraw.CatmullRom.Scale(small, small.Bounds(), img, b, xdraw.Src, nil)
	return small
}

func encodePicture(img image.Image, format string, quality int) ([]byte, error) {
	var buf bytes.Buffer
	var err error
	if format == "jpeg" {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality})
	} else {
		err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img)
	}
	return buf.Bytes(), err
}

func writeScreenshotError(w http.ResponseWriter, err error) {
	log.Printf("screenshot: %v", err)
	if errors.Is(err, errCDPUnavailable) {
		http.Error(w, "cdp not available", http.StatusServiceUnavailable)
		return
	}
	http.Error(w, "screenshot failed", http.StatusInternalServerError)
}

func currentCaptureSize() (int, int) {
	currentMu.Lock()
	w, h := currentWidth, currentHeight
	currentMu.Unlock()
	if w > 0 && h > 0 {
		return w, h
	}
	return 1280, 720
}

// screenshotRetryBudget covers the gap while the CDP client re-attaches to the
// new page after a navigation. A screenshot taken in that window used to fail
// with the opaque "screenshot failed" and no hint to retry.
const screenshotRetryBudget = 4 * time.Second

var errCDPUnavailable = errors.New("cdp not available")

// captureScreenshotWithRetry waits out a CDP re-attach instead of failing the
// first attempt. Non-transient CDP errors (an unknown method, a bad parameter)
// return immediately.
func captureScreenshotWithRetry(params map[string]interface{}, budget time.Duration) ([]byte, error) {
	deadline := time.Now().Add(budget)
	var lastErr error = errCDPUnavailable
	for {
		client := cdpClient
		if client != nil && client.Available() {
			raw, err := client.callWithResult("Page.captureScreenshot", params, 15*time.Second)
			if err == nil {
				return raw, nil
			}
			lastErr = err
			if !retryableScreenshotError(err) {
				return nil, err
			}
		}
		if time.Now().After(deadline) {
			return nil, lastErr
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// retryableScreenshotError matches the connection-level failures a navigation's
// CDP re-attach produces.
func retryableScreenshotError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"connection closed",
		"cdp not connected",
		"broken pipe",
		"use of closed network connection",
		"websocket: close",
		"unexpected eof",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}
