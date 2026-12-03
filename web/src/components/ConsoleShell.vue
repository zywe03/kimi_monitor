<script setup lang="ts">
import { onMounted, ref } from "vue";
import Brand from "./Brand.vue";
import Icon from "./Icon.vue";
import ThemeToggle from "./ThemeToggle.vue";
import { api } from "../lib/api";
import { setUSDCNYRate, usdCNYRate } from "../lib/exchange";
import { decimalShort } from "../lib/format";
import { pages } from "../lib/pages";
import { pageURL } from "../lib/platform";
import { route } from "../lib/route";
import { setSession, type SessionPayload } from "../lib/session";
import { notify } from "../lib/toast";
import type { MonitorSettings } from "../lib/types";

const props = defineProps<{ session: SessionPayload }>();

const nav = [
  { name: "overview", label: "监控概览", icon: "dashboard" },
  { name: "tokens", label: "账号与 Key", icon: "token" },
  { name: "consumption", label: "每日明细", icon: "report" },
  { name: "settings", label: "系统设置", icon: "settings" },
] as const;

const loggingOut = ref(false);

async function logout() {
  loggingOut.value = true;
  try {
    await api("/api/logout", { method: "POST" });
    setSession({ ...props.session, authenticated: false, csrf_token: "" });
  } catch (failure) {
    notify((failure as Error).message);
  } finally {
    loggingOut.value = false;
  }
}

async function loadExchangeRate() {
  try {
    const monitor = await api<MonitorSettings>("/api/settings/monitor");
    setUSDCNYRate(monitor.usd_cny_rate);
  } catch {
    notify("汇率加载失败，顶栏暂时显示默认汇率。");
  }
}

onMounted(() => void loadExchangeRate());

function skip(event: MouseEvent) {
  event.preventDefault();
  document.getElementById("content")?.focus();
}
</script>

<template>
  <div id="shell">
    <a id="skip" class="skip" href="#content" @click="skip">跳到主要内容</a>
    <aside class="sidebar">
      <a :href="pageURL('overview')" class="brand" aria-label="BalanceScope 监控概览"><Brand /></a>
      <nav id="nav" aria-label="主导航">
        <a
          v-for="item in nav"
          :key="item.name"
          :href="pageURL(item.name)"
          :aria-current="route.name === item.name ? 'page' : undefined"
        >
          <Icon :name="item.icon" />{{ item.label }}
        </a>
      </nav>
      <div class="account">
        <span class="avatar"><Icon name="user" /></span>
        <div class="identity"><strong>{{ session.username }}</strong><small>管理员</small></div>
        <ThemeToggle />
        <button
          type="button"
          class="icon-button"
          aria-label="退出登录"
          title="退出登录"
          :disabled="loggingOut"
          @click="logout"
        >
          <Icon name="logout" />
        </button>
      </div>
    </aside>
    <div class="workspace">
      <header class="topbar">
        <div class="crumb">
          <Icon name="layers" /><span>控制台</span><span class="slash">/</span><strong>{{ pages[route.name].title }}</strong>
        </div>
        <div class="topbar-meta">
          <span class="zone exchange-rate" :title="`1 美元 = ${decimalShort(usdCNYRate)} 人民币`">人民币 {{ decimalShort(usdCNYRate) }}:1 美元</span>
          <span class="zone"><Icon name="clock" />北京时间 <span>UTC+8</span></span>
        </div>
      </header>
      <main id="content" tabindex="-1">
        <slot />
      </main>
    </div>
  </div>
</template>
