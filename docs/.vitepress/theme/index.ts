import DefaultTheme from "vitepress/theme-without-fonts";
import type { Theme } from "vitepress";
import "@fontsource-variable/jost/wght.css";
import "@fontsource/ibm-plex-mono/400.css";
import "@fontsource/ibm-plex-mono/500.css";
import "./style.css";
import ArcHome from "./ArcHome.vue";

export default {
  extends: DefaultTheme,
  enhanceApp({ app }) {
    app.component("ArcHome", ArcHome);
  },
} satisfies Theme;
