import { ref } from "vue";

import { pages, type PageName } from "./pages";

export interface Route {
  name: PageName;
  query: URLSearchParams;
}

function parse(): Route {
  const [raw, search] = location.hash.slice(1).split("?");
  const name = (raw && Object.hasOwn(pages, raw) ? raw : "overview") as PageName;
  return { name, query: new URLSearchParams(search ?? "") };
}

export const route = ref<Route>(parse());

window.addEventListener("hashchange", () => {
  route.value = parse();
});

export function routeKey(value: Route): string {
  const query = value.query.toString();
  return query ? value.name + "?" + query : value.name;
}
