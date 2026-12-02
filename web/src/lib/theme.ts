import { ref } from "vue";

export type Theme = "dark" | "light";

const storageKey = "kimi-monitor-theme";

function initialTheme(): Theme {
  try {
    const saved = localStorage.getItem(storageKey);
    if (saved === "dark" || saved === "light") return saved;
  } catch {
    // 隐私模式可能禁用本地存储，回退到系统偏好。
  }
  return matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
}

export const theme = ref<Theme>(initialTheme());

function paint(value: Theme) {
  document.documentElement.dataset.theme = value;
}

export function applyTheme() {
  paint(theme.value);
}

export function toggleTheme() {
  theme.value = theme.value === "dark" ? "light" : "dark";
  paint(theme.value);
  try {
    localStorage.setItem(storageKey, theme.value);
  } catch {
    // 无法持久化时仅影响本次会话。
  }
}
