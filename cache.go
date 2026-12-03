package arc

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// CacheControl describes HTTP Cache-Control directives for a route loader response.
type CacheControl struct {
	MaxAge               time.Duration
	SMaxAge              time.Duration
	StaleWhileRevalidate time.Duration
	Private              bool
	Public               bool
	NoStore              bool
	NoCache              bool
}

// Cache attaches a static Cache-Control policy to a Layout or Page.
// Policies across a route chain are merged deterministically (most restrictive wins).
func Cache(cc CacheControl) RouteOption {
	return func(c *routeConfig) {
		copied := cc
		c.cache = &copied
	}
}

// SetCacheControl sets the Cache-Control policy for the current loader response.
// It overrides any static arc.Cache option on the same route, and merges with
// sibling routes in the chain using the most restrictive policy.
func SetCacheControl(ctx context.Context, cc CacheControl) {
	bag := responseBagFromContext(ctx)
	if bag == nil {
		return
	}
	copied := cc
	bag.mu.Lock()
	bag.cache = &copied
	bag.mu.Unlock()
}

// formatMergedCacheControl combines per-route policies deterministically:
//   - any NoStore wins for the entire response;
//   - any Private or Set-Cookie forces private (never public) and omits s-maxage;
//   - numeric lifetimes take the minimum across routes that set them.
func formatMergedCacheControl(policies []CacheControl, hasSetCookie bool) (value string, noStore bool, ok bool) {
	if len(policies) == 0 {
		return "", false, false
	}

	private := hasSetCookie
	public := false
	noCache := false
	var (
		hasMaxAge bool
		minMaxAge int
		hasSMax   bool
		minSMax   int
		hasSWR    bool
		minSWR    int
	)

	for _, p := range policies {
		if p.NoStore {
			return "no-store", true, true
		}
		if p.Private {
			private = true
		}
		if p.Public {
			public = true
		}
		if p.NoCache {
			noCache = true
		}
		if p.MaxAge > 0 {
			secs := int(p.MaxAge / time.Second)
			if !hasMaxAge || secs < minMaxAge {
				minMaxAge = secs
				hasMaxAge = true
			}
		}
		if p.SMaxAge > 0 {
			secs := int(p.SMaxAge / time.Second)
			if !hasSMax || secs < minSMax {
				minSMax = secs
				hasSMax = true
			}
		}
		if p.StaleWhileRevalidate > 0 {
			secs := int(p.StaleWhileRevalidate / time.Second)
			if !hasSWR || secs < minSWR {
				minSWR = secs
				hasSWR = true
			}
		}
	}

	var parts []string
	switch {
	case private:
		parts = append(parts, "private")
	case public:
		parts = append(parts, "public")
	}
	if noCache {
		parts = append(parts, "no-cache")
	}
	if hasMaxAge {
		parts = append(parts, fmt.Sprintf("max-age=%d", minMaxAge))
	}
	if hasSMax && !private {
		parts = append(parts, fmt.Sprintf("s-maxage=%d", minSMax))
	}
	if hasSWR {
		parts = append(parts, fmt.Sprintf("stale-while-revalidate=%d", minSWR))
	}
	if len(parts) == 0 {
		return "", false, false
	}
	return strings.Join(parts, ", "), false, true
}

func addVaryTokens(h http.Header, tokens ...string) {
	existing := make(map[string]bool)
	for _, val := range h.Values("Vary") {
		for tok := range strings.SplitSeq(val, ",") {
			tok = strings.TrimSpace(tok)
			if tok != "" {
				existing[strings.ToLower(tok)] = true
			}
		}
	}
	var missing []string
	for _, tok := range tokens {
		if !existing[strings.ToLower(tok)] {
			missing = append(missing, tok)
			existing[strings.ToLower(tok)] = true
		}
	}
	if len(missing) == 0 {
		return
	}
	cur := h.Get("Vary")
	if cur == "" {
		h.Set("Vary", strings.Join(missing, ", "))
		return
	}
	h.Set("Vary", cur+", "+strings.Join(missing, ", "))
}
