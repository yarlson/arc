import DefaultTheme from "vitepress/theme-without-fonts";
import type { Theme } from "vitepress";
import "@fontsource-variable/atkinson-hyperlegible-next/wght.css";
import "@fontsource-variable/atkinson-hyperlegible-mono/wght.css";
import "./style.css";
import ArcHome from "./ArcHome.vue";

export default {
  extends: DefaultTheme,
  enhanceApp({ app }) {
    app.component("ArcHome", ArcHome);
  },
} satisfies Theme;
