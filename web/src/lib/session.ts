import { readonly, ref } from "vue";

export interface SessionPayload {
  authenticated: boolean;
  username?: string;
  csrf_token?: string;
  local_enabled: boolean;
  oidc_enabled: boolean;
}

const current = ref<SessionPayload | null>(null);

export const session = readonly(current);

let expiredHandler: ((message: string) => void) | null = null;

export function setSession(next: SessionPayload | null) {
  current.value = next;
}

export function onSessionExpired(handler: (message: string) => void) {
  expiredHandler = handler;
}

export function reportSessionExpired(message: string) {
  expiredHandler?.(message);
}
