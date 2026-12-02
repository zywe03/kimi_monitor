<script setup lang="ts">
import { nextTick, onMounted, ref } from "vue";
import Brand from "../components/Brand.vue";
import Icon from "../components/Icon.vue";
import ThemeToggle from "../components/ThemeToggle.vue";
import { api } from "../lib/api";
import { orbitURL } from "../lib/assets";
import { setSession, type SessionPayload } from "../lib/session";

const props = defineProps<{ session: SessionPayload; message?: string }>();

const error = ref(
  props.message ||
    (!props.session.local_enabled && !props.session.oidc_enabled ? "当前没有可用的登录方式，请联系管理员检查配置。" : ""),
);
const username = ref("");
const password = ref("");
const reveal = ref(false);
const busy = ref(false);
const heading = ref<HTMLElement | null>(null);
const passwordInput = ref<HTMLInputElement | null>(null);

async function submit() {
  busy.value = true;
  error.value = "";
  try {
    setSession(
      await api<SessionPayload>("/api/login", {
        method: "POST",
        data: { username: username.value, password: password.value },
      }),
    );
  } catch (failure) {
    error.value = (failure as Error).message;
    password.value = "";
    await nextTick();
    passwordInput.value?.focus();
  } finally {
    busy.value = false;
  }
}

onMounted(() => heading.value?.focus());
</script>

<template>
  <main id="login">
    <div class="login-theme"><ThemeToggle /></div>
    <div class="login-frame">
      <div class="login-art">
        <Brand />
        <img :src="orbitURL" class="login-orbit" alt="">
        <div class="login-intro">
          <h2>额度监控工作台</h2>
          <p>查看令牌余额、追踪每日消耗，管理监控通知。</p>
        </div>
      </div>
      <section class="login-fields">
        <div class="login-inner">
          <span class="icon-tile"><Icon name="lock" /></span>
          <h1 ref="heading" tabindex="-1">登录控制台</h1>
          <p class="muted login-help">使用已授权的管理员账号登录。</p>
          <p v-if="error" class="error" role="alert">{{ error }}</p>
          <form v-if="session.local_enabled" method="post" @submit.prevent="submit">
            <label for="username">用户名</label>
            <input id="username" v-model="username" name="username" autocomplete="username" required maxlength="256">
            <label for="password">密码</label>
            <div class="password-field">
              <input
                id="password"
                ref="passwordInput"
                v-model="password"
                :type="reveal ? 'text' : 'password'"
                name="password"
                autocomplete="current-password"
                required
              >
              <button
                type="button"
                class="icon-button"
                :aria-label="reveal ? '隐藏密码' : '显示密码'"
                :aria-pressed="reveal"
                @click="reveal = !reveal"
              >
                <Icon :name="reveal ? 'eye-off' : 'eye'" />
              </button>
            </div>
            <button class="btn primary wide" type="submit" :disabled="busy" :aria-busy="busy ? 'true' : undefined">
              登录<Icon name="arrow" />
            </button>
          </form>
          <div v-if="session.local_enabled && session.oidc_enabled" class="divider">或</div>
          <a v-if="session.oidc_enabled" class="btn wide" :class="{ primary: !session.local_enabled }" href="/auth/oidc/start">
            <Icon name="sso" />通过 authentik 登录
          </a>
        </div>
      </section>
    </div>
  </main>
</template>
