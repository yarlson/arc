package arc

import (
	"context"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"reflect"
	"runtime/debug"
	"strconv"
	"strings"
)

// UserError is an explicit user-facing action error whose message (and optional
// per-field validation messages) is safe to return to clients with HTTP 422.
type UserError struct {
	Message string
	Fields  map[string]string
}

func (e *UserError) Error() string { return e.Message }

// ActionError creates an explicit user-facing error for action handlers.
func ActionError(message string) error {
	return &UserError{Message: message}
}

// ActionFieldErrors creates an explicit user-facing 422 validation error with
// per-field error messages keyed by form/JSON field name.
func ActionFieldErrors(message string, fields map[string]string) error {
	if message == "" {
		message = "validation failed"
	}
	var copied map[string]string
	if len(fields) > 0 {
		copied = maps.Clone(fields)
	}
	return &UserError{Message: message, Fields: copied}
}

// ActionOption configures an Action registration.
type ActionOption func(*actionConfig)

type actionConfig struct {
	middleware []func(http.Handler) http.Handler
}

// ActionUse attaches standard net/http middleware to an individual action.
func ActionUse(mw ...func(http.Handler) http.Handler) ActionOption {
	return func(c *actionConfig) {
		for _, fn := range mw {
			if fn != nil {
				c.middleware = append(c.middleware, fn)
			}
		}
	}
}

type registeredAction struct {
	name       string
	inType     reflect.Type
	outType    reflect.Type
	invoke     func(ctx context.Context, w *Responder, r *http.Request) (any, error)
	middleware []func(http.Handler) http.Handler
	source     string
}

// Action registers a named, typed server mutation exposed at POST /_arc/action/{name}.
func Action[In, Out any](app *App, name string, fn func(context.Context, *Responder, *http.Request, In) (Out, error), opts ...ActionOption) {
	if name == "" {
		panic("arc: action name must not be empty")
	}
	if _, exists := app.actionsByName[name]; exists {
		panic("arc: duplicate action name: " + name)
	}
	var cfg actionConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	reg := registeredAction{
		name:    name,
		inType:  reflect.TypeFor[In](),
		outType: reflect.TypeFor[Out](),
		invoke: func(ctx context.Context, w *Responder, r *http.Request) (any, error) {
			var in In
			if err := decodeActionInput(r, &in, app.maxActionBytes); err != nil {
				return nil, err
			}
			return fn(ctx, w, r, in)
		},
		middleware: cfg.middleware,
		source:     callerSource(2),
	}
	app.actions = append(app.actions, reg)
	app.actionsByName[name] = reg
}

type badInputError struct {
	err error
}

func (e badInputError) Error() string { return e.err.Error() }
func (e badInputError) Unwrap() error { return e.err }

func (a *App) handleAction(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	act, ok := a.actionsByName[name]
	if !ok {
		http.NotFound(w, r)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, a.maxActionBytes)
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	resp := newResponder()

	run := func(w http.ResponseWriter, r *http.Request) {
		a.executeAction(w, r, act, resp)
	}

	totalMW := len(a.actionMiddleware) + len(act.middleware)
	if totalMW == 0 {
		run(w, r)
		return
	}
	mw := make([]func(http.Handler) http.Handler, 0, totalMW)
	mw = append(mw, a.actionMiddleware...)
	mw = append(mw, act.middleware...)

	if !wantsNDJSON(r) {
		wrapMiddleware(http.HandlerFunc(run), mw).ServeHTTP(w, r)
		return
	}
	nw := &ndjsonRedirectWriter{w: w}
	wrapped := wrapMiddleware(http.HandlerFunc(func(innerW http.ResponseWriter, r *http.Request) {
		nw.passed = true
		run(innerW, r)
	}), mw)
	wrapped.ServeHTTP(nw, r)
}

