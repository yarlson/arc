package main

import (
	"bufio"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func startBackend(t *testing.T) *url.URL {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "app saw host "+r.Host)
	}))
	t.Cleanup(backend.Close)
	u, _ := url.Parse(backend.URL)
	return u
}

func get(t *testing.T, target string, accept string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", target, nil)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestSupervisorHoldsRequestsUntilTheAppStartsAndKeepsTheBrowserHost(t *testing.T) {
	sup := newSupervisor()
	front := httptest.NewServer(sup)
	defer front.Close()

	type result struct {
		resp *http.Response
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := http.Get(front.URL + "/projects/1")
		done <- result{resp, err}
	}()

	sup.setRunning(startBackend(t), "1")
	res := <-done
	if res.err != nil {
		t.Fatal(res.err)
	}
	defer res.resp.Body.Close()
	body, _ := io.ReadAll(res.resp.Body)

	want := "app saw host " + strings.TrimPrefix(front.URL, "http://")
	if res.resp.StatusCode != http.StatusOK || string(body) != want {
		t.Fatalf("expected 200 %q, got %d %q", want, res.resp.StatusCode, body)
	}
}

func TestSupervisorShowsTheBuildErrorWhenNoAppRuns(t *testing.T) {
	sup := newSupervisor()
	front := httptest.NewServer(sup)
	defer front.Close()
	sup.setError("./main.go:12:2: undefined: <tasks>")

	status, body := get(t, front.URL+"/", "text/html")
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "undefined: &lt;tasks&gt;") {
		t.Fatalf("expected 503 page with the escaped error, got %d:\n%s", status, body)
	}

	status, body = get(t, front.URL+"/", "application/x-ndjson")
	want := `{"error":{"message":"arc dev: app unavailable","stack":"./main.go:12:2: undefined: \u003ctasks\u003e"},"kind":"error"}`
	if status != http.StatusServiceUnavailable || strings.TrimSpace(body) != want {
		t.Fatalf("expected 503 NDJSON frame %s, got %d %s", want, status, body)
	}
}

func TestSupervisorKeepsServingTheRunningAppAfterABuildError(t *testing.T) {
	sup := newSupervisor()
	front := httptest.NewServer(sup)
	defer front.Close()
	sup.setRunning(startBackend(t), "1")
	sup.setError("syntax error")

	if status, body := get(t, front.URL+"/", ""); status != http.StatusOK || !strings.HasPrefix(body, "app saw host") {
		t.Fatalf("expected the running app to answer, got %d %q", status, body)
	}
}

func TestSupervisorTimesOutWhenTheAppNeverStarts(t *testing.T) {
	sup := newSupervisor()
	sup.parkTimeout = time.Millisecond
	front := httptest.NewServer(sup)
	defer front.Close()

	status, body := get(t, front.URL+"/", "")
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "did not start within 1ms") {
		t.Fatalf("expected 503 timeout page, got %d:\n%s", status, body)
	}
}

func TestEventsStreamSendsTheCurrentErrorAndLaterReloads(t *testing.T) {
	sup := newSupervisor()
	sup.setError("syntax error")
	front := httptest.NewServer(sup)
	defer front.Close()

	resp, err := http.Get(front.URL + "/_arc/dev/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := bufio.NewScanner(resp.Body)
	next := func() string {
		for lines.Scan() {
			if line := lines.Text(); strings.HasPrefix(line, "data: ") {
				return line
			}
		}
		t.Fatalf("event stream ended: %v", lines.Err())
		return ""
	}

	if got := next(); got != `data: {"type":"hello"}` {
		t.Fatalf("unexpected first event %q", got)
	}
	if got := next(); got != `data: {"type":"error","message":"syntax error"}` {
		t.Fatalf("unexpected second event %q", got)
	}
	sup.broadcast(devEvent{Type: "reload"})
	if got := next(); got != `data: {"type":"reload"}` {
		t.Fatalf("unexpected second event %q", got)
	}
}

func TestScanGoFilesWatchesSourcesAndModulesOnly(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module x")
	write("main.go", "package main")
	write("internal/store.go", "package internal")
	write("main_test.go", "package main")
	write("web/node_modules/pkg/x.go", "package x")
	write(".git/hook.go", "package git")
	write("web/src/main.tsx", "")

	before, err := scanGoFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for path := range before {
		rel, _ := filepath.Rel(root, path)
		got = append(got, filepath.ToSlash(rel))
	}
	slices.Sort(got)
	if want := []string{"go.mod", "internal/store.go", "main.go"}; !slices.Equal(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}

	write("main.go", "package main // edited")
	after, err := scanGoFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if maps.Equal(before, after) {
		t.Fatal("expected an edit to change the snapshot")
	}
}

func TestWriteIfChangedSkipsIdenticalContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "src", "arc.gen.ts")

	if wrote, err := writeIfChanged(path, []byte("a")); err != nil || !wrote {
		t.Fatalf("first write: wrote=%v err=%v", wrote, err)
	}
	if wrote, err := writeIfChanged(path, []byte("a")); err != nil || wrote {
		t.Fatalf("identical write: wrote=%v err=%v", wrote, err)
	}
	if wrote, err := writeIfChanged(path, []byte("b")); err != nil || !wrote {
		t.Fatalf("changed write: wrote=%v err=%v", wrote, err)
	}
	if got, _ := os.ReadFile(path); string(got) != "b" {
		t.Fatalf("expected file content %q, got %q", "b", got)
	}
}

