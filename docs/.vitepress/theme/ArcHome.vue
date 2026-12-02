<script setup lang="ts">
import { withBase } from "vitepress";

const steps = [
  {
    title: "Page load",
    text: "Go runs the matched loaders in parallel and puts their data and the <head> tags in the HTML. Slow values stream in as they finish.",
  },
  {
    title: "Navigation",
    text: "Go runs only the loaders that changed. Layouts that stay on screen keep their React state.",
  },
  {
    title: "Action",
    text: "A form posts to a Go action with CSRF protection, and the page data reloads in the same response.",
  },
];

const features = [
  {
    title: "Types from your Go structs",
    text: "Save a .go file and arc regenerates TypeScript types for loader data, route params, links, and actions.",
  },
  {
    title: "Layouts that keep their state",
    text: "Nested layouts render through <Outlet>. On navigation, unchanged layouts skip their loaders and stay mounted.",
  },
  {
    title: "Actions secure by default",
    text: "Every action gets CSRF protection, a body size limit, 422 validation errors, and a 303 fallback without JavaScript.",
  },
  {
    title: "One dev server, one port",
    text: "arc dev serves Go and Vite together, rebuilds Go on save, and shows build errors and panics in the browser.",
  },
];
</script>

<template>
  <main class="arc-home">
    <section class="hero">
      <h1 class="hero-title">Fullstack React<br />with a Go backend</h1>
      <p class="hero-lede">
        No REST boilerplate, no fetch waterfalls, and no Node.js in production. Write loaders and actions in Go,
        get generated TypeScript types, and ship one binary.
      </p>
      <div class="hero-actions">
        <a class="pill pill-solid" :href="withBase('/getting-started')">Get started</a>
        <a class="pill pill-line" href="https://github.com/yarlson/arc">View on GitHub</a>
      </div>
      <p class="hero-install"><code>go run github.com/yarlson/arc/cmd/arc@v0.2.0 new hello</code></p>
    </section>

    <section class="bridge" aria-labelledby="bridge-title">
      <h2 id="bridge-title" class="visually-hidden">A Go loader and the React page that reads it</h2>
      <div class="bridge-arc" aria-hidden="true"><span class="bridge-label">TasksData</span></div>
      <div class="bridge-panes">
        <figure class="pane">
          <figcaption>main.go</figcaption>
          <div class="pane-code vp-doc"><slot name="go" /></div>
        </figure>
        <div class="bridge-link" aria-hidden="true"><span class="bridge-label">TasksData</span></div>
        <figure class="pane">
          <figcaption>web/src/main.tsx</figcaption>
          <div class="pane-code vp-doc"><slot name="react" /></div>
        </figure>
      </div>
      <p class="bridge-caption">
        The loader's return type becomes the type of <code>useLoaderData("tasks")</code>. The first response
        carries the tasks, and <code>stats</code> streams into the <code>&lt;Suspense&gt;</code> boundary when the
        query finishes.
      </p>
    </section>

    <section class="steps" aria-labelledby="steps-title">
      <h2 id="steps-title" class="section-title">How a request flows</h2>
      <ol class="steps-list">
        <li v-for="step in steps" :key="step.title" class="step">
          <h3>{{ step.title }}</h3>
          <p>{{ step.text }}</p>
        </li>
      </ol>
    </section>

    <section class="features" aria-labelledby="features-title">
      <h2 id="features-title" class="section-title">What you stop writing</h2>
      <ul class="features-list">
        <li v-for="feature in features" :key="feature.title" class="feature">
          <h3>{{ feature.title }}</h3>
          <p>{{ feature.text }}</p>
        </li>
      </ul>
    </section>

    <section class="ship">
      <div class="ship-inner">
        <div class="ship-text">
          <h2>Ship one binary</h2>
          <p>
            The Go executable embeds your Vite bundle. Production runs no Node.js or Bun, and the frontend and
            backend always ship together.
          </p>
          <a class="pill pill-paper" :href="withBase('/deployment')">Read the deployment guide</a>
        </div>
        <pre class="ship-terminal"><code><span class="prompt">$</span> go tool arc build
<span class="prompt">$</span> ./bin/hello</code></pre>
      </div>
      <p class="ship-agents">
        Coding agents can read <a :href="withBase('/llms.txt')">llms.txt</a> or install the arc skill with
        <code>npx skills add yarlson/arc</code>.
      </p>
    </section>
  </main>
</template>

<style scoped>
.arc-home {
  max-width: 1152px;
  margin: 0 auto;
  padding: 0 24px 96px;
}

/* Hero */

.hero {
  padding: 88px 0 64px;
  max-width: 820px;
}

.hero-title {
  margin: 0;
  font-size: clamp(44px, 7.4vw, 92px);
  line-height: 0.98;
  font-weight: 500;
  letter-spacing: -0.025em;
  color: var(--arc-ink);
}

.hero-lede {
  margin: 28px 0 0;
  max-width: 600px;
  font-size: 20px;
  line-height: 1.55;
  color: var(--arc-text);
}

.hero-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  margin-top: 36px;
}

.pill {
  display: inline-flex;
  align-items: center;
  height: 46px;
  padding: 0 24px;
  border-radius: 999px;
  border: 1.5px solid var(--arc-ink);
  font-size: 16px;
  font-weight: 500;
  text-decoration: none;
  transition: background-color 0.15s, color 0.15s;
}

.pill-solid {
  background: var(--arc-ink);
  color: var(--arc-paper);
}

.pill-solid:hover {
  background: var(--arc-orange);
  border-color: var(--arc-orange);
  color: #000;
}

.pill-line {
  color: var(--arc-ink);
}

.pill-line:hover {
  background: var(--arc-paper-deep);
}

