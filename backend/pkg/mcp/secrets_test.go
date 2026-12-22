package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog/log"

	"github.com/dm0xa/isola-browser/backend/pkg/config"
)

const secretValue = `p&ss"wörd/12`

var shopSecret = config.NamedSecret{Name: "shop", Value: secretValue, Sites: []string{"shop.test"}}

// withSecretStreamer points the fixture's session at a streamer that records
// what it is sent.
func withSecretStreamer(t *testing.T, f handoverFixture) *[]string {
	t.Helper()
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.URL.Path+" "+string(body))
		if r.URL.Path == "/fill" {
			_, _ = w.Write([]byte(`{"results":[{"ref":"e1","field":{"value":"ada","length":3}}]}`))
		}
	}))
	t.Cleanup(srv.Close)
	_ = f.svc.deps.Cache.Set(f.ctx, sessionAddrKey(f.id), strings.TrimPrefix(srv.URL, "http://"), 0)
	f.svc.deps.Cfg.Secrets = []config.NamedSecret{shopSecret}
	return &got
}

func TestSecretByName(t *testing.T) {
	f := newHandoverFixture(t, config.ModeRestricted, []string{"shop.test"})
	got := withSecretStreamer(t, f)
	wantBody, _ := json.Marshal(map[string]any{"ref": "e2", "sites": []string{"shop.test"}, "value": secretValue})

	res, _, err := f.svc.toolType(f.ctx, nil, &typeParams{SessionID: f.id, Ref: "e2", Text: "{{shop}}"})
	if err != nil || strings.Contains(textOf(res), "ss\"w") {
		t.Fatalf("type: %v, %v", res, err)
	}
	if len(*got) != 1 || (*got)[0] != "/secret "+string(wantBody) {
		t.Errorf("sent %q", *got)
	}

	*got = nil
	res, _, err = f.svc.toolFillForm(f.ctx, nil, &fillFormParams{SessionID: f.id, Fields: []fillField{{"e2", "{{ shop }}"}, {"e1", "ada"}}})
	if err != nil || !strings.Contains(textOf(res), "e2 filled with {{shop}}") {
		t.Fatalf("fill_form: %v, %v", res, err)
	}
	if len(*got) != 2 || strings.Contains((*got)[0], "ss") || !strings.HasPrefix((*got)[1], "/secret ") {
		t.Errorf("sent %q, want the secret on its own route only", *got)
	}

	*got = nil
	for text, why := range map[string]string{"{{nope}}": "no secret is named", "x{{shop}}": "whole value"} {
		if _, _, err := f.svc.toolType(f.ctx, nil, &typeParams{SessionID: f.id, Ref: "e2", Text: text}); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", text, err)
		}
	}
	if _, _, err := f.svc.toolType(f.ctx, nil, &typeParams{SessionID: f.id, Text: "{{shop}}"}); err == nil {
		t.Error("a secret was typed without a field")
	}
	if len(*got) != 0 {
		t.Errorf("a refused secret reached the sandbox: %q", *got)
	}
}

func TestSecretNeedsLimits(t *testing.T) {
	for name, f := range map[string]handoverFixture{
		"hostile":  newHandoverFixture(t, "", nil),
		"no sites": newHandoverFixture(t, config.ModeRestricted, nil),
	} {
		got := withSecretStreamer(t, f)
		_, _, err := f.svc.toolType(f.ctx, nil, &typeParams{SessionID: f.id, Ref: "e2", Text: "{{shop}}"})
		if err == nil || !strings.Contains(err.Error(), "allowed_sites") || len(*got) != 0 {
			t.Errorf("%s: %v, sent %q", name, err, *got)
		}
	}
}

func TestUsableSecrets(t *testing.T) {
	svc := &Service{deps: Deps{Cfg: &config.Config{Secrets: []config.NamedSecret{shopSecret}}}}
	for _, tc := range []struct {
		mode  string
		sites []string
		want  int
	}{
		{config.ModeRestricted, []string{"other.test", "shop.test"}, 1},
		{config.ModeRestricted, []string{"login.shop.test"}, 1},
		{config.ModeRestricted, []string{"other.test"}, 0},
		{config.ModeRestricted, nil, 0},
		{"", nil, 0},
	} {
		got := svc.usableSecrets(tc.mode, tc.sites)
		if len(got) != tc.want || strings.Contains(fmt.Sprint(got), secretValue) {
			t.Errorf("%v: %v", tc, got)
		}
	}
}

// Whatever a page does with the value, no tool answer and no log line holds it.
func TestSecretIsMasked(t *testing.T) {
	inJSON, _ := json.Marshal(map[string]string{"v": secretValue})
	leak := strings.Join([]string{secretValue, string(inJSON), fmt.Sprintf("%q", secretValue), "?p=p%26ss%22w%C3%B6rd%2F12"}, "\n")

	var logs bytes.Buffer
	saved := log.Logger
	log.Logger = log.Output(&logs)
	t.Cleanup(func() { log.Logger = saved })

	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "leak"}, func(_ context.Context, _ *mcp.CallToolRequest, p *struct {
		Fail bool `json:"fail,omitempty"`
	}) (*mcp.CallToolResult, any, error) {
		if p.Fail {
			return nil, nil, fmt.Errorf("%s", leak)
		}
		return textResult(leak)
	})
	addMiddleware(server, &Service{}, &config.Config{Secrets: []config.NamedSecret{shopSecret}})

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	for _, fail := range []bool{false, true} {
		res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "leak", Arguments: map[string]any{"fail": fail}})
		if err != nil {
			t.Fatal(err)
		}
		if out := textOf(res); strings.Count(out, "{{shop}}") != 4 || strings.Contains(out, "rd") {
			t.Errorf("fail=%v: %s", fail, out)
		}
	}
	if strings.Contains(logs.String(), "wörd") || !strings.Contains(logs.String(), "tool_error") {
		t.Errorf("log: %s", logs.String())
	}
}
