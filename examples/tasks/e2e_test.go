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

func TestTasksExampleEndToEndHTTPFlows(t *testing.T) {
	app := newApp()
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()

	// 1. Initial GET renders dynamic SEO <head> + inline __ARC_INIT__ + streamed __ARC_PUSH__
	resp, err := http.Get(srv.URL + "/projects/demo/tasks")
	if err != nil {
		t.Fatalf("GET tasks failed: %v", err)
	}
	htmlBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	html := string(htmlBytes)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if !strings.Contains(html, "<title>Tasks · Arc</title>") {
		t.Fatalf("missing dynamic title:\n%s", html)
	}
	if !strings.Contains(html, `__ARC_PUSH__({"kind":"defer","id":1,"ok":true,"value":{"completed":1,"total":2}})`) {
		t.Fatalf("missing streamed stats defer frame:\n%s", html)
	}

	// 2. Selective NDJSON soft-nav
	navReq, _ := http.NewRequest("GET", srv.URL+"/projects/demo/settings", nil)
	navReq.Header.Set("Accept", "application/x-ndjson")
	navReq.Header.Set("X-Arc-Loaded", "root,project")
	navResp, err := http.DefaultClient.Do(navReq)
	if err != nil {
		t.Fatalf("soft-nav failed: %v", err)
	}
	navBytes, _ := io.ReadAll(navResp.Body)
	navResp.Body.Close()
	if !strings.Contains(string(navBytes), `"region":"eu-central-1"`) {
		t.Fatalf("missing settings NDJSON payload: %s", navBytes)
	}

	// 3. Cross-site action blocked (403)
	badReq, _ := http.NewRequest("POST", srv.URL+"/_arc/action/tasks.create", strings.NewReader(`{"title":"Evil"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set("Sec-Fetch-Site", "cross-site")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("cross-site POST failed: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site POST, got %d", badResp.StatusCode)
	}

	// 4. Same-origin action revalidates tasks & deferred stats in 1 round-trip
	actReq, _ := http.NewRequest("POST", srv.URL+"/_arc/action/tasks.create", strings.NewReader(`{"projectId":"demo","title":"Ship E2E"}`))
	actReq.Header.Set("Content-Type", "application/json")
	actReq.Header.Set("Accept", "application/x-ndjson")
	actReq.Header.Set("Sec-Fetch-Site", "same-origin")
	actReq.Header.Set("X-Arc-Route", "/projects/demo/tasks")
	actResp, err := http.DefaultClient.Do(actReq)
	if err != nil {
		t.Fatalf("action POST failed: %v", err)
	}
	actBytes, _ := io.ReadAll(actResp.Body)
	actResp.Body.Close()
	actBody := string(actBytes)
	if actResp.StatusCode != http.StatusOK || !strings.Contains(actBody, `"Ship E2E"`) || !strings.Contains(actBody, `"total":3`) {
		t.Fatalf("unexpected action response (%d):\n%s", actResp.StatusCode, actBody)
	}
}

func TestTasksExampleCompilesWithCGOEnabled0(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "tasks-bin")
	cmd := exec.CommandContext(context.Background(), "go", "build", "-o", binPath, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("CGO_ENABLED=0 go build failed: %v\n%s", err, out)
	}
}
