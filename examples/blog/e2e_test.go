package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBlogExampleSEOStreamingAndValidation(t *testing.T) {
	app := newBlogApp()
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()

	// 1. Dynamic SEO <head> + OpenGraph + streamed comments Defer
	resp, err := http.Get(srv.URL + "/posts/zero-cgo-react")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	html := string(raw)

	if !strings.Contains(html, "<title>React 19 &#43; Pure Go Without CGO · Arc Blog</title>") {
		t.Fatalf("missing dynamic post title:\n%s", html)
	}
	if !strings.Contains(html, `property="og:title" content="React 19 &#43; Pure Go Without CGO"`) {
		t.Fatalf("missing og:title:\n%s", html)
	}
	if !strings.Contains(html, `"Single binary deploys are so clean."`) {
		t.Fatalf("missing streamed comment in HTML:\n%s", html)
	}

	// 1b. Post with zero comments streams an empty JSON array ([]), never null
	emptyResp, err := http.Get(srv.URL + "/posts/streaming-defer")
	if err != nil {
		t.Fatal(err)
	}
	emptyRaw, _ := io.ReadAll(emptyResp.Body)
	emptyResp.Body.Close()
	emptyHTML := string(emptyRaw)
	if !strings.Contains(emptyHTML, `"value":[]`) || strings.Contains(emptyHTML, `"value":null`) {
		t.Fatalf("expected empty comments slice to serialize as [], got:\n%s", emptyHTML)
	}

	// 2. Unknown slug redirects cleanly to /
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	redirResp, err := client.Get(srv.URL + "/posts/does-not-exist")
	if err != nil {
		t.Fatal(err)
	}
	redirResp.Body.Close()
	if redirResp.StatusCode != http.StatusFound || redirResp.Header.Get("Location") != "/" {
		t.Fatalf("expected 302 -> /, got %d -> %q", redirResp.StatusCode, redirResp.Header.Get("Location"))
	}

	// 3. Validation error returns 422 with user-facing ActionError message
	badReq, _ := http.NewRequest("POST", srv.URL+"/_arc/action/comments.add", strings.NewReader(`{"slug":"zero-cgo-react","author":"","body":""}`))
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set("Accept", "application/x-ndjson")
	badReq.Header.Set("Sec-Fetch-Site", "same-origin")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badBody, _ := io.ReadAll(badResp.Body)
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(badBody), "author and body are required") {
		t.Fatalf("expected 422 validation error, got %d: %s", badResp.StatusCode, badBody)
	}
}

func TestBlogExampleCompilesWithCGOEnabled0(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "blog-bin")
	cmd := exec.CommandContext(context.Background(), "go", "build", "-o", binPath, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("CGO_ENABLED=0 go build failed: %v\n%s", err, out)
	}
}
