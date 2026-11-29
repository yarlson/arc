package main

import (
	"context"
	"embed"
	"errors"
	"flag"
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

type RootData struct {
	User string `json:"user"`
}

type ProjectData struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Task struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Done      bool      `json:"done"`
	CreatedAt time.Time `json:"createdAt"`
}

type Stats struct {
	Completed int `json:"completed"`
	Total     int `json:"total"`
}

type TasksData struct {
	Tasks []Task           `json:"tasks"`
	Stats arc.Defer[Stats] `json:"stats"`
}

type SettingsData struct {
	Region string `json:"region"`
}

type CreateTaskInput struct {
	Title string `json:"title"`
}

type CreateTaskOutput struct {
	ID string `json:"id"`
}

type taskStore struct {
	mu    sync.Mutex
	tasks []Task
}

func newApp(devOrigin string) *arc.App {
	store := &taskStore{
		tasks: []Task{
			{ID: "t-1", Title: "Ship single-binary Go + React app", Done: true, CreatedAt: time.Now().UTC()},
			{ID: "t-2", Title: "Verify zero CGO build", Done: false, CreatedAt: time.Now().UTC()},
		},
	}

	var opts []arc.Option
	if devOrigin != "" {
		opts = append(opts, arc.WithDevServer(devOrigin, "src/main.tsx"))
	} else if sub, err := fs.Sub(embeddedDist, "web/dist"); err == nil {
		opts = append(opts, arc.WithAssets(sub))
	}

	app := arc.New(opts...)

	root := arc.Layout(app, "/", "root", func(ctx context.Context, r *http.Request) (RootData, error) {
		return RootData{User: "Yaroslav"}, nil
	}, arc.Meta(func(d RootData) arc.Head {
		return arc.Head{Title: "Arc Tasks"}
	}))

	arc.Page(app, "/{$}", "home", func(ctx context.Context, r *http.Request) (struct{}, error) {
		return struct{}{}, arc.Redirect("/projects/demo/tasks", http.StatusFound)
	}, arc.Parent(root))

	proj := arc.Layout(app, "/projects/{id}", "project", func(ctx context.Context, r *http.Request) (ProjectData, error) {
		id := r.PathValue("id")
		return ProjectData{ID: id, Name: "Project " + strings.ToUpper(id)}, nil
	}, arc.Parent(root))

	arc.Page(app, "/projects/{id}/tasks", "tasks", func(ctx context.Context, r *http.Request) (TasksData, error) {
		store.mu.Lock()
		copied := append([]Task(nil), store.tasks...)
		store.mu.Unlock()

		return TasksData{
			Tasks: copied,
			Stats: arc.Async(ctx, func(ctx context.Context) (Stats, error) {
				completed := 0
				for _, t := range copied {
					if t.Done {
						completed++
					}
				}
				return Stats{Completed: completed, Total: len(copied)}, nil
			}),
		}, nil
	}, arc.Parent(proj), arc.Meta(func(d TasksData) arc.Head {
		return arc.Head{
			Title:       "Tasks · Arc",
			Description: fmt.Sprintf("%d tasks loaded from Go", len(d.Tasks)),
		}
	}))

	arc.Page(app, "/projects/{id}/settings", "settings", func(ctx context.Context, r *http.Request) (SettingsData, error) {
		return SettingsData{Region: "eu-central-1"}, nil
	}, arc.Parent(proj), arc.Meta(func(d SettingsData) arc.Head {
		return arc.Head{Title: "Settings · Arc"}
	}))

	arc.Action(app, "tasks.create", func(ctx context.Context, r *http.Request, in CreateTaskInput) (CreateTaskOutput, error) {
		title := strings.TrimSpace(in.Title)
		if title == "" {
			return CreateTaskOutput{}, errors.New("title is required")
		}
		store.mu.Lock()
		id := fmt.Sprintf("t-%d", len(store.tasks)+1)
		store.tasks = append(store.tasks, Task{
			ID:        id,
			Title:     title,
			Done:      false,
			CreatedAt: time.Now().UTC(),
		})
		store.mu.Unlock()
		return CreateTaskOutput{ID: id}, nil
	})

	return app
}

func main() {
	addr := flag.String("addr", ":8080", "HTTP listen address")
	devOrigin := flag.String("dev", "", "Vite dev server origin (e.g. http://localhost:5173)")
	typegenPath := flag.String("typegen", "", "Write generated TypeScript types to path and exit")
	flag.Parse()

	app := newApp(*devOrigin)
	if *typegenPath != "" {
		if err := app.WriteTypesFile(*typegenPath); err != nil {
			log.Fatalf("typegen failed: %v", err)
		}
		return
	}

	log.Printf("arc tasks listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, app.Handler()))
}
