<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import EmptyState from "../components/EmptyState.vue";
import FormField from "../components/FormField.vue";
import Icon from "../components/Icon.vue";
import ModalDialog from "../components/ModalDialog.vue";
import NoteLine from "../components/NoteLine.vue";
import PageHead from "../components/PageHead.vue";
import StatusBadge from "../components/StatusBadge.vue";
import { api } from "../lib/api";
import { notify } from "../lib/toast";
import type { WebhookSettings } from "../lib/types";

const sourceName: Record<WebhookSettings["source"], string> = {
  override: "界面自定义",
  config: "配置文件",
  none: "尚未配置",
};

const settings = ref<WebhookSettings | null>(null);
const loading = ref(true);
const loadError = ref("");
const url = ref("");
const formError = ref("");
const saving = ref(false);
const resetOpen = ref(false);
const resetBusy = ref(false);

const description = computed(() => {
  const value = settings.value;
  if (!value) return "";
  if (!value.has_fallback) return "配置文件中尚无默认 Webhook。未设置自定义地址时，监控将继续采集余额并暂停推送。";
  return value.source === "override"
    ? "配置文件中已有默认 Webhook。清除自定义地址后，监控将自动使用默认地址。"
    : "当前使用配置文件中的默认 Webhook。保存自定义地址后将优先使用新地址。";
});

const resetHelp = computed(() =>
  settings.value?.has_fallback
    ? "清除后，监控将使用配置文件中的默认企业微信机器人推送。"
    : "清除后将暂停企业微信推送，余额采集将继续运行。",
);

async function load() {
  loading.value = true;
  try {
    settings.value = await api<WebhookSettings>("/api/settings/webhook");
    loadError.value = "";
  } catch (failure) {
    loadError.value = (failure as Error).message;
  } finally {
    loading.value = false;
  }
}

onMounted(load);

async function save() {
  saving.value = true;
  formError.value = "";
  try {
    await api("/api/settings/webhook", { method: "PUT", data: { url: url.value.trim() } });
    url.value = "";
    notify("自定义 Webhook 已保存。");
    await load();
  } catch (failure) {
    formError.value = (failure as Error).message;
  } finally {
    saving.value = false;
  }
}

async function confirmReset() {
  resetBusy.value = true;
  try {
    await api("/api/settings/webhook", { method: "DELETE" });
    resetOpen.value = false;
    notify("已清除自定义 Webhook。");
    await load();
  } catch (failure) {
    notify((failure as Error).message);
  } finally {
    resetBusy.value = false;
  }
}
</script>

<template>
  <PageHead title="通知设置" subtitle="配置余额监控报告的企业微信接收地址。" />

  <p v-if="loading" class="muted">正在加载…</p>
  <section v-else-if="loadError && !settings" class="panel">
    <EmptyState title="数据加载失败" :description="loadError" icon="info">
      <button type="button" class="btn primary" @click="load"><Icon name="refresh" />重新加载</button>
    </EmptyState>
  </section>
  <section v-else-if="settings" class="panel settings">
    <div class="panel-head">
      <h2><Icon name="message" extra="panel-icon" />企业微信机器人</h2>
      <StatusBadge :status="settings.source" :label="sourceName[settings.source]" />
    </div>
    <div class="panel-body">
      <h3>当前通知来源</h3>
      <NoteLine :text="description" />
      <form method="post" @submit.prevent="save">
        <FormField label="自定义 Webhook 地址" hint="粘贴企业微信群机器人的完整 HTTPS 地址。已保存的密钥不会回显。">
          <template #default="{ id, hintId }">
            <input
              :id="id"
              v-model="url"
              type="password"
              required
              autocomplete="off"
              spellcheck="false"
              maxlength="4096"
              placeholder="https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…"
              :aria-describedby="hintId"
            >
          </template>
        </FormField>
        <p v-if="formError" class="error" role="alert" tabindex="-1">{{ formError }}</p>
        <div class="form-footer">
          <button type="submit" class="btn primary" :disabled="saving" :aria-busy="saving ? 'true' : undefined">
            保存地址
          </button>
          <button
            v-if="settings.source === 'override'"
            type="button"
            class="btn"
            :disabled="saving"
            @click="resetOpen = true"
          >
            {{ settings.has_fallback ? "恢复配置文件默认值" : "清除自定义地址" }}
          </button>
        </div>
      </form>
    </div>
  </section>

  <ModalDialog :open="resetOpen" title="清除自定义地址？" :busy="resetBusy" @close="resetOpen = false">
    <p class="dialog-help">{{ resetHelp }}</p>
    <div class="form-footer">
      <button type="button" class="btn" :disabled="resetBusy" @click="resetOpen = false">取消</button>
      <button
        type="button"
        class="btn"
        :class="settings?.has_fallback ? 'primary' : 'danger'"
        :disabled="resetBusy"
        :aria-busy="resetBusy ? 'true' : undefined"
        @click="confirmReset"
      >
        确认清除
      </button>
    </div>
  </ModalDialog>
</template>