func (a *App) executeAction(w http.ResponseWriter, r *http.Request, act registeredAction, resp *Responder) {
	var finish func(error)
	if a.hooks.OnAction != nil {
		var nextCtx context.Context
		nextCtx, finish = a.hooks.OnAction(r.Context(), ActionEvent{
			Name:   act.name,
			Path:   r.URL.Path,
			NDJSON: wantsNDJSON(r),
		})
		if nextCtx != nil {
			r = r.WithContext(nextCtx)
		}
	}
	// Clean up multipart temp files on the final r (middleware or OnAction may
	// have shallow-copied r via r.WithContext before ParseMultipartForm ran).
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	out, err := invokeAction(act, resp, r)
	if finish != nil {
		finish(err)
	}
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		var badIn badInputError
		if errors.As(err, &badIn) {
			if wantsNDJSON(r) {
				w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"kind":  "action",
					"ok":    false,
					"error": "invalid action input",
				})
				return
			}
			http.Error(w, "invalid action input", http.StatusBadRequest)
			return
		}
		var redir *RedirectError
		if errors.As(err, &redir) {
			target, ok := sanitizeRelativePath(redir.URL)
			if !ok {
				http.Error(w, "invalid redirect target", http.StatusBadRequest)
				return
			}
			a.writeActionResponse(w, r, resp, nil, target, redir.Code)
			return
		}
		var userErr *UserError
		if errors.As(err, &userErr) {
			resp.apply(w.Header())
			if wantsNDJSON(r) {
				w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
				w.WriteHeader(http.StatusUnprocessableEntity)
				frame := map[string]any{
					"kind":  "action",
					"ok":    false,
					"error": userErr.Message,
				}
				if len(userErr.Fields) > 0 {
					frame["fields"] = userErr.Fields
				}
				_ = json.NewEncoder(w).Encode(frame)
				return
			}
			http.Error(w, userErr.Message, http.StatusUnprocessableEntity)
			return
		}
		f := describeFailure(err)
		f.Action = act.name
		f.Source = act.source
		a.logFailureDetails("arc: action failed", r, f)
		if wantsNDJSON(r) {
			frame := map[string]any{
				"kind":  "action",
				"ok":    false,
				"error": "action failed",
			}
			if a.devMode() {
				frame["error"] = f.Message
				frame["dev"] = withSnippet(f)
			}
			w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(frame)
			return
		}
		http.Error(w, "action failed", http.StatusInternalServerError)
		return
	}

	a.writeActionResponse(w, r, resp, out, "", http.StatusSeeOther)
}

// invokeAction turns a panic in the action handler into an error, so the
// client gets the same 500 response as for a returned error.
func invokeAction(act registeredAction, resp *Responder, r *http.Request) (out any, err error) {
	defer func() {
		rec := recover()
		if rec == nil {
			return
		}
		if rec == http.ErrAbortHandler {
			panic(rec)
		}
		err = &panicError{value: rec, stack: debug.Stack()}
	}()
	return act.invoke(r.Context(), resp, r)
}

func (a *App) writeActionResponse(w http.ResponseWriter, r *http.Request, resp *Responder, out any, redirectTo string, status int) {
	resp.apply(w.Header())
	if !wantsNDJSON(r) {
		target := redirectTo
		if target == "" {
			target = safeRefererPath(r)
		}
		if status == 0 {
			status = http.StatusSeeOther
		}
		http.Redirect(w, r, target, status)
		return
	}

	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	enc := json.NewEncoder(w)
	frame := map[string]any{
		"kind": "action",
		"ok":   true,
	}
	if out != nil {
		frame["data"] = out
	}
	if redirectTo != "" {
		frame["redirect"] = redirectTo
	}
	if err := enc.Encode(frame); err != nil {
		return
	}
	_ = rc.Flush()

	if redirectTo == "" && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Arc-Revalidate")), "none") {
		return
	}

	revalPath := redirectTo
	if revalPath == "" {
		if candidate, ok := sanitizeRelativePath(r.Header.Get("X-Arc-Route")); ok {
			revalPath = candidate
		}
	}
	if revalPath == "" {
		return
	}

	// Re-run active route loaders in the same HTTP response stream.
	revalReq := r.Clone(r.Context())
	revalReq.Method = http.MethodGet
	parsed, err := url.ParseRequestURI(revalPath)
	if err != nil {
		return
	}
	revalReq.URL = parsed
	revalReq.RequestURI = revalPath
	revalReq.Body = http.NoBody
	revalReq.ContentLength = 0
	resp.applyCookiesToRequest(revalReq)
	if redirectTo != "" {
		revalReq.Header.Del("X-Arc-Only")
	}

	_, pattern := a.pageMux.Handler(revalReq)
	if pattern == "" {
		return
	}
	a.pageMux.ServeHTTP(w, revalReq)
}

