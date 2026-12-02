import { createApp } from "vue";

import App from "./App.vue";
import { applyTheme } from "./lib/theme";
import "./styles/app.css";

applyTheme();
createApp(App).mount("#app");
