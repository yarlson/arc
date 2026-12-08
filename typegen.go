package arc

import (
	"bytes"
	"encoding"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

var (
	timeReflectType    = reflect.TypeFor[time.Time]()
	rawMsgReflectType  = reflect.TypeFor[json.RawMessage]()
	deferReflectIface  = reflect.TypeFor[deferMarker]()
	jsonMarshalerIface = reflect.TypeFor[json.Marshaler]()
	textMarshalerIface = reflect.TypeFor[encoding.TextMarshaler]()
)

type tsEmitter struct {
	named map[reflect.Type]string
	taken map[string]bool // every TypeScript name declared or reserved so far
	order []reflect.Type
	defs  map[reflect.Type]string
}

// reservedTSNames are the names WriteTypes declares itself, built-in types used
// in generated output, and TypeScript keywords/intrinsics that cannot name an
// interface. Colliding Go types get a numeric suffix instead.
var reservedTSNames = []string{
	"ArcRoutes", "ArcActions", "ArcQueries", "ArcParams", "ArcPath",
	"Record", "Promise", "File",
	"any", "bigint", "boolean", "never", "null", "number", "object", "string", "symbol", "undefined", "unknown", "void",
	"break", "case", "catch", "class", "const", "continue", "debugger", "default", "delete", "do", "else", "enum",
	"export", "extends", "false", "finally", "for", "function", "if", "implements", "import", "in", "instanceof",
	"interface", "let", "new", "package", "private", "protected", "public", "return", "static", "super", "switch",
	"this", "throw", "true", "try", "typeof", "var", "while", "with", "yield",
}

func newTSEmitter() *tsEmitter {
	e := &tsEmitter{
		named: make(map[reflect.Type]string),
		taken: make(map[string]bool),
		defs:  make(map[reflect.Type]string),
	}
	for _, name := range reservedTSNames {
		e.taken[name] = true
	}
	return e
}

func (e *tsEmitter) tsType(t reflect.Type) string {
	if t == nil {
		return "unknown"
	}
	if t == fileHeaderSliceType {
		return "File[]"
	}
	if t == fileHeaderPtrType {
		return "File | null"
	}
	if t.Kind() == reflect.Pointer {
		if implementsTextMarshaler(t) {
			return "string | null"
		}
		return e.tsType(t.Elem()) + " | null"
	}
	if t == timeReflectType {
		return "string"
	}
	if t == rawMsgReflectType {
		return "unknown"
	}
	if t.Implements(deferReflectIface) {
		zero := reflect.New(t).Elem().Interface().(deferMarker)
		return "Promise<" + e.tsType(zero.deferValueType()) + ">"
	}
	if implementsTextMarshaler(t) {
		return "string"
	}

	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return "string"
		}
		elem := e.tsType(t.Elem())
		if strings.Contains(elem, " ") {
			return "(" + elem + ")[]"
		}
		return elem + "[]"
	case reflect.Array:
		elem := e.tsType(t.Elem())
		if strings.Contains(elem, " ") {
			return "(" + elem + ")[]"
		}
		return elem + "[]"
	case reflect.Map:
		key := e.tsType(t.Key())
		if key != "string" && key != "number" {
			key = "string"
		}
		return fmt.Sprintf("Record<%s, %s>", key, e.tsType(t.Elem()))
	case reflect.Struct:
		if t.NumField() == 0 {
			return "Record<string, never>"
		}
		if t.Name() != "" {
			if existing, ok := e.named[t]; ok {
				return existing
			}
			name := e.allocateName(sanitizeTSName(t.Name()))
			// Register name before walking fields so recursive structs terminate cleanly.
			e.named[t] = name
			e.defs[t] = e.structBody(t)
			e.order = append(e.order, t)
			return name
		}
		return e.structBody(t)
	default:
		return "unknown"
	}
}

// allocateName returns base, or base2, base3, ... if base is taken. It checks
// every candidate, so Go types named ArcPath and ArcPath2 never share a name.
func (e *tsEmitter) allocateName(base string) string {
	name := base
	for n := 2; e.taken[name]; n++ {
		name = fmt.Sprintf("%s%d", base, n)
	}
	e.taken[name] = true
	return name
}

func implementsTextMarshaler(t reflect.Type) bool {
	if t.Kind() == reflect.Interface {
		return false
	}
	// encoding/json prefers json.Marshaler over encoding.TextMarshaler, and
	// only invokes pointer-receiver MarshalText when the value is addressable
	// (such as a pointer field, checked before unwrapping reflect.Pointer).
	if t.Implements(jsonMarshalerIface) {
		return false
	}
	return t.Implements(textMarshalerIface)
}

// sanitizeTSName turns Go reflect type names (including instantiated generics
// like "Page[github.com/org/pkg.Task]") into valid TypeScript identifiers.
func sanitizeTSName(raw string) string {
	if isTSIdent(raw) {
		return raw
	}
	var parts []string
	flush := func(tok string) {
		if idx := strings.LastIndexByte(tok, '.'); idx >= 0 {
			tok = tok[idx+1:]
		}
		var cleaned strings.Builder
		for i := range len(tok) {
			c := tok[i]
			if isTSIdentChar(c) {
				cleaned.WriteByte(c)
			}
		}
		if cleaned.Len() > 0 {
			parts = append(parts, cleaned.String())
		}
	}
	start := -1
	for i := range len(raw) {
		c := raw[i]
		if isTSIdentChar(c) || c == '.' || c == '/' || c == '-' {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			flush(raw[start:i])
			start = -1
		}
	}
	if start >= 0 {
		flush(raw[start:])
	}
	name := strings.Join(parts, "_")
	if name == "" {
		return "Type"
	}
	if name[0] >= '0' && name[0] <= '9' {
		return "_" + name
	}
	return name
}

