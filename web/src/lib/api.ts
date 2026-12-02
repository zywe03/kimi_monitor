import { reportSessionExpired, session } from "./session";

export class ApiError extends Error {}

interface RequestOptions {
  method?: string;
  data?: unknown;
  csv?: boolean;
}

export async function api<T = unknown>(url: string, { method = "GET", data, csv = false }: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: csv ? "text/csv" : "application/json" };
  if (data !== undefined) headers["Content-Type"] = "application/json";
  if (session.value?.csrf_token && method !== "GET") headers["X-CSRF-Token"] = session.value.csrf_token;

  let response: Response;
  try {
    response = await fetch(url, {
      method,
      headers,
      credentials: "same-origin",
      cache: "no-store",
      body: data === undefined ? undefined : JSON.stringify(data),
      signal: AbortSignal.timeout(csv ? 90000 : 30000),
    });
  } catch (error) {
    const timeout = error instanceof DOMException && error.name === "TimeoutError";
    throw new ApiError(timeout ? "请求超时，请重试。" : "连接失败，请检查网络后重试。");
  }

  if (!response.ok) {
    if (response.status === 401 && session.value?.authenticated) {
      reportSessionExpired("登录已过期，请重新登录。");
    }
    const body = (await response.json().catch(() => ({}))) as { error?: string };
    throw new ApiError(body.error || "请求失败，请重试。");
  }
  if (csv) return (await response.blob()) as T;
  if (response.status === 204) return null as T;
  const text = await response.text();
  return (text ? JSON.parse(text) : null) as T;
}
