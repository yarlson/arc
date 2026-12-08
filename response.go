package arc

import (
	"net/http"
	"strings"
	"sync"
	"time"
)

type headerOp struct {
	key string
	val string
	set bool
}

// Responder collects response headers, cookies, and cache directives for a
// single loader or action. Parallel loaders each receive their own Responder,
// and arc merges them deterministically in route chain order (root to leaf)
// before writing response headers.
type Responder struct {
	mu      sync.Mutex
	headers []headerOp
	cookies []*http.Cookie
	cache   *CacheControl
	// caches accumulates per-route policies when responders are merged across a chain.
	caches []CacheControl
}

func newResponder() *Responder {
	return &Responder{}
}

// isProtectedHeader blocks framing headers that would corrupt HTML or NDJSON responses.
func isProtectedHeader(key string) bool {
	switch http.CanonicalHeaderKey(key) {
	case "Content-Type", "Content-Length", "Transfer-Encoding":
		return true
	default:
		return false
	}
}

// SetHeader sets a response header for the current loader or action.
// Headers from parallel loaders are merged in route chain order (root to leaf).
// Framing headers (Content-Type, Content-Length, Transfer-Encoding) are ignored.
func (res *Responder) SetHeader(key, value string) {
	if res == nil || key == "" || isProtectedHeader(key) {
		return
	}
	res.mu.Lock()
	res.headers = append(res.headers, headerOp{key: key, val: value, set: true})
	res.mu.Unlock()
}

// AddHeader appends a response header value for the current loader or action.
// Headers from parallel loaders are merged in route chain order (root to leaf).
// Framing headers (Content-Type, Content-Length, Transfer-Encoding) are ignored.
func (res *Responder) AddHeader(key, value string) {
	if res == nil || key == "" || isProtectedHeader(key) {
		return
	}
	res.mu.Lock()
	res.headers = append(res.headers, headerOp{key: key, val: value, set: false})
	res.mu.Unlock()
}

// SetCookie adds a Set-Cookie header for the current loader or action.
// Cookies from parallel loaders are merged in route chain order (root to leaf).
func (res *Responder) SetCookie(cookie *http.Cookie) {
	if res == nil || cookie == nil {
		return
	}
	copied := *cookie
	res.mu.Lock()
	res.cookies = append(res.cookies, &copied)
	res.mu.Unlock()
}

// SetCacheControl sets the Cache-Control policy for the current loader response.
// It overrides any static arc.Cache option on the same route, and merges with
// sibling routes in the chain using the most restrictive policy.
func (res *Responder) SetCacheControl(cc CacheControl) {
	if res == nil {
		return
	}
	copied := cc
	res.mu.Lock()
	res.cache = &copied
	res.mu.Unlock()
}

// ClearClientCache instructs the client runtime to purge all cached route
// responses, prefetches, query cache entries, and history snapshots (for
// example after login, logout, or tenant switching).
func (res *Responder) ClearClientCache() {
	res.SetHeader("X-Arc-Clear-Cache", "1")
}

func mergeResponders(responders []*Responder) *Responder {
	merged := newResponder()
	for _, b := range responders {
		if b == nil {
			continue
		}
		b.mu.Lock()
		merged.headers = append(merged.headers, b.headers...)
		merged.cookies = append(merged.cookies, b.cookies...)
		if b.cache != nil {
			merged.caches = append(merged.caches, *b.cache)
		}
		merged.caches = append(merged.caches, b.caches...)
		b.mu.Unlock()
	}
	return merged
}

func (res *Responder) apply(dst http.Header) {
	res.applyInternal(dst, false)
}

func (res *Responder) applyPage(dst http.Header) {
	res.applyInternal(dst, true, "Accept", "X-Arc-Loaded", "X-Arc-Only")
}

func (res *Responder) applyQuery(dst http.Header) {
	res.applyInternal(dst, true, "Accept")
}

func (res *Responder) applyInternal(dst http.Header, includeCache bool, varyTokens ...string) {
	if res == nil {
		return
	}
	res.mu.Lock()
	defer res.mu.Unlock()
	for _, op := range res.headers {
		if isProtectedHeader(op.key) {
			continue
		}
		if op.set {
			dst.Set(op.key, op.val)
		} else {
			dst.Add(op.key, op.val)
		}
	}
	for _, c := range res.cookies {
		if v := c.String(); v != "" {
			dst.Add("Set-Cookie", v)
		}
	}
	if !includeCache {
		return
	}
	policies := res.caches
	if res.cache != nil {
		policies = append([]CacheControl{*res.cache}, policies...)
	}
	hasSetCookie := len(res.cookies) > 0 || len(dst.Values("Set-Cookie")) > 0
	if cc, noStore, ok := formatMergedCacheControl(policies, hasSetCookie); ok {
		dst.Set("Cache-Control", cc)
		if !noStore && len(varyTokens) > 0 {
			addVaryTokens(dst, varyTokens...)
		}
	}
}

// applyCookiesToRequest updates req's Cookie header with cookies set or deleted
// by an action so same-round-trip revalidation loaders see the new cookie state.
func (res *Responder) applyCookiesToRequest(req *http.Request) {
	if res == nil {
		return
	}
	res.mu.Lock()
	cookies := append([]*http.Cookie(nil), res.cookies...)
	res.mu.Unlock()
	if len(cookies) == 0 {
		return
	}

	now := time.Now()
	existing := req.Cookies()
	order := make([]string, 0, len(existing)+len(cookies))
	values := make(map[string]string, len(existing)+len(cookies))
	for _, c := range existing {
		if _, seen := values[c.Name]; !seen {
			order = append(order, c.Name)
		}
		values[c.Name] = c.Value
	}

	reqPath := req.URL.Path
	for _, c := range cookies {
		if c.Name == "" {
			continue
		}
		if c.Path != "" && !cookiePathMatches(c.Path, reqPath) {
			continue
		}
		if c.MaxAge < 0 || (!c.Expires.IsZero() && c.Expires.Before(now)) {
			delete(values, c.Name)
			continue
		}
		if _, seen := values[c.Name]; !seen {
			order = append(order, c.Name)
		}
		values[c.Name] = c.Value
	}

	req.Header.Del("Cookie")
	for _, name := range order {
		if val, ok := values[name]; ok {
			req.AddCookie(&http.Cookie{Name: name, Value: val})
			delete(values, name)
		}
	}
}

func cookiePathMatches(cookiePath, reqPath string) bool {
	if cookiePath == "" || cookiePath == "/" {
		return true
	}
	if reqPath == cookiePath {
		return true
	}
	if strings.HasPrefix(reqPath, cookiePath) {
		return strings.HasSuffix(cookiePath, "/") || reqPath[len(cookiePath)] == '/'
	}
	return false
}
