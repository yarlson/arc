package arc_test

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yarlson/arc"
)

type treeNode struct {
	Label    string     `json:"label"`
	Secret   string     `json:"-"`
	Children []treeNode `json:"children,omitempty"`
}

type tgStats struct {
	Completed int `json:"completed"`
}

type embeddedBase struct {
	ID string `json:"id"`
}

type tgPageData struct {
	embeddedBase
	FirstName string              `json:"first-name"`
	Raw       []byte              `json:"raw"`
	Note      *string             `json:"note,omitempty"`
	UpdatedAt time.Time           `json:"updatedAt"`
	Tree      treeNode            `json:"tree"`
	Stats     arc.Defer[tgStats]  `json:"stats"`
}

func TestWriteTypesEmitsRoutesActionsDeferAndRecursiveStructs(t *testing.T) {
	app := arc.New()
	arc.Page(app, "/tg", "tg", func(ctx context.Context, r *http.Request) (tgPageData, error) {
		return tgPageData{}, nil
	})
	arc.Action(app, "tg.save", func(ctx context.Context, r *http.Request, in createTaskIn) (createTaskOut, error) {
		return createTaskOut{}, nil
	})

	var buf bytes.Buffer
	if err := app.WriteTypes(&buf); err != nil {
		t.Fatalf("WriteTypes failed: %v", err)
	}
	got := buf.String()

	checks := []string{
		"export interface treeNode {",
		"children?: treeNode[];",
		"export interface tgStats {",
		"completed: number;",
		"id: string;",
		`"first-name": string;`,
		"raw: string;",
		"note?: string | null;",
		"updatedAt: string;",
		"stats: Promise<tgStats>;",
		`"tg": tgPageData;`,
		`"tg.save": { input: createTaskIn; output: createTaskOut };`,
	}
	for _, want := range checks {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in generated types:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Secret") {
		t.Errorf("json:\"-\" field leaked into generated types:\n%s", got)
	}
}
