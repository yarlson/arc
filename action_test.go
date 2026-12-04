package arc_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/yarlson/arc"
)

type createTaskIn struct {
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

type createTaskOut struct {
	ID string `json:"id"`
}

func TestActionCSRFProtectionAndBodyLimitAndUnknownAction(t *testing.T) {
	app := arc.New(arc.WithMaxActionBytes(32))
	arc.Action(app, "tasks.create", func(ctx context.Context, w *arc.Responder, r *http.Request, in createTaskIn) (createTaskOut, error) {
		return createTaskOut{ID: "t-1"}, nil
	})

	// 1. Cross-site POST rejected by stdlib CrossOriginProtection (403)
	badReq := httptest.NewRequest("POST", "http://example.com/_arc/action/tasks.create", strings.NewReader(`{"title":"hi"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set("Sec-Fetch-Site", "cross-site")
	badRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site POST, got %d", badRec.Code)
	}

	// 2. Oversized body rejected (413)
	bigReq := httptest.NewRequest("POST", "http://example.com/_arc/action/tasks.create", strings.NewReader(`{"title":"`+strings.Repeat("a", 64)+`"}`))
	bigReq.Header.Set("Content-Type", "application/json")
	bigReq.Header.Set("Sec-Fetch-Site", "same-origin")
	bigRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(bigRec, bigReq)
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized action body, got %d", bigRec.Code)
	}

	// 3. Unknown action rejected (404)
	unknownReq := httptest.NewRequest("POST", "http://example.com/_arc/action/does.not.exist", nil)
	unknownReq.Header.Set("Sec-Fetch-Site", "same-origin")
	unknownRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(unknownRec, unknownReq)
	if unknownRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown action, got %d", unknownRec.Code)
	}
}

func TestActionSingleRoundTripRevalidationAndFormFallback(t *testing.T) {
	var mu sync.Mutex
	items := []string{"Initial"}

	app := arc.New()
	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (rootData, error) {
		return rootData{User: "Yaroslav"}, nil
	})
	arc.Page(app, "/projects/{id}/tasks", "tasks", func(ctx context.Context, w *arc.Responder, r *http.Request) (map[string]any, error) {
		mu.Lock()
		copied := append([]string(nil), items...)
		mu.Unlock()
		return map[string]any{
			"projectId": r.PathValue("id"),
			"items":     copied,
			"count": arc.Async(ctx, func(ctx context.Context) (int, error) {
				return len(copied), nil
			}),
		}, nil
	}, arc.Parent(root))

	arc.Action(app, "tasks.create", func(ctx context.Context, w *arc.Responder, r *http.Request, in createTaskIn) (createTaskOut, error) {
		mu.Lock()
		items = append(items, in.Title)
		mu.Unlock()
		return createTaskOut{ID: "t-2"}, nil
	})

	// 1. JS client: Accept: application/x-ndjson + X-Arc-Route -> action + init + defer in ONE response!
	req := httptest.NewRequest("POST", "http://example.com/_arc/action/tasks.create", strings.NewReader(`{"title":"From NDJSON"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/x-ndjson")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("X-Arc-Route", "/projects/42/tasks")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 NDJSON frames (action, init, defer), got %d:\n%s", len(lines), rec.Body.String())
	}
	if !strings.Contains(lines[0], `"kind":"action"`) || !strings.Contains(lines[0], `"t-2"`) {
		t.Fatalf("unexpected action frame: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"kind":"init"`) || !strings.Contains(lines[1], `"From NDJSON"`) || !strings.Contains(lines[1], `"projectId":"42"`) {
		t.Fatalf("unexpected revalidated init frame: %s", lines[1])
	}
	if !strings.Contains(lines[2], `"kind":"defer"`) || !strings.Contains(lines[2], `"value":2`) {
		t.Fatalf("unexpected revalidated defer frame: %s", lines[2])
	}

	// 2. Plain HTML <form> POST without JS -> 303 See Other to same-host Referer
	form := url.Values{"title": {"From Form"}, "done": {"on"}}
	formReq := httptest.NewRequest("POST", "http://example.com/_arc/action/tasks.create", strings.NewReader(form.Encode()))
	formReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	formReq.Header.Set("Sec-Fetch-Site", "same-origin")
	formReq.Header.Set("Referer", "http://example.com/projects/42/tasks")
	formRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(formRec, formReq)

	if formRec.Code != http.StatusSeeOther || formRec.Header().Get("Location") != "/projects/42/tasks" {
		t.Fatalf("expected 303 -> /projects/42/tasks, got %d -> %q", formRec.Code, formRec.Header().Get("Location"))
	}
}

func TestActionRejectsOpenRedirect(t *testing.T) {
	app := arc.New()
	arc.Action(app, "evil.redir", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (struct{}, error) {
		return struct{}{}, arc.Redirect("https://evil.example/phish", http.StatusSeeOther)
	})

	req := httptest.NewRequest("POST", "http://example.com/_arc/action/evil.redir", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for external open redirect, got %d", rec.Code)
	}
}

func TestActionDistinguishesUserErrorFromInternalError(t *testing.T) {
	app := arc.New()
	arc.Action(app, "err.user", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (struct{}, error) {
		return struct{}{}, arc.ActionError("title is required")
	})
	arc.Action(app, "err.internal", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (struct{}, error) {
		return struct{}{}, context.DeadlineExceeded
	})

	// 1. UserError -> 422 with message
	uReq := httptest.NewRequest("POST", "http://example.com/_arc/action/err.user", strings.NewReader(`{}`))
	uReq.Header.Set("Content-Type", "application/json")
	uReq.Header.Set("Accept", "application/x-ndjson")
	uReq.Header.Set("Sec-Fetch-Site", "same-origin")
	uRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(uRec, uReq)
	if uRec.Code != http.StatusUnprocessableEntity || !strings.Contains(uRec.Body.String(), `"title is required"`) {
		t.Fatalf("expected 422 with user message, got %d: %s", uRec.Code, uRec.Body.String())
	}

	// 2. Internal error -> 500 with sanitized message (no raw error leaked)
	iReq := httptest.NewRequest("POST", "http://example.com/_arc/action/err.internal", strings.NewReader(`{}`))
	iReq.Header.Set("Content-Type", "application/json")
	iReq.Header.Set("Accept", "application/x-ndjson")
	iReq.Header.Set("Sec-Fetch-Site", "same-origin")
	iRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(iRec, iReq)
	if iRec.Code != http.StatusInternalServerError || strings.Contains(iRec.Body.String(), "deadline") {
		t.Fatalf("expected 500 without leaking internal error, got %d: %s", iRec.Code, iRec.Body.String())
	}
}

func TestActionFieldErrorsEmitsStructured422AndOmitsFieldsForPlainActionError(t *testing.T) {
	app := arc.New()
	arc.Action(app, "posts.create", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct {
		Title string `json:"title"`
		Email string `json:"email"`
	}) (struct{}, error) {
		if in.Title == "plain" {
			return struct{}{}, arc.ActionError("plain error")
		}
		return struct{}{}, arc.ActionFieldErrors("invalid form", map[string]string{
			"title": "title is required",
			"email": "invalid email",
		})
	})

	// 1. Structured field errors
	req := httptest.NewRequest("POST", "http://example.com/_arc/action/posts.create", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/x-ndjson")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d: %s", rec.Code, rec.Body.String())
	}
	var frame struct {
		Kind   string            `json:"kind"`
		OK     bool              `json:"ok"`
		Error  string            `json:"error"`
		Fields map[string]string `json:"fields"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &frame); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if frame.Kind != "action" || frame.OK || frame.Error != "invalid form" ||
		frame.Fields["title"] != "title is required" || frame.Fields["email"] != "invalid email" {
		t.Fatalf("unexpected field error frame: %+v", frame)
	}

	// 2. Plain ActionError omits "fields"
	pReq := httptest.NewRequest("POST", "http://example.com/_arc/action/posts.create", strings.NewReader(`{"title":"plain"}`))
	pReq.Header.Set("Content-Type", "application/json")
	pReq.Header.Set("Accept", "application/x-ndjson")
	pReq.Header.Set("Sec-Fetch-Site", "same-origin")
	pRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(pRec, pReq)
	if strings.Contains(pRec.Body.String(), `"fields"`) {
		t.Fatalf("plain ActionError must omit fields: %s", pRec.Body.String())
	}
}

func TestActionMultipartFileUploadDecodesFilesAndEnforcesSecurityLimits(t *testing.T) {
	type uploadIn struct {
		Title       string                  `json:"title"`
		Avatar      *multipart.FileHeader   `json:"avatar"`
		Attachments []*multipart.FileHeader `json:"attachments"`
	}
	type uploadOut struct {
		Title       string   `json:"title"`
		AvatarName  string   `json:"avatarName"`
		AvatarBody  string   `json:"avatarBody"`
		AttachNames []string `json:"attachNames"`
	}

	app := arc.New(arc.WithMaxActionBytes(4096))
	arc.Action(app, "files.upload", func(ctx context.Context, w *arc.Responder, r *http.Request, in uploadIn) (uploadOut, error) {
		out := uploadOut{Title: in.Title}
		if in.Avatar != nil {
			out.AvatarName = in.Avatar.Filename
			f, err := in.Avatar.Open()
			if err != nil {
				return uploadOut{}, err
			}
			defer f.Close()
			b, _ := io.ReadAll(f)
			out.AvatarBody = string(b)
		}
		for _, fh := range in.Attachments {
			out.AttachNames = append(out.AttachNames, fh.Filename)
		}
		return out, nil
	})

	buildMultipart := func(avatarContent string) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("title", "Profile")
		fw, _ := mw.CreateFormFile("avatar", "me.txt")
		_, _ = io.WriteString(fw, avatarContent)
		a1, _ := mw.CreateFormFile("attachments", "one.txt")
		_, _ = io.WriteString(a1, "1")
		a2, _ := mw.CreateFormFile("attachments", "two.txt")
		_, _ = io.WriteString(a2, "2")
		_ = mw.Close()
		return &buf, mw.FormDataContentType()
	}

	// 1. Valid multipart upload
	body, ct := buildMultipart("hello-avatar")
	req := httptest.NewRequest("POST", "http://example.com/_arc/action/files.upload", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Accept", "application/x-ndjson")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var res struct {
		OK   bool      `json:"ok"`
		Data uploadOut `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("invalid response: %v", err)
	}
	if !res.OK || res.Data.Title != "Profile" || res.Data.AvatarName != "me.txt" || res.Data.AvatarBody != "hello-avatar" ||
		len(res.Data.AttachNames) != 2 || res.Data.AttachNames[0] != "one.txt" || res.Data.AttachNames[1] != "two.txt" {
		t.Fatalf("unexpected upload response: %+v", res)
	}

	// 2. Cross-site multipart upload rejected (403)
	csBody, csCT := buildMultipart("x")
	csReq := httptest.NewRequest("POST", "http://example.com/_arc/action/files.upload", csBody)
	csReq.Header.Set("Content-Type", csCT)
	csReq.Header.Set("Sec-Fetch-Site", "cross-site")
	csRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(csRec, csReq)
	if csRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site multipart upload, got %d", csRec.Code)
	}

	// 3. Oversized multipart upload rejected (413)
	bigBody, bigCT := buildMultipart(strings.Repeat("x", 8192))
	bigReq := httptest.NewRequest("POST", "http://example.com/_arc/action/files.upload", bigBody)
	bigReq.Header.Set("Content-Type", bigCT)
	bigReq.Header.Set("Sec-Fetch-Site", "same-origin")
	bigRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(bigRec, bigReq)
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized multipart upload, got %d", bigRec.Code)
	}
}