func sanitizeRelativePath(raw string) (string, bool) {
	if raw == "" || !strings.HasPrefix(raw, "/") {
		return "", false
	}
	if strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, `/\`) {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "", false
	}
	return u.RequestURI(), true
}

func safeRefererPath(r *http.Request) string {
	ref := r.Header.Get("Referer")
	if ref == "" {
		return "/"
	}
	u, err := url.Parse(ref)
	if err != nil {
		return "/"
	}
	if u.Host != "" && !strings.EqualFold(u.Host, r.Host) {
		return "/"
	}
	if p, ok := sanitizeRelativePath(u.RequestURI()); ok {
		return p
	}
	return "/"
}

const maxMultipartMemory int64 = 10 << 20 // 10 MiB before spilling to temp files

func decodeActionInput[In any](r *http.Request, dst *In, maxMemory int64) error {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "application/json") {
		dec := json.NewDecoder(r.Body)
		if err := dec.Decode(dst); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return err
			}
			return badInputError{err: err}
		}
		return nil
	}

	if strings.HasPrefix(ct, "multipart/form-data") {
		memLimit := min(maxMemory, maxMultipartMemory)
		if err := r.ParseMultipartForm(memLimit); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return err
			}
			return badInputError{err: err}
		}
	} else {
		if err := r.ParseForm(); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return err
			}
			return badInputError{err: err}
		}
	}

	if err := decodeFormValues(r.PostForm, dst); err != nil {
		return err
	}
	if r.MultipartForm != nil {
		decodeMultipartFiles(r.MultipartForm, dst)
	}
	return nil
}

var (
	fileHeaderPtrType   = reflect.TypeFor[*multipart.FileHeader]()
	fileHeaderSliceType = reflect.TypeFor[[]*multipart.FileHeader]()
)

func decodeMultipartFiles(form *multipart.Form, dst any) {
	if form == nil || len(form.File) == 0 {
		return
	}
	v := reflect.ValueOf(dst)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return
	}
	elem := v.Elem()
	if elem.Kind() != reflect.Struct {
		return
	}
	t := elem.Type()
	for i := range t.NumField() {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		key := jsonFieldName(field)
		if key == "-" {
			continue
		}
		files := form.File[key]
		if len(files) == 0 {
			continue
		}
		fv := elem.Field(i)
		switch fv.Type() {
		case fileHeaderPtrType:
			fv.Set(reflect.ValueOf(files[0]))
		case fileHeaderSliceType:
			fv.Set(reflect.ValueOf(files))
		}
	}
}

func decodeFormValues(values url.Values, dst any) error {
	return decodeValues(values, dst, true)
}

func decodeValues(values url.Values, dst any, allowFileFields bool) error {
	v := reflect.ValueOf(dst)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return badInputError{err: fmt.Errorf("destination must be non-nil pointer")}
	}
	elem := v.Elem()
	if elem.Kind() != reflect.Struct {
		return nil
	}
	return decodeStructValues(values, elem, allowFileFields, make(map[string]bool), make(map[reflect.Type]bool))
}

func isEmbeddedDecodeStruct(f reflect.StructField) bool {
	if !f.Anonymous || f.Tag.Get("json") != "" {
		return false
	}
	ft := f.Type
	if ft.Kind() == reflect.Pointer {
		ft = ft.Elem()
	}
	return ft.Kind() == reflect.Struct &&
		ft != timeReflectType &&
		ft != fileHeaderPtrType.Elem() &&
		!reflect.PointerTo(ft).Implements(textUnmarshalerIface)
}

func structHasMatchingKey(values url.Values, t reflect.Type, claimed map[string]bool, seen map[reflect.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	defer delete(seen, t)
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		if isEmbeddedDecodeStruct(f) {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if structHasMatchingKey(values, ft, claimed, seen) {
				return true
			}
			continue
		}
		key := jsonFieldName(f)
		if key != "-" && !claimed[key] && values.Has(key) {
			return true
		}
	}
	return false
}

func decodeStructValues(values url.Values, elem reflect.Value, allowFileFields bool, claimed map[string]bool, seenTypes map[reflect.Type]bool) error {
	t := elem.Type()
	var embedded []int
	for i := range t.NumField() {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		if isEmbeddedDecodeStruct(field) {
			embedded = append(embedded, i)
			continue
		}
		key := jsonFieldName(field)
		if key == "-" {
			continue
		}
		if claimed[key] {
			continue
		}
		claimed[key] = true
		if field.Type == fileHeaderPtrType || field.Type == fileHeaderSliceType {
			if allowFileFields {
				continue
			}
			if values.Has(key) {
				return badInputError{err: fmt.Errorf("field %s: file upload not supported in query parameters", key)}
			}
			continue
		}
		if !values.Has(key) {
			continue
		}
		if err := assignFormField(elem.Field(i), values[key]); err != nil {
			return badInputError{err: fmt.Errorf("field %s: %w", key, err)}
		}
	}
	for _, idx := range embedded {
		field := t.Field(idx)
		fv := elem.Field(idx)
		ft := field.Type
		isPtr := ft.Kind() == reflect.Pointer
		if isPtr {
			ft = ft.Elem()
		}
		if seenTypes[ft] {
			continue
		}
		if isPtr && fv.IsNil() {
			if !structHasMatchingKey(values, ft, claimed, make(map[reflect.Type]bool)) {
				continue
			}
			fv.Set(reflect.New(ft))
		}
		target := fv
		if isPtr {
			target = fv.Elem()
		}
		seenTypes[ft] = true
		err := decodeStructValues(values, target, allowFileFields, claimed, seenTypes)
		delete(seenTypes, ft)
		if err != nil {
			return err
		}
	}
	return nil
}

var textUnmarshalerIface = reflect.TypeFor[encoding.TextUnmarshaler]()

func assignFormField(fv reflect.Value, rawValues []string) error {
	if len(rawValues) == 0 {
		return nil
	}
	if fv.Kind() == reflect.Pointer {
		if fv.Type().Implements(textUnmarshalerIface) {
			return assignFormScalar(fv, rawValues[0])
		}
		if elem := fv.Type().Elem(); elem.Kind() == reflect.Slice && elem.Elem().Kind() != reflect.Uint8 {
			ptr := reflect.New(elem)
			if err := assignFormField(ptr.Elem(), rawValues); err != nil {
				return err
			}
			fv.Set(ptr)
			return nil
		}
		return assignFormScalar(fv, rawValues[0])
	}
	if fv.CanAddr() && fv.Addr().Type().Implements(textUnmarshalerIface) {
		return assignFormScalar(fv, rawValues[0])
	}
	if fv.Kind() == reflect.Slice && fv.Type().Elem().Kind() != reflect.Uint8 {
		slice := reflect.MakeSlice(fv.Type(), len(rawValues), len(rawValues))
		for i, raw := range rawValues {
			if err := assignFormScalar(slice.Index(i), raw); err != nil {
				return err
			}
		}
		fv.Set(slice)
		return nil
	}
	return assignFormScalar(fv, rawValues[0])
}

func jsonFieldName(f reflect.StructField) string {
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "-"
	}
	if tag != "" {
		name, _, _ := strings.Cut(tag, ",")
		if name != "" {
			return name
		}
	}
	return f.Name
}

func isSupportedFormScalar(t reflect.Type) bool {
	if reflect.PointerTo(t).Implements(textUnmarshalerIface) {
		return true
	}
	switch t.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	default:
		return false
	}
}

func assignFormScalar(fv reflect.Value, raw string) error {
	if fv.Kind() == reflect.Pointer {
		elem := fv.Type().Elem()
		if !isSupportedFormScalar(elem) {
			return fmt.Errorf("unsupported form field type %s", fv.Type())
		}
		if raw == "" && (elem.Kind() != reflect.String || fv.Type().Implements(textUnmarshalerIface)) {
			return nil
		}
		ptr := reflect.New(elem)
		if err := assignFormScalar(ptr.Elem(), raw); err != nil {
			return err
		}
		fv.Set(ptr)
		return nil
	}
	if fv.CanAddr() {
		if tu, ok := fv.Addr().Interface().(encoding.TextUnmarshaler); ok {
			return tu.UnmarshalText([]byte(raw))
		}
	}
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			// HTML checkboxes submit "on" when checked.
			if raw == "on" {
				b = true
			} else {
				return err
			}
		}
		fv.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, fv.Type().Bits())
		if err != nil {
			return err
		}
		fv.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(raw, 10, fv.Type().Bits())
		if err != nil {
			return err
		}
		fv.SetUint(n)
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(raw, fv.Type().Bits())
		if err != nil {
			return err
		}
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return fmt.Errorf("non-finite float value %q", raw)
		}
		fv.SetFloat(n)
	default:
		return fmt.Errorf("unsupported form field type %s", fv.Type())
	}
	return nil
}
