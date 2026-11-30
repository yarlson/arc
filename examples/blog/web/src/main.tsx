import React, { Suspense, use, useState } from "react";
import { createRoot } from "react-dom/client";
import {
  ArcProvider,
  Form,
  Link,
  Outlet,
  createTypedHooks,
  defineRoutes,
} from "@yarlson/arc";
import type { ArcActions, ArcRoutes, Comment } from "./arc.gen";

const { useLoaderData } = createTypedHooks<ArcRoutes, ArcActions>();

function BlogLayout() {
  const site = useLoaderData("root");
  return (
    <div style={{ fontFamily: "Georgia, serif", maxWidth: 720, margin: "2rem auto", padding: "0 1rem" }}>
      <header style={{ borderBottom: "1px solid #e5e7eb", paddingBottom: "0.75rem", marginBottom: "1.5rem" }}>
        <Link to="/" style={{ fontSize: "1.25rem", fontWeight: 700, textDecoration: "none", color: "inherit" }}>
          {site.siteName}
        </Link>
      </header>
      <Outlet />
    </div>
  );
}

function IndexPage() {
  const data = useLoaderData("index");
  return (
    <main>
      {data.posts.map((post) => (
        <article key={post.slug} style={{ marginBottom: "1.5rem" }}>
          <h2 style={{ marginBottom: "0.25rem" }}>
            <Link to={`/posts/${post.slug}`}>{post.title}</Link>
          </h2>
          <p style={{ margin: 0, color: "#4b5563" }}>{post.description}</p>
        </article>
      ))}
    </main>
  );
}

function CommentsList({ promise }: { promise: Promise<Comment[]> }) {
  const comments = use(promise);
  if (comments.length === 0) return <p>No comments yet.</p>;
  return (
    <ul>
      {comments.map((c) => (
        <li key={c.id}>
          <strong>{c.author}:</strong> {c.body}
        </li>
      ))}
    </ul>
  );
}

function PostPage() {
  const post = useLoaderData("post");
  const [errMsg, setErrMsg] = useState<string | null>(null);

  return (
    <article>
      <h1>{post.title}</h1>
      <p>{post.body}</p>
      <hr />
      <h3>Comments</h3>
      <Suspense fallback={<p>Streaming comments...</p>}>
        <CommentsList promise={post.comments} />
      </Suspense>
      <Form
        action="comments.add"
        onResult={(res) => setErrMsg(res.ok ? null : (res.error ?? "failed"))}
        style={{ display: "flex", flexDirection: "column", gap: "0.5rem", maxWidth: 420 }}
      >
        <input type="hidden" name="slug" value={post.slug} />
        <input name="author" placeholder="Your name" required />
        <textarea name="body" placeholder="Write a comment..." required />
        {errMsg && <p style={{ color: "#dc2626", margin: 0 }}>{errMsg}</p>}
        <button type="submit">Post Comment</button>
      </Form>
    </article>
  );
}

const routes = defineRoutes({
  root: BlogLayout,
  index: IndexPage,
  post: PostPage,
});

createRoot(document.getElementById("root")!).render(<ArcProvider routes={routes} />);
