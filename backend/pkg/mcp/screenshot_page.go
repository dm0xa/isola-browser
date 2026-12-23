package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// fullPageTimeout covers scrolling through the page, loading its images and
	// one capture; it stays above the streamer's own limits for those steps.
	fullPageTimeout = 45 * time.Second
	// fullPageMaxBytes leaves room for five JPEGs; five PNGs of a page full of
	// photographs can exceed it.
	fullPageMaxBytes = 16 << 20
)

// fullPageResponse is the streamer's /screenshot?full_page=1 payload.
type fullPageResponse struct {
	Format     string `json:"format"`
	MIME       string `json:"mime"`
	Width      int    `json:"width"`
	PageHeight int    `json:"page_height"`
	Parts      []struct {
		Y      int    `json:"y"`
		Height int    `json:"height"`
		Data   []byte `json:"data_base64"`
	} `json:"parts"`
	NextOffset  int  `json:"next_offset"`
	InnerScroll bool `json:"inner_scroll"`
}

func (s *Service) fullPageScreenshot(ctx context.Context, p *screenshotParams) (*mcp.CallToolResult, any, error) {
	if p.Offset < 0 {
		return nil, nil, fmt.Errorf("offset must not be negative")
	}
	// It scrolls the page, which a guest may do only as it may click or type.
	if err := s.requireAct(ctx, p.SessionID); err != nil {
		if errors.Is(err, errLookOnly) {
			return nil, nil, fmt.Errorf("full_page scrolls the person's page, and %w. A plain screenshot is allowed", err)
		}
		return nil, nil, err
	}
	format := strings.ToLower(strings.TrimSpace(p.Format))
	if format == "" {
		format = "jpeg"
	}
	q := url.Values{"full_page": {"1"}, "format": {format}}
	if p.Offset > 0 {
		q.Set("offset", strconv.Itoa(p.Offset))
	}
	if p.Quality > 0 {
		q.Set("quality", strconv.Itoa(p.Quality))
	}
	if !p.FullSize {
		q.Set("max_width", screenshotMaxWidth)
	}
	body, _, err := s.streamerGETLimited(ctx, p.SessionID, "/screenshot?"+q.Encode(), fullPageTimeout, fullPageMaxBytes)
	if errors.Is(err, ErrResponseTooLarge) {
		return nil, nil, fmt.Errorf("the images are over %s; retry with format=jpeg or a lower quality", byteLimitLabel(fullPageMaxBytes))
	}
	if err != nil {
		return nil, nil, err
	}
	var shot fullPageResponse
	if err := json.Unmarshal(body, &shot); err != nil {
		return nil, nil, fmt.Errorf("screenshot: unexpected streamer payload: %w", err)
	}
	if len(shot.Parts) == 0 {
		// An older sandbox image ignores full_page and answers with one picture.
		return nil, nil, fmt.Errorf("this session's sandbox image does not support full_page; use scroll and a plain screenshot, or ask the person to update the image")
	}

	parts := make([]map[string]int, 0, len(shot.Parts))
	images := make([]mcp.Content, 0, len(shot.Parts))
	for _, part := range shot.Parts {
		if len(part.Data) == 0 {
			return nil, nil, fmt.Errorf("screenshot: streamer returned no image data")
		}
		parts = append(parts, map[string]int{"y": part.Y, "height": part.Height, "bytes": len(part.Data)})
		images = append(images, &mcp.ImageContent{MIMEType: shot.MIME, Data: part.Data})
	}
	meta, err := json.Marshal(map[string]any{
		"format":      shot.Format,
		"mime":        shot.MIME,
		"width":       shot.Width,
		"page_height": shot.PageHeight,
		"parts":       parts,
	})
	if err != nil {
		return nil, nil, err
	}
	var text strings.Builder
	text.Write(meta)
	text.WriteString("\nThe images follow from top to bottom. Their positions are on the page, not in the window: click by ref, not by a point read off them.")
	if shot.NextOffset > 0 {
		fmt.Fprintf(&text, "\n%d pixels left; continue with offset=%d", shot.PageHeight-shot.NextOffset, shot.NextOffset)
	}
	if shot.InnerScroll {
		text.WriteString("\nThis page scrolls inside one of its elements, so the images show only what is visible now. Use scroll and a plain screenshot to see the rest.")
	}
	return &mcp.CallToolResult{
		Content: append([]mcp.Content{&mcp.TextContent{Text: text.String()}}, images...),
	}, nil, nil
}
