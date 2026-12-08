package arctest_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yarlson/arc"
	"github.com/yarlson/arc/arctest"
)

type projectPage struct {
	ID    string            `json:"id"`
	Stats arc.Defer[string] `json:"stats"`
}

func TestRunLoaderCollectsDataDefersHeadersAndCookies(t *testing.T) {
	loader := func(ctx context.Context, w *arc.Responder, r *http.Request) (projectPage, error) {
		w.SetHeader("X-Test", "ok")
		w.SetCookie(&http.Cookie{Name: "theme", Value: "dark", Path: "/"})
		w.SetCacheControl(arc.CacheControl{Public: true, MaxAge: 30 * time.Second})
		return projectPage{
			ID: r.PathValue("id"),
			Stats: arc.Async(ctx, func(ctx context.Context) (string, error) {
				return "ready", nil
			}),
		}, nil
	}

	req := httptest.NewRequest("GET", "http://example.com/projects/42", nil)
	req.SetPathValue("id", "42")

	res := arctest.RunLoader(t, loader, req)
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if res.Data.ID != "42" {
		t.Fatalf("expected PathValue id=42, got %q", res.Data.ID)
	}
	if len(res.Defers) != 1 || !res.Defers[0].OK || string(res.Defers[0].Value) != `"ready"` {
		t.Fatalf("unexpected defers: %+v", res.Defers)
	}
	if res.Headers.Get("X-Test") != "ok" {
		t.Fatalf("expected X-Test=ok, got %q", res.Headers.Get("X-Test"))
	}
	if len(res.Cookies) != 1 || res.Cookies[0].Name != "theme" || res.Cookies[0].Value != "dark" {
		t.Fatalf("unexpected cookies: %+v", res.Cookies)
	}
	// SetCookie forces private Cache-Control and Vary headers.
	if got := res.Headers.Get("Cache-Control"); got != "private, max-age=30" {
		t.Fatalf("expected private, max-age=30, got %q", got)
	}
}

func TestRunLoaderReturnsLoaderError(t *testing.T) {
	loader := func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, arc.NotFound("item missing")
	}

	res := arctest.RunLoader(t, loader, nil)
	var se *arc.StatusError
	if !errors.As(res.Err, &se) || se.Status != http.StatusNotFound || se.Message != "item missing" {
		t.Fatalf("expected 404 StatusError, got %v", res.Err)
	}

	panicRes := arctest.RunLoader(t, func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		panic("boom")
	}, nil)
	if panicRes.Err == nil || !strings.Contains(panicRes.Err.Error(), "panic: boom") {
		t.Fatalf("expected panic error in RunLoader, got %v", panicRes.Err)
	}
}

func TestDecodeNDJSONParsesActionInitDeferRedirectAndErrorFrames(t *testing.T) {
	raw := strings.Join([]string{
		`{"kind":"action","ok":true,"data":{"id":"t-1"}}`,
		`{"kind":"init","url":"/tasks","chain":["root","tasks"],"matches":[{"id":"tasks","data":{"count":1}}],"params":{"id":"42"}}`,
		`{"kind":"defer","id":1,"ok":true,"value":{"done":1}}`,
	}, "\n")

	stream := arctest.DecodeNDJSON(t, strings.NewReader(raw))
	if stream.Action == nil || !stream.Action.OK {
		t.Fatalf("unexpected action frame: %+v", stream.Action)
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(stream.Action.Data, &out); err != nil || out.ID != "t-1" {
		t.Fatalf("unexpected action data: %s err=%v", stream.Action.Data, err)
	}
	if stream.Init == nil || stream.Init.URL != "/tasks" || stream.Init.Params["id"] != "42" {
		t.Fatalf("unexpected init frame: %+v", stream.Init)
	}
	if len(stream.Defers) != 1 || !stream.Defers[0].OK {
		t.Fatalf("unexpected defers: %+v", stream.Defers)
	}

	errStream := arctest.DecodeNDJSON(t, strings.NewReader(`{"kind":"error","url":"/x","chain":["root","x"],"error":{"status":404,"message":"missing","route":"x"}}`))
	if errStream.Error == nil || errStream.Error.Error.Status != 404 || errStream.Error.Error.Route != "x" {
		t.Fatalf("unexpected error frame: %+v", errStream.Error)
	}

	redirStream := arctest.DecodeNDJSON(t, strings.NewReader(`{"kind":"redirect","location":"/login"}`))
	if redirStream.Redirect == nil || redirStream.Redirect.Location != "/login" {
		t.Fatalf("unexpected redirect frame: %+v", redirStream.Redirect)
	}
}

func TestRunLoaderDrainsAfterTasks(t *testing.T) {
	ran := false
	res := arctest.RunLoader(t, func(ctx context.Context, w *arc.Responder, r *http.Request) (string, error) {
		arc.After(ctx, func(bg context.Context) {
			ran = true
		})
		return "ok", nil
	}, nil)
	if res.Err != nil || res.Data != "ok" {
		t.Fatalf("unexpected loader result: %+v", res)
	}
	if !ran {
		t.Fatal("expected arctest.RunLoader to drain arc.After tasks before returning")
	}
}