func TestGoMinorVersion(t *testing.T) {
	for version, want := range map[string]int{"go1.27.4": 27, "go1.28rc1": 28, "go1.9": 9} {
		if got, ok := goMinorVersion(version); !ok || got != want {
			t.Errorf("goMinorVersion(%q) = %d, %v; want %d", version, got, ok, want)
		}
	}
	if _, ok := goMinorVersion("devel +abc"); ok {
		t.Error("expected a devel version to be rejected")
	}
}

func TestSupervisorWaitsForTheRestartedAppInsteadOfReturningAFixedError(t *testing.T) {
	sup := newSupervisor()
	sup.parkTimeout = time.Millisecond
	sup.setError("./main.go:3: syntax error")
	sup.setStopped() // the next build compiled and the new process is starting
	front := httptest.NewServer(sup)
	defer front.Close()

	status, body := get(t, front.URL+"/", "")
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "did not start within 1ms") || strings.Contains(body, "syntax error") {
		t.Fatalf("expected the request to wait for the new app, got %d:\n%s", status, body)
	}
}

func TestDefineRoutesKeysReadsTheRouteObject(t *testing.T) {
	src := `
const routes = defineRoutes({
  root: RootLayout,
  "project": ProjectLayout,
  tasks: () => <Page items={[1, 2]} label="a, b" />,
  settings,
});`
	keys, ok, err := defineRoutesKeys(src)
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if want := []string{"root", "project", "tasks", "settings"}; !slices.Equal(keys, want) {
		t.Fatalf("expected %v, got %v", want, keys)
	}

	if _, ok, err := defineRoutesKeys(`defineRoutes({ ...base, extra: X })`); !ok || err == nil {
		t.Fatalf("expected an error for a spread, got ok=%v err=%v", ok, err)
	}
	if _, ok, _ := defineRoutesKeys(`const x = 1;`); ok {
		t.Fatal("expected ok=false without defineRoutes")
	}
}

func TestRouteParityNamesMissingAndExtraRoutes(t *testing.T) {
	types := []byte("export interface ArcRoutes {\n  \"root\": RootData;\n  \"tasks\": TasksData;\n}\n")
	ids := goRouteIDs(types)
	if want := []string{"root", "tasks"}; !slices.Equal(ids, want) {
		t.Fatalf("expected %v, got %v", want, ids)
	}
	err := checkRouteParity(ids, []string{"root", "old"})
	want := "Go routes without a component: tasks; components without a Go route: old"
	if err == nil || err.Error() != want {
		t.Fatalf("expected %q, got %v", want, err)
	}
	if err := checkRouteParity(ids, []string{"tasks", "root"}); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

func TestViteRequestsAreRoutedToVite(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "app")
	}))
	defer app.Close()
	vite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "vite")
	}))
	defer vite.Close()

	sup := newSupervisor()
	sup.vite, _ = url.Parse(vite.URL)
	appURL, _ := url.Parse(app.URL)
	sup.setRunning(appURL, "1")
	front := httptest.NewServer(sup)
	defer front.Close()

	for path, want := range map[string]string{
		"/_arc/vite/@vite/client":                 "vite",
		"/_arc/vite/@react-refresh":               "vite",
		"/_arc/vite/frontend/main.tsx":            "vite",
		"/_arc/vite/node_modules/.vite/deps/x.js": "vite",
		"/_arc/vite/__open-in-editor?file=a.go:1": "vite",
		"/":                         "app",
		"/src/main.tsx":             "app",
		"/projects/1/tasks":         "app",
		"/_arc/action/tasks.create": "app",
	} {
		if _, body := get(t, front.URL+path, ""); body != want {
			t.Errorf("%s: expected %s, got %q", path, want, body)
		}
	}

	upgrade := httptest.NewRequest("GET", "/", nil)
	upgrade.Header.Set("Sec-WebSocket-Protocol", "vite-hmr")
	if !isViteRequest(upgrade) {
		t.Error("expected the HMR websocket to go to Vite")
	}
}