func isTSIdent(s string) bool {
	if s == "" || (s[0] >= '0' && s[0] <= '9') {
		return false
	}
	for i := range len(s) {
		if !isTSIdentChar(s[i]) {
			return false
		}
	}
	return true
}

func isTSIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '$'
}

func (e *tsEmitter) structBody(t reflect.Type) string {
	var b strings.Builder
	b.WriteString("{\n")
	e.writeStructFields(&b, t)
	b.WriteString("}")
	return b.String()
}

func (e *tsEmitter) writeStructFields(b *strings.Builder, t reflect.Type) {
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		if f.Anonymous && tag == "" {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct && ft != timeReflectType && !implementsTextMarshaler(ft) {
				e.writeStructFields(b, ft)
				continue
			}
		}
		name := f.Name
		optional := false
		if tag != "" {
			parts := strings.Split(tag, ",")
			if parts[0] != "" {
				name = parts[0]
			}
			for _, opt := range parts[1:] {
				if opt == "omitempty" || opt == "omitzero" {
					optional = true
				}
			}
		}
		optMark := ""
		if optional {
			optMark = "?"
		}
		fmt.Fprintf(b, "  %s%s: %s;\n", formatTSPropName(name), optMark, e.tsType(f.Type))
	}
}

func formatTSPropName(name string) string {
	if isTSIdent(name) {
		return name
	}
	return fmt.Sprintf("%q", name)
}

// WriteTypes emits TypeScript definitions for all registered routes and actions.
func (a *App) WriteTypes(w io.Writer) error {
	e := newTSEmitter()

	routeTypes := make([]string, len(a.routes))
	for i, rt := range a.routes {
		routeTypes[i] = e.tsType(rt.dataType)
	}

	actionInTypes := make([]string, len(a.actions))
	actionOutTypes := make([]string, len(a.actions))
	for i, act := range a.actions {
		actionInTypes[i] = e.tsType(act.inType)
		actionOutTypes[i] = e.tsType(act.outType)
	}

	queryInTypes := make([]string, len(a.queries))
	queryOutTypes := make([]string, len(a.queries))
	for i, q := range a.queries {
		queryInTypes[i] = e.tsType(q.inType)
		queryOutTypes[i] = e.tsType(q.outType)
	}

	var buf bytes.Buffer
	buf.WriteString("// Code generated by github.com/yarlson/arc. DO NOT EDIT.\n\n")
	for _, t := range e.order {
		fmt.Fprintf(&buf, "export interface %s %s\n\n", e.named[t], e.defs[t])
	}

	buf.WriteString("export interface ArcRoutes {\n")
	for i, rt := range a.routes {
		fmt.Fprintf(&buf, "  %q: %s;\n", rt.ID, routeTypes[i])
	}
	buf.WriteString("}\n\n")

	buf.WriteString("export interface ArcActions {\n")
	for i, act := range a.actions {
		fmt.Fprintf(&buf, "  %q: { input: %s; output: %s };\n", act.name, actionInTypes[i], actionOutTypes[i])
	}
	buf.WriteString("}\n\n")

	buf.WriteString("export interface ArcQueries {\n")
	for i, q := range a.queries {
		fmt.Fprintf(&buf, "  %q: { input: %s; output: %s };\n", q.name, queryInTypes[i], queryOutTypes[i])
	}
	buf.WriteString("}\n\n")

	buf.WriteString("export interface ArcParams {\n")
	for _, rt := range a.routes {
		fmt.Fprintf(&buf, "  %q: %s;\n", rt.ID, paramsTSType(rt.Pattern))
	}
	buf.WriteString("}\n\n")

	var paths []string
	for _, rt := range a.routes {
		if rt.Pattern == "" || rt.IsLayout {
			continue
		}
		if p := patternTSPath(rt.Pattern); !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		paths = []string{"never"}
	}
	fmt.Fprintf(&buf, "export type ArcPath = %s;\n", strings.Join(paths, " | "))

	_, err := w.Write(buf.Bytes())
	return err
}

// WriteTypesFile writes generated TypeScript definitions to path, creating parent directories.
func (a *App) WriteTypesFile(path string) error {
	var buf bytes.Buffer
	if err := a.WriteTypes(&buf); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func paramsTSType(pattern string) string {
	var fields []string
	for segment := range strings.SplitSeq(pattern, "/") {
		if name, ok := pathWildcard(segment); ok {
			fields = append(fields, formatTSPropName(name)+": string")
		}
	}
	if len(fields) == 0 {
		return "Record<string, never>"
	}
	return "{ " + strings.Join(fields, "; ") + " }"
}

// patternTSPath converts a ServeMux page pattern to a TypeScript template
// literal type: "/projects/{id}/tasks" becomes `/projects/${string}/tasks`.
// A trailing slash matches every path below it, and "{$}" matches only the
// path that ends at the slash.
func patternTSPath(pattern string) string {
	exact := strings.HasSuffix(pattern, "/{$}")
	trimmed := strings.TrimSuffix(pattern, "{$}")
	segments := strings.Split(trimmed, "/")
	for i, segment := range segments {
		if _, ok := pathWildcard(segment); ok {
			segments[i] = "${string}"
			continue
		}
		segments[i] = strings.NewReplacer("\\", "\\\\", "`", "\\`", "${", "\\${").Replace(segment)
	}
	path := strings.Join(segments, "/")
	if !exact && strings.HasSuffix(trimmed, "/") {
		path += "${string}"
	}
	return "`" + path + "`"
}
