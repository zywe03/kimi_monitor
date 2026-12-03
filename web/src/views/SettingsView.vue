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
import { setUSDCNYRate } from "../lib/exchange";
import { decimalShort, intervalLabel } from "../lib/format";
import { notify } from "../lib/toast";
import type { MonitorSettings, WebhookSettings } from "../lib/types";

const sourceName: Record<string, string> = { database: "数据库覆盖", config: "配置文件", override: "界面自定义", none: "尚未配置" };
const monitor = ref<MonitorSettings | null>(null);
const webhook = ref<WebhookSettings | null>(null);
const loading = ref(true);
const loadError = ref("");

const intervalSeconds = ref(600);
const lowBalance = ref("10.000000");
const concurrency = ref(4);
const usdToCNY = ref("7.000000");
const monitorBusy = ref(false);
const monitorError = ref("");
const monitorResetOpen = ref(false);

const url = ref("");
const webhookBusy = ref(false);
const webhookError = ref("");
const webhookResetOpen = ref(false);

const monitorCustomized = computed(() => monitor.value !== null && Object.values(monitor.value.sources).some(source => source === "database"));
const webhookDescription = computed(() => {
  const value = webhook.value;
  if (!value) return "";
  if (!value.has_fallback) return "配置文件中尚无默认 Webhook。未设置自定义地址时，监控将继续采集余额并暂停推送。";
  return value.source === "override"
    ? "配置文件中已有默认 Webhook。清除自定义地址后，监控将自动使用默认地址。"
    : "当前使用配置文件中的默认 Webhook。保存自定义地址后将优先使用新地址。";
});
const webhookResetHelp = computed(() => webhook.value?.has_fallback
  ? "清除后，监控将使用配置文件中的默认企业微信机器人推送。"
  : "清除后将暂停企业微信推送，余额采集将继续运行。");

async function load() {
  loading.value = true;
  loadError.value = "";
  try {
    const [monitorData, webhookData] = await Promise.all([
      api<MonitorSettings>("/api/settings/monitor"),
      api<WebhookSettings>("/api/settings/webhook"),
    ]);
    monitor.value = monitorData;
    webhook.value = webhookData;
    intervalSeconds.value = monitorData.interval_seconds;
    lowBalance.value = monitorData.low_balance;
    concurrency.value = monitorData.concurrency;
    usdToCNY.value = monitorData.usd_cny_rate;
    setUSDCNYRate(monitorData.usd_cny_rate);
  } catch (failure) {
    loadError.value = (failure as Error).message;
  } finally {
    loading.value = false;
  }
}
onMounted(load);

async function saveMonitor() {
  monitorBusy.value = true;
  monitorError.value = "";
  try {
    if (!Number.isInteger(intervalSeconds.value) || intervalSeconds.value <= 0) throw new Error("查询间隔必须是大于 0 的整数秒数。");
    if (!Number.isInteger(concurrency.value) || concurrency.value <= 0) throw new Error("并发数必须是正整数。");
    if (!/^\d+(?:\.\d{1,6})?$/.test(lowBalance.value.trim())) throw new Error("low_balance 必须是非负金额，最多六位小数。");
    const rate = usdToCNY.value.trim();
    if (!/^\d+(?:\.\d{1,6})?$/.test(rate) || Number(rate) <= 0) throw new Error("usd_cny_rate 必须是大于 0 的汇率，最多六位小数。");
    await api("/api/settings/monitor", {
      method: "PUT",
      data: {
        interval_seconds: intervalSeconds.value,
        low_balance: lowBalance.value.trim(),
        concurrency: concurrency.value,
        usd_cny_rate: rate,
      },
    });
    setUSDCNYRate(rate);
    notify("监控参数已保存；间隔计时器已更新，并发、阈值和汇率从下一轮生效。");
    await load();
  } catch (failure) {
    monitorError.value = (failure as Error).message;
  } finally {
    monitorBusy.value = false;
  }
}

async function clearMonitor() {
  monitorBusy.value = true;
  try {
    await api("/api/settings/monitor", { method: "DELETE" });
    monitorResetOpen.value = false;
    notify("已清除数据库覆盖，恢复配置文件参数。");
    await load();
  } catch (failure) {
    notify((failure as Error).message);
  } finally {
    monitorBusy.value = false;
  }
}

async function saveWebhook() {
  webhookBusy.value = true;
  webhookError.value = "";
  try {
    await api("/api/settings/webhook", { method: "PUT", data: { url: url.value.trim() } });
    url.value = "";
    notify("自定义 Webhook 已保存。");
    await load();
  } catch (failure) {
    webhookError.value = (failure as Error).message;
  } finally {
    webhookBusy.value = false;
  }
}

async function clearWebhook() {
  webhookBusy.value = true;
  try {
    await api("/api/settings/webhook", { method: "DELETE" });
    webhookResetOpen.value = false;
    notify("已清除自定义 Webhook。");
    await load();
  } catch (failure) {
    notify((failure as Error).message);
  } finally {
    webhookBusy.value = false;
  }
}
</script>