.hero-install {
  margin: 28px 0 0;
}

.hero-install code {
  font-family: var(--vp-font-family-mono);
  font-size: 14px;
  color: var(--arc-muted);
}

/* The bridge: the arc from the wordmark carries loader data from Go to React. */

.bridge {
  position: relative;
  padding-top: 136px;
}

.bridge-arc {
  position: absolute;
  top: 40px;
  left: 30%;
  width: 49%;
  height: 96px;
  border: 14px solid var(--arc-orange);
  border-bottom: none;
  border-radius: 50% 50% 0 0 / 100% 100% 0 0;
}

.bridge-label {
  position: absolute;
  left: 50%;
  top: -24px;
  transform: translate(-50%, -100%);
  font-family: var(--vp-font-family-mono);
  font-size: 13px;
  color: var(--arc-ink);
  white-space: nowrap;
}

.bridge-panes {
  display: grid;
  grid-template-columns: 7fr 5fr;
  gap: 24px;
}

.bridge-link {
  display: none;
}

.pane {
  margin: 0;
  min-width: 0;
}

.pane figcaption {
  margin-bottom: 10px;
  font-family: var(--vp-font-family-mono);
  font-size: 13px;
  color: var(--arc-muted);
}

.pane-code :deep(div[class*="language-"]) {
  margin: 0;
  border-radius: 14px;
}

.pane-code :deep(.lang) {
  display: none;
}

.pane-code :deep(pre) {
  padding: 20px 0;
}

.pane-code :deep(code) {
  font-size: 12.5px;
}

.bridge-caption {
  max-width: 640px;
  margin: 20px 0 0;
  font-size: 16px;
  line-height: 1.6;
  color: var(--arc-muted);
}

.bridge-caption code,
.ship-agents code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.86em;
  color: var(--arc-ink);
}

/* Steps and features */

.section-title {
  margin: 0 0 32px;
  font-size: 34px;
  line-height: 1.1;
  font-weight: 500;
  letter-spacing: -0.015em;
  color: var(--arc-ink);
}

.steps {
  padding-top: 112px;
}

.steps-list {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 0 32px;
  margin: 0;
  padding: 0;
  list-style: none;
  counter-reset: step;
}

.step {
  counter-increment: step;
  padding-top: 18px;
  border-top: 1.5px solid var(--arc-ink);
}

.step h3::before {
  content: counter(step);
  display: inline-block;
  width: 28px;
  font-family: var(--vp-font-family-mono);
  font-size: 13px;
  font-weight: 400;
  color: var(--arc-orange-text);
}

.step h3,
.feature h3 {
  margin: 0;
  font-size: 20px;
  font-weight: 600;
  letter-spacing: 0;
  color: var(--arc-ink);
}

.step p,
.feature p {
  margin: 10px 0 0;
  font-size: 16px;
  line-height: 1.6;
  color: var(--arc-text);
}

.features {
  padding-top: 104px;
}

.features-list {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 40px 48px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.feature {
  max-width: 480px;
}

/* Closing band */

.ship {
  margin-top: 112px;
  padding: 56px;
  border-radius: 28px;
  background: #000;
  color: #ece9e1;
}

.ship-inner {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 48px;
  align-items: center;
}

.ship h2 {
  margin: 0;
  font-size: 40px;
  line-height: 1.05;
  font-weight: 500;
  letter-spacing: -0.02em;
  color: #fff;
}

.ship-text p {
  margin: 16px 0 28px;
  font-size: 17px;
  line-height: 1.6;
  color: #c9c5bc;
}

.pill-paper {
  border-color: #f6f4ef;
  color: #f6f4ef;
}

.pill-paper:hover {
  background: var(--arc-orange);
  border-color: var(--arc-orange);
  color: #000;
}

.ship-terminal {
  margin: 0;
  padding: 24px 28px;
  border: 1px solid #2b2a27;
  border-radius: 14px;
  font-family: var(--vp-font-family-mono);
  font-size: 15px;
  line-height: 1.9;
  color: #f6f4ef;
  overflow-x: auto;
}

.ship-terminal .prompt {
  color: var(--arc-orange);
}

.ship-agents {
  margin: 40px 0 0;
  padding-top: 20px;
  border-top: 1px solid #2b2a27;
  font-size: 15px;
  color: #a7a39a;
}

.ship-agents a {
  color: #f6f4ef;
  text-decoration: underline;
  text-decoration-color: var(--arc-orange);
  text-underline-offset: 3px;
}

.ship-agents code {
  color: #f6f4ef;
}

.dark .ship {
  background: #1a1a18;
}

/* Small screens: panes stack and the arc becomes a short vertical link. */

@media (max-width: 760px) {
  .hero {
    padding: 48px 0 40px;
  }

  .hero-lede {
    font-size: 18px;
  }

  .bridge {
    padding-top: 0;
  }

  .bridge-arc {
    display: none;
  }

  .bridge-panes {
    grid-template-columns: 1fr;
    gap: 0;
  }

  .bridge-link {
    display: block;
    position: relative;
    height: 64px;
    margin-left: 32px;
    border-left: 10px solid var(--arc-orange);
  }

  .bridge-link .bridge-label {
    left: 22px;
    top: 50%;
    transform: translateY(-50%);
  }

  .steps,
  .features {
    padding-top: 72px;
  }

  .steps-list,
  .features-list,
  .ship-inner {
    grid-template-columns: 1fr;
  }

  .steps-list {
    gap: 28px;
  }

  .ship {
    margin-top: 72px;
    padding: 32px 24px;
    border-radius: 20px;
  }

  .ship h2 {
    font-size: 32px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .pill {
    transition: none;
  }
}
</style>
