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

type RootData struct {
	User     string        `json:"user"`
	Projects []ProjectData `json:"projects"`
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
	ProjectID string `json:"projectId"`
	Title     string `json:"title"`
}

type ToggleTaskInput struct {
	ProjectID string `json:"projectId"`
	TaskID    string `json:"taskId"`
}

type CreateTaskOutput struct {
	ID string `json:"id"`
}

// projects is the fixed list the sidebar shows.
var projects = []ProjectData{
	{ID: "demo", Name: "Demo"},
	{ID: "arc", Name: "Arc Framework"},
	{ID: "website", Name: "Marketing Website"},
}

func projectName(id string) string {
	for _, p := range projects {
		if p.ID == id {
			return p.Name
		}
	}
	return "Project " + strings.ToUpper(id)
}

// taskStore keeps each project's tasks in memory.
type taskStore struct {
	mu     sync.Mutex
	tasks  map[string][]Task
	nextID int
}

func (s *taskStore) list(projectID string) []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A non-nil slice, so a project without tasks encodes as [] instead of null.
	return append([]Task{}, s.tasks[projectID]...)
}

func (s *taskStore) add(projectID, title string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	id := fmt.Sprintf("t-%d", s.nextID)
	s.tasks[projectID] = append(s.tasks[projectID], Task{ID: id, Title: title, CreatedAt: time.Now().UTC()})
	return id
}

func (s *taskStore) toggle(projectID, taskID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, t := range s.tasks[projectID] {
		if t.ID == taskID {
			s.tasks[projectID][i].Done = !t.Done
			return true
		}
	}
	return false
}

func newApp() *arc.App {
	now := time.Now().UTC()
	store := &taskStore{
		tasks: map[string][]Task{
			"demo": {
				{ID: "t-1", Title: "Ship single-binary Go + React app", Done: true, CreatedAt: now},
				{ID: "t-2", Title: "Verify zero CGO build", Done: false, CreatedAt: now},
			},
			"arc": {
				{ID: "t-3", Title: "Release v0.2.0", Done: true, CreatedAt: now},
			},
		},
		nextID: 3,
	}

	var opts []arc.Option
	if sub, err := fs.Sub(embeddedDist, "web/dist"); err == nil {
		opts = append(opts, arc.WithAssets(sub))
	}

	app := arc.New(opts...)

	root := arc.Layout(app, "/", "root", func(ctx context.Context, w *arc.Responder, r *http.Request) (RootData, error) {
		return RootData{User: "Yaroslav", Projects: projects}, nil
	}, arc.Meta(func(d RootData) arc.Head {
		return arc.Head{Title: "Arc Tasks"}
	}))

	arc.Page(app, "/{$}", "home", func(ctx context.Context, w *arc.Responder, r *http.Request) (struct{}, error) {
		return struct{}{}, arc.Redirect("/projects/demo/tasks", http.StatusFound)
	}, arc.Parent(root))

	proj := arc.Layout(app, "/projects/{id}", "project", func(ctx context.Context, w *arc.Responder, r *http.Request) (ProjectData, error) {
		id := r.PathValue("id")
		return ProjectData{ID: id, Name: projectName(id)}, nil
	}, arc.Parent(root))

	arc.Page(app, "/projects/{id}/tasks", "tasks", func(ctx context.Context, w *arc.Responder, r *http.Request) (TasksData, error) {
		copied := store.list(r.PathValue("id"))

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

	arc.Page(app, "/projects/{id}/settings", "settings", func(ctx context.Context, w *arc.Responder, r *http.Request) (SettingsData, error) {
		return SettingsData{Region: "eu-central-1"}, nil
	}, arc.Parent(proj), arc.Meta(func(d SettingsData) arc.Head {
		return arc.Head{Title: "Settings · Arc"}
	}))

	arc.Action(app, "tasks.create", func(ctx context.Context, w *arc.Responder, r *http.Request, in CreateTaskInput) (CreateTaskOutput, error) {
		title := strings.TrimSpace(in.Title)
		if title == "" {
			return CreateTaskOutput{}, arc.ActionError("title is required")
		}
		return CreateTaskOutput{ID: store.add(in.ProjectID, title)}, nil
	})

	arc.Action(app, "tasks.toggle", func(ctx context.Context, w *arc.Responder, r *http.Request, in ToggleTaskInput) (struct{}, error) {
		if !store.toggle(in.ProjectID, in.TaskID) {
			return struct{}{}, arc.ActionError("task not found")
		}
		return struct{}{}, nil
	})

	return app
}

func main() {
	if err := newApp().Run(":8080"); err != nil {
		log.Fatal(err)
	}
}
