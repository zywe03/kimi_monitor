import { pages, type PageName } from "./pages";
import { route } from "./route";

export type Platform = "kimi" | "deepseek";

export const platforms: Array<{ value: Platform; label: string; description: string }> = [
  { value: "kimi", label: "Kimi", description: "月之暗面开放平台" },
  { value: "deepseek", label: "DeepSeek", description: "DeepSeek 开放平台" },
];

export function currentPlatform(): Platform {
  const value = route.value.query.get("platform");
  return value === "deepseek" ? "deepseek" : "kimi";
}

export function platformLabel(value: Platform): string {
  return value === "deepseek" ? "DeepSeek" : "Kimi";
}

export function pageURL(name: PageName, platform = currentPlatform(), preserveQuery = false): string {
  if (!Object.hasOwn(pages, name)) name = "overview";
  const query = preserveQuery ? new URLSearchParams(route.value.query) : new URLSearchParams();
  if (name === "settings") return "#settings";
  query.set("platform", platform);
  const suffix = query.toString();
  return "#" + name + (suffix ? "?" + suffix : "");
}