func TestNewProjectBuildsAndGeneratesTypes(t *testing.T) {
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "hello")
	if err := createProject(dir, "hello", "example.com/hello"); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{".gitignore", "go.mod", "main.go", "web/package.json", "web/vite.config.ts", "web/tsconfig.json", "web/src/main.tsx", "web/dist/.gitkeep"} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
	if err := createProject(dir, "hello", "example.com/hello"); err == nil {
		t.Error("expected an error for a non-empty directory")
	}

	goMod, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	goMod = append(goMod, []byte("\nrequire github.com/yarlson/arc v0.0.0\nreplace github.com/yarlson/arc => "+repo+"\n")...)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), goMod, 0o644); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), exeName("hello"))
	build := exec.Command("go", "build", "-o", binary, ".")
	build.Dir = dir
	build.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	types, err := generateTypes(t.Context(), binary)
	if err != nil {
		t.Fatal(err)
	}
	if ids := goRouteIDs(types); !slices.Equal(ids, []string{"root", "home"}) {
		t.Fatalf("expected routes root and home, got %v\n%s", ids, types)
	}
	src, _ := os.ReadFile(filepath.Join(dir, "web", "src", "main.tsx"))
	keys, _, err := defineRoutesKeys(string(src))
	if err != nil || checkRouteParity(goRouteIDs(types), keys) != nil {
		t.Fatalf("scaffold routes do not match: keys=%v err=%v", keys, err)
	}
}

func TestUnavailablePageReloadsWhenANewerBuildIsRunning(t *testing.T) {
	sup := newSupervisor()
	sup.setRunning(startBackend(t), "3")
	sup.setStopped()
	sup.setError("./main.go:3: syntax error")
	front := httptest.NewServer(sup)
	defer front.Close()

	_, body := get(t, front.URL+"/", "text/html")
	if !strings.Contains(body, `var g="3"`) {
		t.Fatalf("expected the page to carry build generation 3:\n%s", body)
	}

	sup.setRunning(startBackend(t), "4")
	resp, err := http.Get(front.URL + "/_arc/dev/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := bufio.NewScanner(resp.Body)
	for lines.Scan() {
		if line := lines.Text(); strings.HasPrefix(line, "data: ") {
			if line != `data: {"type":"hello","generation":"4"}` {
				t.Fatalf("expected the hello event to report generation 4, got %q", line)
			}
			return
		}
	}
	t.Fatalf("event stream ended: %v", lines.Err())
}

func TestDefineRoutesKeysIgnoresComments(t *testing.T) {
	src := `defineRoutes({
  // the shell, with a comma, in the comment
  root: Root,
  /* tasks: Old, */ tasks: { component: Tasks, error: TasksError },
  settings: () => <a href="http://x/y">s</a>,
})`
	keys, ok, err := defineRoutesKeys(src)
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if want := []string{"root", "tasks", "settings"}; !slices.Equal(keys, want) {
		t.Fatalf("expected %v, got %v", want, keys)
	}
}

func TestNewRejectsInvalidModulePaths(t *testing.T) {
	for _, path := range []string{"my app", "", "a//b", "../x", "-x", "x/./y"} {
		if checkModulePath(path) == nil {
			t.Errorf("expected %q to be rejected", path)
		}
	}
	for _, path := range []string{"hello", "example.com/team/my-app", "github.com/a_b/c.v2"} {
		if err := checkModulePath(path); err != nil {
			t.Errorf("expected %q to be accepted, got %v", path, err)
		}
	}

	dir := filepath.Join(t.TempDir(), "my app")
	err := runNew(t.Context(), []string{dir})
	if err == nil || !strings.Contains(err.Error(), "-module") {
		t.Fatalf("expected an error that suggests -module, got %v", err)
	}
	if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
		t.Fatalf("expected no files to be written, stat: %v", statErr)
	}
	if got := npmPackageName("My App"); got != "my-app-web" {
		t.Fatalf("npmPackageName(%q) = %q, want %q", "My App", got, "my-app-web")
	}
}
