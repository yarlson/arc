import { Suspense, use, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import {
  ArcProvider,
  Outlet,
  createTypedHooks,
  defineRoutes,
  useNavigation,
  useParams,
} from "@yarlson/arc";
import type { ArcActions, ArcParams, ArcPath, ArcRoutes, Stats } from "./arc.gen";
import "./styles.css";

const { useLoaderData, Link, Form } = createTypedHooks<ArcRoutes, ArcActions, ArcParams, ArcPath>();

function RootLayout() {
  const data = useLoaderData("root");
  const { navigating } = useNavigation();
  const { id: activeProject } = useParams();
  // Layout state: it survives soft navigation between projects and pages.
  const [sidebarOpen, setSidebarOpen] = useState(true);

  return (
    <div className={`shell ${sidebarOpen ? "" : "shell--collapsed"}`}>
      <header className="topbar">
        <button
          className="icon-button"
          onClick={() => setSidebarOpen((open) => !open)}
          aria-label={sidebarOpen ? "Hide sidebar" : "Show sidebar"}
          aria-expanded={sidebarOpen}
        >
          ☰
        </button>
        <span className="brand">Arc Tasks</span>
        <span className={`spinner ${navigating ? "spinner--on" : ""}`} aria-hidden />
        <span className="user">{data.user}</span>
      </header>
      {sidebarOpen && (
        <nav className="sidebar" aria-label="Projects">
          <div className="sidebar__title">Projects</div>
          {data.projects.map((p) => (
            <Link
              key={p.id}
              to={`/projects/${p.id}/tasks`}
              className={`sidebar__link ${p.id === activeProject ? "sidebar__link--active" : ""}`}
            >
              {p.name}
            </Link>
          ))}
        </nav>
      )}
      <main className="content">
        <Outlet />
      </main>
    </div>
  );
}

function ProjectLayout() {
  const data = useLoaderData("project");
  const { url } = useNavigation();
  const tab = (path: ArcPath, label: string) => (
    <Link to={path} className={`tab ${url === path ? "tab--active" : ""}`}>
      {label}
    </Link>
  );
  return (
    <section>
      <h1 className="title">{data.name}</h1>
      <div className="tabs">
        {tab(`/projects/${data.id}/tasks`, "Tasks")}
        {tab(`/projects/${data.id}/settings`, "Settings")}
      </div>
      <Outlet />
    </section>
  );
}

function Progress({ promise }: { promise: Promise<Stats> }) {
  const stats = use(promise);
  const percent = stats.total === 0 ? 0 : Math.round((stats.completed / stats.total) * 100);
  return (
    <div className="progress">
      <div className="progress__bar">
        <div className="progress__fill" style={{ width: `${percent}%` }} />
      </div>
      <span className="progress__label">
        {stats.completed} of {stats.total} done
      </span>
    </div>
  );
}

function TasksPage() {
  const data = useLoaderData("tasks");
  const { id: projectId } = useParams("tasks");
  const formRef = useRef<HTMLFormElement | null>(null);
  const [error, setError] = useState<string | null>(null);

  return (
    <div className="card">
      <Suspense fallback={<div className="progress progress--loading">Counting tasks…</div>}>
        <Progress promise={data.stats} />
      </Suspense>

      {data.tasks.length === 0 ? (
        <p className="empty">No tasks yet. Add the first one below.</p>
      ) : (
        <ul className="tasks">
          {data.tasks.map((t) => (
            <li key={t.id} className={`task ${t.done ? "task--done" : ""}`}>
              <Form action="tasks.toggle" className="task__toggle">
                <input type="hidden" name="projectId" value={projectId} />
                <input type="hidden" name="taskId" value={t.id} />
                <button className="checkbox" aria-label={t.done ? "Mark as not done" : "Mark as done"}>
                  {t.done ? "✓" : ""}
                </button>
              </Form>
              <span className="task__title">{t.title}</span>
              <time className="task__date" dateTime={t.createdAt}>
                {new Date(t.createdAt).toLocaleDateString()}
              </time>
            </li>
          ))}
        </ul>
      )}

      <Form
        action="tasks.create"
        className="add"
        onSubmit={(e) => {
          formRef.current = e.currentTarget;
        }}
        onResult={(res) => {
          setError(res.ok ? null : (res.error ?? "Could not add the task"));
          if (res.ok) formRef.current?.reset();
        }}
      >
        <input type="hidden" name="projectId" value={projectId} />
        <input className="input" name="title" placeholder="What needs to be done?" required />
        <button className="button" type="submit">
          Add task
        </button>
      </Form>
      {error && <p className="error">{error}</p>}
    </div>
  );
}

function SettingsPage() {
  const data = useLoaderData("settings");
  return (
    <div className="card">
      <dl className="settings">
        <dt>Region</dt>
        <dd>
          <code>{data.region}</code>
        </dd>
      </dl>
    </div>
  );
}

const routes = defineRoutes({
  root: RootLayout,
  project: ProjectLayout,
  tasks: TasksPage,
  settings: SettingsPage,
});

createRoot(document.getElementById("root")!).render(<ArcProvider routes={routes} />);
