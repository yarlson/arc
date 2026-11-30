import React, { Suspense, use, useState } from "react";
import { createRoot } from "react-dom/client";
import {
  ArcProvider,
  Form,
  Link,
  Outlet,
  createTypedHooks,
  defineRoutes,
  useNavigation,
} from "@yarlson/arc";
import type { ArcActions, ArcRoutes, Stats } from "./arc.gen";

const { useLoaderData } = createTypedHooks<ArcRoutes, ArcActions>();

function RootLayout() {
  const data = useLoaderData("root");
  const { navigating } = useNavigation();
  const [sidebarOpen, setSidebarOpen] = useState(true);

  return (
    <div style={{ fontFamily: "system-ui, sans-serif", maxWidth: 720, margin: "2rem auto", padding: "0 1rem" }}>
      <header style={{ display: "flex", justifyContent: "space-between", alignItems: "center", borderBottom: "1px solid #e5e7eb", paddingBottom: "0.75rem" }}>
        <div>
          <strong>Arc Tasks</strong> — {data.user} {navigating ? "(loading...)" : ""}
        </div>
        <button onClick={() => setSidebarOpen((v) => !v)}>
          Sidebar: {sidebarOpen ? "open" : "closed"}
        </button>
      </header>
      <Outlet />
    </div>
  );
}

function ProjectLayout() {
  const data = useLoaderData("project");
  return (
    <section>
      <h1>{data.name}</h1>
      <nav style={{ display: "flex", gap: "1rem", marginBottom: "1rem" }}>
        <Link to={`/projects/${data.id}/tasks`}>Tasks</Link>
        <Link to={`/projects/${data.id}/settings`}>Settings</Link>
      </nav>
      <Outlet />
    </section>
  );
}

function StatsBadge({ promise }: { promise: Promise<Stats> }) {
  const stats = use(promise);
  return (
    <p>
      Completed: <strong>{stats.completed} / {stats.total}</strong>
    </p>
  );
}

function TasksPage() {
  const data = useLoaderData("tasks");
  return (
    <main>
      <ul>
        {data.tasks.map((t) => (
          <li key={t.id}>
            {t.done ? "[x]" : "[ ]"} {t.title}
          </li>
        ))}
      </ul>
      <Suspense fallback={<p>Loading stats...</p>}>
        <StatsBadge promise={data.stats} />
      </Suspense>
      <Form action="tasks.create" style={{ display: "flex", gap: "0.5rem", marginTop: "1rem" }}>
        <input name="title" placeholder="New task title" required />
        <button type="submit">Add Task</button>
      </Form>
    </main>
  );
}

function SettingsPage() {
  const data = useLoaderData("settings");
  return <main>Region: <code>{data.region}</code></main>;
}

const routes = defineRoutes({
  root: RootLayout,
  project: ProjectLayout,
  tasks: TasksPage,
  settings: SettingsPage,
});

createRoot(document.getElementById("root")!).render(<ArcProvider routes={routes} />);
