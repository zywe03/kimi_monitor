<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import ConsoleShell from "./components/ConsoleShell.vue";
import ToastMessage from "./components/ToastMessage.vue";
import LoginView from "./views/LoginView.vue";
import ConsumptionView from "./views/ConsumptionView.vue";
import OverviewView from "./views/OverviewView.vue";
import SettingsView from "./views/SettingsView.vue";
import TokensView from "./views/TokensView.vue";
import { api } from "./lib/api";
import { markURL } from "./lib/assets";
import { pages } from "./lib/pages";
import { route, routeKey } from "./lib/route";
import { onSessionExpired, session, setSession, type SessionPayload } from "./lib/session";

const views = {
  overview: OverviewView,
  tokens: TokensView,
  consumption: ConsumptionView,
  settings: SettingsView,
} as const;

const booting = ref(true);
const bootError = ref("");
const loginMessage = ref("");

const authenticated = computed(() => session.value?.authenticated === true);

async function bootstrap() {
  booting.value = true;
  bootError.value = "";
  try {
    const url = new URL(location.href);
    const failed = url.searchParams.get("login_error") === "oidc";
    if (failed) {
      url.searchParams.delete("login_error");
      history.replaceState(null, "", url);
    }
    setSession(await api<SessionPayload>("/api/session"));
    loginMessage.value = failed ? "单点登录未完成，请确认账号已获授权后重试。" : "";
  } catch (failure) {
    bootError.value = (failure as Error).message;
  } finally {
    booting.value = false;
  }
}

onMounted(() => {
  onSessionExpired(message => {
    if (!session.value) return;
    loginMessage.value = message;
    setSession({ ...session.value, authenticated: false, csrf_token: "" });
  });
  void bootstrap();
});

watch(
  () => session.value?.authenticated,
  value => {
    if (value) loginMessage.value = "";
  },
);

watch(
  [authenticated, route],
  () => {
    const page = pages[route.value.name];
    document.title = authenticated.value ? page.title + " · Kimi Monitor" : "登录控制台 · Kimi Monitor";
  },
  { immediate: true },
);
</script>

<template>
  <div v-if="booting || (bootError && !session)" id="boot" class="boot">
    <img :src="markURL" width="44" height="44" alt="">
    <p>正在连接控制台…</p>
    <template v-if="bootError">
      <p class="error" role="alert">{{ bootError }}</p>
      <button type="button" class="btn" @click="bootstrap">重新连接</button>
    </template>
  </div>
  <LoginView
    v-else-if="!authenticated && session"
    :session="session"
    :message="loginMessage"
    :key="'login-' + loginMessage"
  />
  <ConsoleShell v-else-if="session" :session="session">
    <component :is="views[route.name]" :key="routeKey(route)" />
  </ConsoleShell>
  <ToastMessage />
</template>
