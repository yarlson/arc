package arc_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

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

func TestActionFormDecodingSlicesTextUnmarshalerOptionalPointersAndErrors(t *testing.T) {
	type richFormIn struct {
		Tags   []string   `json:"tags"`
		Counts []int      `json:"counts"`
		Addr   netip.Addr `json:"addr"`
		DueAt  *time.Time `json:"dueAt"`
		Limit  *int       `json:"limit"`
		Note   *string    `json:"note"`
	}
	type richFormOut struct {
		Tags    []string `json:"tags"`
		Counts  []int    `json:"counts"`
		Addr    string   `json:"addr"`
		DueAt   string   `json:"dueAt"`
		HasDue  bool     `json:"hasDue"`
		Limit   int      `json:"limit"`
		HasLim  bool     `json:"hasLim"`
		HasNote bool     `json:"hasNote"`
		Note    string   `json:"note"`
	}
	type unsupportedFormIn struct {
		Meta    map[string]string  `json:"meta"`
		OptMeta *map[string]string `json:"optMeta"`
	}

	app := arc.New()
	arc.Action(app, "forms.rich", func(ctx context.Context, w *arc.Responder, r *http.Request, in richFormIn) (richFormOut, error) {
		out := richFormOut{
			Tags:    in.Tags,
			Counts:  in.Counts,
			Addr:    in.Addr.String(),
			HasDue:  in.DueAt != nil,
			HasLim:  in.Limit != nil,
			HasNote: in.Note != nil,
		}
		if in.DueAt != nil {
			out.DueAt = in.DueAt.Format(time.RFC3339)
		}
		if in.Limit != nil {
			out.Limit = *in.Limit
		}
		if in.Note != nil {
			out.Note = *in.Note
		}
		return out, nil
	})
	arc.Action(app, "forms.unsupported", func(ctx context.Context, w *arc.Responder, r *http.Request, in unsupportedFormIn) (struct{}, error) {
		return struct{}{}, nil
	})

	postForm := func(action string, vals url.Values, ndjson bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://example.com/_arc/action/"+action, strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		if ndjson {
			req.Header.Set("Accept", "application/x-ndjson")
		}
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		return rec
	}

	// 1. Multi-value slices, TextUnmarshaler, empty optional pointers stay nil, empty *string becomes "".
	rec1 := postForm("forms.rich", url.Values{
		"tags":   {"go", "react"},
		"counts": {"1", "2"},
		"addr":   {"192.0.2.1"},
		"dueAt":  {""},
		"limit":  {""},
		"note":   {""},
	}, true)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec1.Code, rec1.Body.String())
	}
	var res1 struct {
		OK   bool        `json:"ok"`
		Data richFormOut `json:"data"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &res1); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !res1.OK || len(res1.Data.Tags) != 2 || res1.Data.Tags[0] != "go" || res1.Data.Tags[1] != "react" ||
		len(res1.Data.Counts) != 2 || res1.Data.Counts[0] != 1 || res1.Data.Counts[1] != 2 ||
		res1.Data.Addr != "192.0.2.1" || res1.Data.HasDue || res1.Data.HasLim || !res1.Data.HasNote || res1.Data.Note != "" {
		t.Fatalf("unexpected decoded rich form: %+v", res1.Data)
	}

	// 2. Populated optional pointers decode properly.
	rec2 := postForm("forms.rich", url.Values{
		"addr":  {"2001:db8::1"},
		"dueAt": {"2026-12-08T10:00:00Z"},
		"limit": {"42"},
	}, true)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec2.Code, rec2.Body.String())
	}
	var res2 struct {
		OK   bool        `json:"ok"`
		Data richFormOut `json:"data"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &res2); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if !res2.Data.HasDue || res2.Data.DueAt != "2026-12-08T10:00:00Z" || !res2.Data.HasLim || res2.Data.Limit != 42 {
		t.Fatalf("unexpected populated optional pointers: %+v", res2.Data)
	}

	// 3. Unsupported field type returns 400 NDJSON action error frame when Accept is NDJSON.
	rec3 := postForm("forms.unsupported", url.Values{"meta": {"x"}}, true)
	if rec3.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported form field, got %d: %s", rec3.Code, rec3.Body.String())
	}
	if !strings.Contains(rec3.Header().Get("Content-Type"), "application/x-ndjson") {
		t.Fatalf("expected NDJSON content type for 400 bad input, got %q", rec3.Header().Get("Content-Type"))
	}
	var errFrame struct {
		Kind  string `json:"kind"`
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec3.Body.Bytes(), &errFrame); err != nil {
		t.Fatalf("invalid 400 NDJSON frame: %v\nbody=%s", err, rec3.Body.String())
	}
	if errFrame.Kind != "action" || errFrame.OK || errFrame.Error != "invalid action input" {
		t.Fatalf("unexpected 400 NDJSON frame: %+v", errFrame)
	}
	// Empty value for pointer-to-unsupported field also returns 400 (never silently nil).
	rec3b := postForm("forms.unsupported", url.Values{"optMeta": {""}}, true)
	if rec3b.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty pointer-to-unsupported form field, got %d: %s", rec3b.Code, rec3b.Body.String())
	}

	// 4. Non-NDJSON bad input keeps plain text 400.
	rec4 := postForm("forms.rich", url.Values{"counts": {"not-an-int"}}, false)
	if rec4.Code != http.StatusBadRequest || !strings.Contains(rec4.Body.String(), "invalid action input") {
		t.Fatalf("expected plain text 400, got %d: %s", rec4.Code, rec4.Body.String())
	}
}

func TestWithTrustedOriginsAllowsTrustedOriginRejectsUntrustedAndPanicsOnInvalid(t *testing.T) {
	app := arc.New(arc.WithTrustedOrigins("https://trusted.example"))
	arc.Action(app, "ping", func(ctx context.Context, w *arc.Responder, r *http.Request, in struct{}) (map[string]bool, error) {
		return map[string]bool{"ok": true}, nil
	})

	// 1. Cross-site POST from trusted Origin passes CSRF.
	okReq := httptest.NewRequest("POST", "http://example.com/_arc/action/ping", strings.NewReader(`{}`))
	okReq.Header.Set("Content-Type", "application/json")
	okReq.Header.Set("Accept", "application/x-ndjson")
	okReq.Header.Set("Origin", "https://trusted.example")
	okReq.Header.Set("Sec-Fetch-Site", "cross-site")
	okRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for trusted cross-origin POST, got %d: %s", okRec.Code, okRec.Body.String())
	}

	// 2. Cross-site POST from untrusted Origin is still rejected (403).
	badReq := httptest.NewRequest("POST", "http://example.com/_arc/action/ping", strings.NewReader(`{}`))
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set("Origin", "https://evil.example")
	badReq.Header.Set("Sec-Fetch-Site", "cross-site")
	badRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for untrusted cross-origin POST, got %d", badRec.Code)
	}

	// 3. Invalid origin syntax panics at startup.
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic for invalid trusted origin")
		}
	}()
	_ = arc.New(arc.WithTrustedOrigins("not-a-valid-origin/path"))
}
