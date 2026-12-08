// Package arctest provides stdlib-only test helpers for unit-testing arc
// loaders and decoding NDJSON responses from httptest.ResponseRecorder.
package arctest

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yarlson/arc"
)

// MatchFrame represents one route match inside an init or error frame.
type MatchFrame struct {
	ID   string          `json:"id"`
	Data json.RawMessage `json:"data"`
}

// InitFrame represents an NDJSON "init" frame.
type InitFrame struct {
	URL        string            `json:"url"`
	Chain      []string          `json:"chain"`
	Matches    []MatchFrame      `json:"matches"`
	Params     map[string]string `json:"params,omitempty"`
	LayoutKeys map[string]string `json:"layoutKeys,omitempty"`
	Title      string            `json:"title,omitempty"`
}

// ActionFrame represents an NDJSON "action" frame.
type ActionFrame struct {
	OK       bool              `json:"ok"`
	Data     json.RawMessage   `json:"data,omitempty"`
	Error    string            `json:"error,omitempty"`
	Fields   map[string]string `json:"fields,omitempty"`
	Redirect string            `json:"redirect,omitempty"`
}

// DeferFrame represents an NDJSON "defer" frame.
type DeferFrame struct {
	ID    int64           `json:"id"`
	OK    bool            `json:"ok"`
	Value json.RawMessage `json:"value,omitempty"`
	Error string          `json:"error,omitempty"`
}

// RedirectFrame represents an NDJSON "redirect" frame.
type RedirectFrame struct {
	Location string `json:"location"`
}

// ErrorDetail carries structured error fields inside an NDJSON "error" frame.
type ErrorDetail struct {
	Status  int    `json:"status,omitempty"`
	Message string `json:"message"`
	Route   string `json:"route,omitempty"`
}

// ErrorFrame represents an NDJSON "error" frame.
type ErrorFrame struct {
	URL     string       `json:"url,omitempty"`
	Chain   []string     `json:"chain,omitempty"`
	Matches []MatchFrame `json:"matches,omitempty"`
	Error   ErrorDetail  `json:"error"`
}

// StreamResult holds all decoded frames from an arc NDJSON HTTP response.
type StreamResult struct {
	Init     *InitFrame
	Action   *ActionFrame
	Defers   []DeferFrame
	Redirect *RedirectFrame
	Error    *ErrorFrame
}

// DecodeNDJSON parses an arc NDJSON stream into a typed StreamResult.
func DecodeNDJSON(t testing.TB, body io.Reader) StreamResult {
	t.Helper()
	var res StreamResult
	scanner := bufio.NewScanner(body)
	// Support large payloads up to 10 MiB per line.
	scanner.Buffer(make([]byte, 64*1024), 10<<20)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var header struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal([]byte(line), &header); err != nil {
			t.Fatalf("arctest.DecodeNDJSON: line %d: invalid JSON: %v\nline=%s", lineNo, err, line)
		}
		switch header.Kind {
		case "init":
			var f InitFrame
			if err := json.Unmarshal([]byte(line), &f); err != nil {
				t.Fatalf("arctest.DecodeNDJSON: line %d: invalid init frame: %v", lineNo, err)
			}
			res.Init = &f
		case "action":
			var f ActionFrame
			if err := json.Unmarshal([]byte(line), &f); err != nil {
				t.Fatalf("arctest.DecodeNDJSON: line %d: invalid action frame: %v", lineNo, err)
			}
			res.Action = &f
		case "defer":
			var f DeferFrame
			if err := json.Unmarshal([]byte(line), &f); err != nil {
				t.Fatalf("arctest.DecodeNDJSON: line %d: invalid defer frame: %v", lineNo, err)
			}
			res.Defers = append(res.Defers, f)
		case "redirect":
			var f RedirectFrame
			if err := json.Unmarshal([]byte(line), &f); err != nil {
				t.Fatalf("arctest.DecodeNDJSON: line %d: invalid redirect frame: %v", lineNo, err)
			}
			res.Redirect = &f
		case "error":
			var f ErrorFrame
			if err := json.Unmarshal([]byte(line), &f); err != nil {
				t.Fatalf("arctest.DecodeNDJSON: line %d: invalid error frame: %v", lineNo, err)
			}
			res.Error = &f
		default:
			t.Fatalf("arctest.DecodeNDJSON: line %d: unknown frame kind %q", lineNo, header.Kind)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("arctest.DecodeNDJSON: read error: %v", err)
	}
	return res
}

// LoaderResult holds the return value, resolved deferred frames, headers,
// cookies, and error produced by RunLoader.
type LoaderResult[T any] struct {
	Data    T
	Defers  []DeferFrame
	Headers http.Header
	Cookies []*http.Cookie
	Err     error
}

// RunLoader executes a single arc loader with a real defer stream and
// Responder, waits for all arc.Async goroutines to complete, and returns the
// typed result, deferred frames, response headers, cookies, and error.
func RunLoader[T any](
	t testing.TB,
	loader func(context.Context, *arc.Responder, *http.Request) (T, error),
	req *http.Request,
) LoaderResult[T] {
	t.Helper()
	if req == nil {
		req = httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	}

	var (
		gotData T
		gotErr  error
	)

	app := arc.New(arc.WithLogger(slog.New(slog.DiscardHandler)))
	arc.Page(app, "/", "test", func(ctx context.Context, w *arc.Responder, _ *http.Request) (T, error) {
		defer func() {
			if rec := recover(); rec != nil {
				gotErr = fmt.Errorf("panic: %v", rec)
				panic(rec)
			}
		}()
		// Pass req (not ServeMux's matched request) so caller-supplied PathValue calls remain intact.
		data, err := loader(ctx, w, req.WithContext(ctx))
		gotData = data
		gotErr = err
		return data, err
	})

	muxReq := httptest.NewRequest(http.MethodGet, "http://example.com/", nil).WithContext(req.Context())
	muxReq.Header = req.Header.Clone()
	muxReq.Header.Set("Accept", "application/x-ndjson")

	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, muxReq)
	if err := app.Wait(t.Context()); err != nil {
		t.Fatalf("arctest.RunLoader: wait after tasks: %v", err)
	}

	var defers []DeferFrame
	if strings.Contains(rec.Header().Get("Content-Type"), "application/x-ndjson") && rec.Body.Len() > 0 {
		stream := DecodeNDJSON(t, rec.Body)
		defers = stream.Defers
	}

	return LoaderResult[T]{
		Data:    gotData,
		Defers:  defers,
		Headers: rec.Header().Clone(),
		Cookies: rec.Result().Cookies(),
		Err:     gotErr,
	}
}
