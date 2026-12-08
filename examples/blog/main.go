package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yarlson/arc"
)

//go:embed all:web/dist
var embeddedDist embed.FS

type SiteData struct {
	SiteName string `json:"siteName"`
}

type PostSummary struct {
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type IndexData struct {
	Posts []PostSummary `json:"posts"`
}

type Comment struct {
	ID        string    `json:"id"`
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
}

type PostData struct {
	Slug        string                 `json:"slug"`
	Title       string                 `json:"title"`
	Description string                 `json:"description"`
	Body        string                 `json:"body"`
	Comments    arc.Defer[[]Comment]   `json:"comments"`
}

type AddCommentInput struct {
	Slug   string `json:"slug"`
	Author string `json:"author"`
	Body   string `json:"body"`
}

type AddCommentOutput struct {
	ID string `json:"id"`
}

type blogStore struct {
	mu       sync.Mutex
	posts    map[string]PostData
	order    []string
	comments map[string][]Comment
}

func newBlogStore() *blogStore {
	return &blogStore{
		order: []string{"zero-cgo-react", "streaming-defer"},
		posts: map[string]PostData{
			"zero-cgo-react": {
				Slug:        "zero-cgo-react",
				Title:       "React 19 + Pure Go Without CGO",
				Description: "Ship one static Go binary with zero-waterfall data loading and dynamic SEO head tags.",
				Body:        "arc runs matched Go route loaders on the initial GET request and embeds window.__ARC_INIT__ straight into HTML.",
			},
			"streaming-defer": {
				Slug:        "streaming-defer",
				Title:       "Streaming Defer[T] into React Suspense",
				Description: "Bridge Go goroutines directly to React 19 use() promises over chunked HTTP responses.",
				Body:        "Wrap any slow query in arc.Async(ctx, fn). Go streams resolution frames over the open HTTP response without blocking initial paint.",
			},
		},
		comments: map[string][]Comment{
			"zero-cgo-react": {
				{ID: "c-1", Author: "Alex", Body: "Single binary deploys are so clean.", CreatedAt: time.Now().UTC()},
			},
		},
	}
}

func newBlogApp() *arc.App {
	store := newBlogStore()

	var opts []arc.Option
	if sub, err := fs.Sub(embeddedDist, "web/dist"); err == nil {
		opts = append(opts, arc.WithAssets(sub))
	}

	app := arc.New(opts...)

	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (SiteData, error) {
		return SiteData{SiteName: "Arc Engineering Blog"}, nil
	}, arc.Meta(func(d SiteData) arc.Head {
		return arc.Head{Title: d.SiteName}
	}))

	arc.Page(app, "/{$}", "index", func(ctx context.Context, w *arc.Responder, r *http.Request) (IndexData, error) {
		store.mu.Lock()
		defer store.mu.Unlock()
		list := make([]PostSummary, 0, len(store.order))
		for _, slug := range store.order {
			p := store.posts[slug]
			list = append(list, PostSummary{
				Slug:        p.Slug,
				Title:       p.Title,
				Description: p.Description,
			})
		}
		return IndexData{Posts: list}, nil
	}, arc.Parent(root), arc.Meta(func(d IndexData) arc.Head {
		return arc.Head{
			Title:       "Arc Engineering Blog",
			Description: "Articles on Go-first fullstack React architecture.",
			OGTitle:     "Arc Engineering Blog",
		}
	}))

	arc.Page(app, "/posts/{slug}", "post", func(ctx context.Context, w *arc.Responder, r *http.Request) (PostData, error) {
		slug := r.PathValue("slug")
		store.mu.Lock()
		p, ok := store.posts[slug]
		store.mu.Unlock()
		if !ok {
			return PostData{}, arc.Redirect("/", http.StatusFound)
		}

		p.Comments = arc.Async(ctx, func(ctx context.Context) ([]Comment, error) {
			store.mu.Lock()
			copied := append([]Comment(nil), store.comments[slug]...)
			store.mu.Unlock()
			return copied, nil
		})
		return p, nil
	}, arc.Parent(root), arc.Meta(func(p PostData) arc.Head {
		return arc.Head{
			Title:       p.Title + " · Arc Blog",
			Description: p.Description,
			Canonical:   "https://example.com/posts/" + p.Slug,
			OGTitle:     p.Title,
		}
	}))

	arc.Action(app, "comments.add", func(ctx context.Context, w *arc.Responder, r *http.Request, in AddCommentInput) (AddCommentOutput, error) {
		author := strings.TrimSpace(in.Author)
		body := strings.TrimSpace(in.Body)
		if author == "" || body == "" {
			return AddCommentOutput{}, arc.ActionError("author and body are required")
		}
		store.mu.Lock()
		defer store.mu.Unlock()
		if _, ok := store.posts[in.Slug]; !ok {
			return AddCommentOutput{}, arc.ActionError("post not found")
		}
		id := fmt.Sprintf("c-%d", len(store.comments[in.Slug])+1)
		store.comments[in.Slug] = append(store.comments[in.Slug], Comment{
			ID:        id,
			Author:    author,
			Body:      body,
			CreatedAt: time.Now().UTC(),
		})
		return AddCommentOutput{ID: id}, nil
	})

	return app
}

func main() {
	if err := newBlogApp().Run(":8081"); err != nil {
		log.Fatal(err)
	}
}
