package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var arcRoutesKey = regexp.MustCompile(`^\s*"((?:[^"\\]|\\.)*)":`)

// goRouteIDs returns the keys of the ArcRoutes interface in generated types.
func goRouteIDs(types []byte) []string {
	_, body, ok := strings.Cut(string(types), "export interface ArcRoutes {\n")
	if !ok {
		return nil
	}
	body, _, _ = strings.Cut(body, "\n}")
	var ids []string
	for line := range strings.SplitSeq(body, "\n") {
		if m := arcRoutesKey.FindStringSubmatch(line); m != nil {
			ids = append(ids, m[1])
		}
	}
	return ids
}

// findDefineRoutes returns the keys of the first defineRoutes({ ... }) call in
// the .ts and .tsx files below dir.
func findDefineRoutes(dir string) (keys []string, file string, err error) {
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if file != "" || !(strings.HasSuffix(path, ".tsx") || strings.HasSuffix(path, ".ts")) {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		found, ok, parseErr := defineRoutesKeys(string(src))
		if !ok {
			return nil
		}
		if parseErr != nil {
			return fmt.Errorf("%s: %w", path, parseErr)
		}
		keys, file = found, path
		return nil
	})
	if err == nil && file == "" {
		err = errors.New("no defineRoutes({ ... }) call found")
	}
	return keys, file, err
}

// defineRoutesKeys reads the object literal passed to defineRoutes in src. It
// reports ok=false when src has no such call, and an error when the literal
// uses a form it cannot read, such as a spread or a computed key.
func defineRoutesKeys(src string) (keys []string, ok bool, err error) {
	start := strings.Index(src, "defineRoutes(")
	if start < 0 {
		return nil, false, nil
	}
	rest := strings.TrimLeft(src[start+len("defineRoutes("):], " \t\r\n")
	if !strings.HasPrefix(rest, "{") {
		return nil, true, errors.New("defineRoutes argument is not an object literal")
	}
	body, err := objectBody(rest)
	if err != nil {
		return nil, true, err
	}
	body = stripComments(body)
	for _, entry := range splitTopLevel(body) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		key, _, _ := strings.Cut(entry, ":")
		key = strings.TrimSpace(key)
		switch {
		case strings.HasPrefix(key, "..."), strings.HasPrefix(key, "["):
			return nil, true, fmt.Errorf("cannot check %q in defineRoutes", key)
		case len(key) >= 2 && (key[0] == '"' || key[0] == '\'') && key[len(key)-1] == key[0]:
			key = key[1 : len(key)-1]
		}
		keys = append(keys, key)
	}
	return keys, true, nil
}

// objectBody returns the text between the braces of the object literal that
// starts src, skipping nested brackets and strings.
func objectBody(src string) (string, error) {
	depth := 0
	var quote byte
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '{' || c == '(' || c == '[':
			depth++
		case c == '}' || c == ')' || c == ']':
			depth--
			if depth == 0 {
				return src[1:i], nil
			}
		}
	}
	return "", errors.New("unterminated defineRoutes object")
}

// splitTopLevel splits an object body at commas that are not nested.
func splitTopLevel(body string) []string {
	var parts []string
	depth, last := 0, 0
	var quote byte
	for i := 0; i < len(body); i++ {
		c := body[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '{' || c == '(' || c == '[':
			depth++
		case c == '}' || c == ')' || c == ']':
			depth--
		case c == ',' && depth == 0:
			parts = append(parts, body[last:i])
			last = i + 1
		}
	}
	return append(parts, body[last:])
}

// checkRouteParity compares Go route IDs with the defineRoutes keys.
func checkRouteParity(goIDs, clientKeys []string) error {
	var missing, extra []string
	for _, id := range goIDs {
		if !slices.Contains(clientKeys, id) {
			missing = append(missing, id)
		}
	}
	for _, key := range clientKeys {
		if !slices.Contains(goIDs, key) {
			extra = append(extra, key)
		}
	}
	var problems []string
	if len(missing) > 0 {
		problems = append(problems, "Go routes without a component: "+strings.Join(missing, ", "))
	}
	if len(extra) > 0 {
		problems = append(problems, "components without a Go route: "+strings.Join(extra, ", "))
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// stripComments removes // and /* */ comments outside string literals.
func stripComments(src string) string {
	var b strings.Builder
	var quote byte
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case quote != 0:
			b.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				b.WriteByte(src[i])
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
			b.WriteByte(c)
		case strings.HasPrefix(src[i:], "//"):
			end := strings.IndexByte(src[i:], '\n')
			if end < 0 {
				return b.String()
			}
			i += end - 1
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return b.String()
			}
			i += end + 3
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
