import React, { Suspense, use, useState } from "react";
import { createRoot } from "react-dom/client";
import {
  ArcProvider,
  Form,
  Link,
  Outlet,
  defineRoutes,
  useLoaderData,
  useNavigation,
} from "@yarlson/arc";
import type { ArcRoutes, Stats } from "./arc.gen";

function RootLayout() {
  const data = useLoaderData<ArcRoutes["root"]>();
  const { navigating } = useNavigation();
  const [sidebarOpen, setSidebarOpen] = useState(true);

  return (
    <div>
      <header>
        <strong>Arc Tasks</strong> — {data.user} {navigating ? "(loading...)" : ""}
        <button onClick={() => setSidebarOpen((v) => !v)}>
          Sidebar: {sidebarOpen ? "open" : "closed"}
        </button>
      </header>
      <Outlet />
    </div>
  );
}

function ProjectLayout() {
  const data = useLoaderData<ArcRoutes["project"]>();
  return (
    <section>
      <h1>{data.name}</h1>
      <nav>
        <Link to={`/projects/${data.id}/tasks`}>Tasks</Link>{" | "}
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
      Completed: {stats.completed} / {stats.total}
    </p>
  );
}

function TasksPage() {
  const data = useLoaderData<ArcRoutes["tasks"]>();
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
      <Form action="tasks.create">
        <input name="title" placeholder="New task title" required />
        <button type="submit">Add Task</button>
      </Form>
    </main>
  );
}

function SettingsPage() {
  const data = useLoaderData<ArcRoutes["settings"]>();
  return <main>Region: {data.region}</main>;
}

const routes = defineRoutes({
  root: RootLayout,
  project: ProjectLayout,
  tasks: TasksPage,
  settings: SettingsPage,
});

createRoot(document.getElementById("root")!).render(<ArcProvider routes={routes} />);
