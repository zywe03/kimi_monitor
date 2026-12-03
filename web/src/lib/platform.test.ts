import { afterAll, beforeAll, expect, test } from "bun:test";

const windowDescriptor = Object.getOwnPropertyDescriptor(globalThis, "window");
const locationDescriptor = Object.getOwnPropertyDescriptor(globalThis, "location");
let platformModule: typeof import("./platform");
let routeModule: typeof import("./route");

beforeAll(async () => {
  Object.defineProperty(globalThis, "location", { configurable: true, value: { hash: "#overview" } });
  Object.defineProperty(globalThis, "window", { configurable: true, value: { addEventListener() {} } });
  platformModule = await import("./platform");
  routeModule = await import("./route");
});

afterAll(() => {
  if (windowDescriptor) Object.defineProperty(globalThis, "window", windowDescriptor);
  else Reflect.deleteProperty(globalThis, "window");
  if (locationDescriptor) Object.defineProperty(globalThis, "location", locationDescriptor);
  else Reflect.deleteProperty(globalThis, "location");
});

test("平台链接保留有效日期但不带入无关页面", () => {
  routeModule.route.value = {
    name: "consumption",
    query: new URLSearchParams("platform=deepseek&start=2026-11-01&end=2026-11-30"),
  };
  expect(platformModule.currentPlatform()).toBe("deepseek");
  expect(platformModule.pageURL("consumption", "deepseek", true)).toBe(
    "#consumption?platform=deepseek&start=2026-11-01&end=2026-11-30",
  );
  expect(platformModule.pageURL("tokens", "kimi")).toBe("#tokens?platform=kimi");
  expect(platformModule.pageURL("settings", "deepseek", true)).toBe("#settings");
});

test("非法平台在 UI 归一化为 Kimi", () => {
  routeModule.route.value = { name: "overview", query: new URLSearchParams("platform=unknown") };
  expect(platformModule.currentPlatform()).toBe("kimi");
  expect(platformModule.pageURL("overview", "kimi")).toBe("#overview?platform=kimi");
});

test("GLM 平台链接与名称", () => {
  routeModule.route.value = { name: "overview", query: new URLSearchParams("platform=glm") };
  expect(platformModule.currentPlatform()).toBe("glm");
  expect(platformModule.pageURL("overview", "glm")).toBe("#overview?platform=glm");
  expect(platformModule.platformLabel("glm")).toBe("GLM");
});
