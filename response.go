package arc

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

type responseBagKey struct{}

type headerOp struct {
	key string
	val string
	set bool
}

type responseBag struct {
	mu      sync.Mutex
	headers []headerOp
	cookies []*http.Cookie
	cache   *CacheControl
	// caches accumulates per-route policies when bags are merged across a chain.
	caches []CacheControl
}

func newResponseBag() *responseBag {
	return &responseBag{}
}

func withResponseBag(ctx context.Context, bag *responseBag) context.Context {
	return context.WithValue(ctx, responseBagKey{}, bag)
}

func responseBagFromContext(ctx context.Context) *responseBag {
	bag, _ := ctx.Value(responseBagKey{}).(*responseBag)
	return bag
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
func SetHeader(ctx context.Context, key, value string) {
	if key == "" || isProtectedHeader(key) {
		return
	}
	bag := responseBagFromContext(ctx)
	if bag == nil {
		return
	}
	bag.mu.Lock()
	bag.headers = append(bag.headers, headerOp{key: key, val: value, set: true})
	bag.mu.Unlock()
}

// AddHeader appends a response header value for the current loader or action.
// Headers from parallel loaders are merged in route chain order (root to leaf).
// Framing headers (Content-Type, Content-Length, Transfer-Encoding) are ignored.
func AddHeader(ctx context.Context, key, value string) {
	if key == "" || isProtectedHeader(key) {
		return
	}
	bag := responseBagFromContext(ctx)
	if bag == nil {
		return
	}
	bag.mu.Lock()
	bag.headers = append(bag.headers, headerOp{key: key, val: value, set: false})
	bag.mu.Unlock()
}

// SetCookie adds a Set-Cookie header for the current loader or action.
// Cookies from parallel loaders are merged in route chain order (root to leaf).
func SetCookie(ctx context.Context, cookie *http.Cookie) {
	if cookie == nil {
		return
	}
	bag := responseBagFromContext(ctx)
	if bag == nil {
		return
	}
	copied := *cookie
	bag.mu.Lock()
	bag.cookies = append(bag.cookies, &copied)
	bag.mu.Unlock()
}

func mergeResponseBags(bags []*responseBag) *responseBag {
	merged := newResponseBag()
	for _, b := range bags {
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

func (b *responseBag) apply(dst http.Header) {
	b.applyInternal(dst, false)
}

func (b *responseBag) applyPage(dst http.Header) {
	b.applyInternal(dst, true)
}

func (b *responseBag) applyInternal(dst http.Header, includeCache bool) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, op := range b.headers {
		if isProtectedHeader(op.key) {
			continue
		}
		if op.set {
			dst.Set(op.key, op.val)
		} else {
			dst.Add(op.key, op.val)
		}
	}
	for _, c := range b.cookies {
		if v := c.String(); v != "" {
			dst.Add("Set-Cookie", v)
		}
	}
	if !includeCache {
		return
	}
	policies := b.caches
	if b.cache != nil {
		policies = append([]CacheControl{*b.cache}, policies...)
	}
	hasSetCookie := len(b.cookies) > 0 || len(dst.Values("Set-Cookie")) > 0
	if cc, noStore, ok := formatMergedCacheControl(policies, hasSetCookie); ok {
		dst.Set("Cache-Control", cc)
		if !noStore {
			addVaryTokens(dst, "Accept", "X-Arc-Loaded")
		}
	}
}

// applyCookiesToRequest updates req's Cookie header with cookies set or deleted
// by an action so same-round-trip revalidation loaders see the new cookie state.
func (b *responseBag) applyCookiesToRequest(req *http.Request) {
	if b == nil {
		return
	}
	b.mu.Lock()
	cookies := append([]*http.Cookie(nil), b.cookies...)
	b.mu.Unlock()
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