<template>
  <PageHead title="系统设置" subtitle="运行参数对 Kimi、DeepSeek 和 GLM 全局生效，通知机器人全局共用。" />

  <p v-if="loading" class="muted">正在加载…</p>
  <section v-else-if="loadError && (!monitor || !webhook)" class="panel">
    <EmptyState title="数据加载失败" :description="loadError" icon="info">
      <button type="button" class="btn primary" @click="load"><Icon name="refresh" />重新加载</button>
    </EmptyState>
  </section>
  <div v-else class="settings-stack">
    <section v-if="monitor" class="panel settings">
      <div class="panel-head">
        <h2><Icon name="pulse" extra="panel-icon" />全局监控参数</h2>
        <StatusBadge :status="monitorCustomized ? 'override' : 'config'" :label="monitorCustomized ? '数据库覆盖' : '配置文件'" />
      </div>
      <div class="panel-body">
        <NoteLine text="数据库中的值优先；没有对应记录时逐项使用 YAML。修改无需重启，正在执行的采集轮次不会被强制打断。" />
        <form @submit.prevent="saveMonitor">
          <FormField label="查询间隔（秒）" :hint="'当前来源：' + sourceName[monitor.sources.interval] + '；例如 600 表示 10 分钟。'">
            <template #default="{ id, hintId }"><input :id="id" v-model.number="intervalSeconds" type="number" min="1" step="1" required :aria-describedby="hintId"></template>
          </FormField>
          <FormField label="低余额预警线 low_balance（CNY）" :hint="'当前来源：' + sourceName[monitor.sources.low_balance] + '；USD 余额先按汇率折算为 CNY，再与此预警线比较。'">
            <template #default="{ id, hintId }"><input :id="id" v-model="lowBalance" inputmode="decimal" required :aria-describedby="hintId"></template>
          </FormField>
          <FormField label="USD/CNY 汇率 usd_cny_rate" :hint="'当前来源：' + sourceName[monitor.sources.usd_cny_rate] + '；人民币 ' + (decimalShort(usdToCNY) || '…') + ':1 美元，必须大于 0，最多六位小数。'">
            <template #default="{ id, hintId }"><input :id="id" v-model="usdToCNY" inputmode="decimal" required :aria-describedby="hintId"></template>
          </FormField>
          <FormField label="全局账号并发 concurrency" :hint="'当前来源：' + sourceName[monitor.sources.concurrency] + '；限制各平台合计的账号任务数。'">
            <template #default="{ id, hintId }"><input :id="id" v-model.number="concurrency" type="number" min="1" step="1" required :aria-describedby="hintId"></template>
          </FormField>
          <p v-if="monitorError" class="error" role="alert">{{ monitorError }}</p>
          <div class="form-footer">
            <button type="submit" class="btn primary" :disabled="monitorBusy" :aria-busy="monitorBusy ? 'true' : undefined">保存监控参数</button>
            <button v-if="monitorCustomized" type="button" class="btn" :disabled="monitorBusy" @click="monitorResetOpen = true">恢复配置文件默认值</button>
          </div>
        </form>
        <p class="small settings-current">当前每 {{ intervalLabel(monitor.interval_seconds) }} 查询一次，预警线 {{ monitor.low_balance }} CNY，账号并发 {{ monitor.concurrency }}，汇率 人民币 {{ decimalShort(monitor.usd_cny_rate) }}:1 美元。</p>
      </div>
    </section>

    <section v-if="webhook" class="panel settings">
      <div class="panel-head">
        <h2><Icon name="message" extra="panel-icon" />企业微信机器人</h2>
        <StatusBadge :status="webhook.source" :label="sourceName[webhook.source]" />
      </div>
      <div class="panel-body">
        <h3>当前通知来源</h3>
        <NoteLine :text="webhookDescription" />
        <form @submit.prevent="saveWebhook">
          <FormField label="自定义 Webhook 地址" hint="粘贴企业微信群机器人的完整 HTTPS 地址。已保存的密钥不会回显。">
            <template #default="{ id, hintId }">
              <input :id="id" v-model="url" type="password" required autocomplete="off" spellcheck="false" maxlength="4096" placeholder="https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…" :aria-describedby="hintId">
            </template>
          </FormField>
          <p v-if="webhookError" class="error" role="alert">{{ webhookError }}</p>
          <div class="form-footer">
            <button type="submit" class="btn primary" :disabled="webhookBusy">保存地址</button>
            <button v-if="webhook.source === 'override'" type="button" class="btn" :disabled="webhookBusy" @click="webhookResetOpen = true">
              {{ webhook.has_fallback ? "恢复配置文件默认值" : "清除自定义地址" }}
            </button>
          </div>
        </form>
      </div>
    </section>
  </div>

  <ModalDialog :open="monitorResetOpen" title="恢复 YAML 监控参数？" :busy="monitorBusy" @close="monitorResetOpen = false">
    <p class="dialog-help">将清除四项数据库覆盖，并立即按配置文件中的兜底值重新调度。</p>
    <div class="form-footer"><button type="button" class="btn" @click="monitorResetOpen = false">取消</button><button type="button" class="btn primary" @click="clearMonitor">确认恢复</button></div>
  </ModalDialog>

  <ModalDialog :open="webhookResetOpen" title="清除自定义地址？" :busy="webhookBusy" @close="webhookResetOpen = false">
    <p class="dialog-help">{{ webhookResetHelp }}</p>
    <div class="form-footer"><button type="button" class="btn" @click="webhookResetOpen = false">取消</button><button type="button" class="btn danger" @click="clearWebhook">确认清除</button></div>
  </ModalDialog>
</template>
