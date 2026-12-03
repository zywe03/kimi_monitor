<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import EmptyState from "../components/EmptyState.vue";
import Icon from "../components/Icon.vue";
import MetricCard from "../components/MetricCard.vue";
import ModalDialog from "../components/ModalDialog.vue";
import PageHead from "../components/PageHead.vue";
import Panel from "../components/Panel.vue";
import PlatformSwitch from "../components/PlatformSwitch.vue";
import StatusBadge from "../components/StatusBadge.vue";
import { api } from "../lib/api";
import { decimalShort, intervalLabel, micros, money, timeText } from "../lib/format";
import { currentPlatform, pageURL, platformLabel } from "../lib/platform";
import { notify } from "../lib/toast";
import type { OverviewData } from "../lib/types";

const platform = currentPlatform();
const label = platformLabel(platform);
const totalAvailableLabel = platform === "glm" ? "可用额度" : "可用余额";
const data = ref<OverviewData | null>(null);
const loading = ref(true);
const error = ref("");
const previewOpen = ref(false);
const view = ref<HTMLElement | null>(null);
let timer: number | undefined;

const cardsPerRowStorageKey = "balancescope.overview.cards-per-row";
function savedCardsPerRow(): number {
  try {
    const saved = Number(window.localStorage.getItem(cardsPerRowStorageKey));
    return [1, 2, 3].includes(saved) ? saved : 1;
  } catch {
    return 1;
  }
}
const cardsPerRow = ref(savedCardsPerRow());
watch(cardsPerRow, value => {
  try {
    window.localStorage.setItem(cardsPerRowStorageKey, String(value));
  } catch {
    // 浏览器禁用本地存储时仍保留当前页面内的选择。
  }
});

const accounts = computed(() => data.value?.accounts ?? []);
const problematic = computed(() => accounts.value.filter(account => ["low", "exhausted", "unavailable", "error"].includes(account.status)).length);
const pending = computed(() => accounts.value.filter(account => account.status === "pending").length);
const newest = computed(() =>
  accounts.value.reduce<string | null>(
    (max, row) => (row.checked_at && (!max || Date.parse(row.checked_at) > Date.parse(max)) ? row.checked_at : max),
    null,
  ),
);
const notification = computed(() => data.value?.notification ?? null);
const delivery = computed(() => notification.value ? `已记录送达 ${notification.value.delivered} / ${notification.value.total} 段` : "");

const cards = computed(() => {
  const result: Array<{ key: string; label: string; icon: string; value: string; note: string; hero: boolean }> = [];
  for (const total of data.value?.totals ?? []) {
    result.push({
      key: total.currency + "-available", label: `${total.currency} ${totalAvailableLabel}`, icon: "wallet",
      value: money(total.available, total.currency), note: "按账号最近一次成功快照汇总", hero: result.length === 0,
    });
    result.push({
      key: total.currency + "-today", label: `${total.currency} 今日消耗（估算）`, icon: "report",
      value: money(total.today_consumption, total.currency), note: `${data.value?.today ?? ""} · 非官方账单`, hero: false,
    });
  }
  result.push({
    key: "accounts", label: "监控账号", icon: "token", value: String(accounts.value.length),
    note: `需关注 ${problematic.value} 个 · 待采集 ${pending.value} 个`, hero: result.length === 0,
  });
  return result;
});

function nonzero(value: string | null): boolean {
  const parsed = micros(value);
  return parsed != null && parsed !== 0n;
}

function balanceNames(): { available: string; cash: string; voucher: string } {
  switch (platform) {
    case "glm":
      return { available: "可用额度", cash: "充值", voucher: "赠金" };
    case "deepseek":
      return { available: "总余额", cash: "充值", voucher: "赠金" };
    default:
      return { available: "可用余额", cash: "现金", voucher: "代金券" };
  }
}

function schedule(seconds?: number) {
  window.clearTimeout(timer);
  const delay = seconds ? seconds * 1000 : Math.max(30000, Math.min(600000, (data.value?.interval_seconds ?? 60) * 1000));
  timer = window.setTimeout(() => {
    const editing = document.hidden || document.querySelector("dialog[open]") != null || (view.value?.contains(document.activeElement) ?? false);
    if (editing) schedule();
    else void load(true);
  }, delay);
}

async function load(background = false) {
  if (!background) {
    loading.value = true;
    error.value = "";
  }
  try {
    data.value = await api<OverviewData>("/api/overview?platform=" + platform);
    schedule();
  } catch (failure) {
    if (background) {
      notify("自动刷新失败，当前显示上次读取的数据。");
      schedule(60);
    } else {
      error.value = (failure as Error).message;
    }
  } finally {
    loading.value = false;
  }
}

onMounted(() => {
  view.value = document.getElementById("view-root");
  void load(false);
});
onUnmounted(() => window.clearTimeout(timer));
</script>

<template>
  <PageHead :title="label + ' 监控概览'" subtitle="按账号和币种查看余额与消耗估算。">
    <PlatformSwitch />
    <button type="button" class="btn" @click="load(false)"><Icon name="refresh" />刷新数据</button>
  </PageHead>

  <div id="view-root" ref="view">
    <p v-if="loading" class="muted">正在加载…</p>
    <section v-else-if="error && !data" class="panel">
      <EmptyState title="数据加载失败" :description="error" icon="info">
        <button type="button" class="btn primary" @click="load(false)"><Icon name="refresh" />重新加载</button>
      </EmptyState>
    </section>
    <template v-else-if="data">
      <section class="metrics" aria-label="平台汇总">
        <MetricCard
          v-for="card in cards"
          :key="card.key"
          :label="card.label"
          :icon="card.icon"
          :value="card.value"
          :note="card.note"
          :hero="card.hero"
        />
      </section>

      <Panel title="账号余额" icon="pulse">
        <template #actions>
          <div class="account-list-actions">
            <label class="cards-per-row">
              每行
              <select v-model.number="cardsPerRow" aria-label="每行账号卡片数">
                <option v-for="count in [1, 2, 3]" :key="count" :value="count">{{ count }} 张</option>
              </select>
            </label>
            <a class="text-btn" :href="pageURL('tokens')">管理账号与 Key<Icon name="chevron" /></a>
          </div>
        </template>
        <EmptyState
          v-if="!accounts.length"
          title="还没有监控账号"
          description="创建账号并添加 API Key 后，即可在下一轮采集中查看余额。"
          icon="token"
        >
          <a class="btn primary" :href="pageURL('tokens')">创建账号</a>
        </EmptyState>
        <div v-else class="account-list" :class="`account-columns-${cardsPerRow}`">
          <article v-for="account in accounts" :key="account.id" class="account-card">
            <header class="account-card-head">
              <div>
                <h3><span class="token-id">#{{ account.id }}</span> {{ account.name }}</h3>
                <p v-if="account.remark" class="small">{{ account.remark }}</p>
              </div>
              <StatusBadge :status="account.status" />
            </header>
            <div v-if="account.balances.length" class="balance-grid">
              <section v-for="balance in account.balances" :key="balance.currency" class="balance-item">
                <div class="balance-item-head">
                  <span class="currency">{{ balance.currency }}</span>
                  <span v-if="balance.is_available === false" class="small">平台不可用</span>
                </div>
                <strong class="balance-value">{{ money(balance.available, balance.currency) }}</strong>
                <div class="balance-facts">
                  <span v-if="nonzero(balance.cash)">{{ balanceNames().cash }} {{ money(balance.cash, balance.currency) }}</span>
                  <span v-if="nonzero(balance.voucher)">{{ balanceNames().voucher }} {{ money(balance.voucher, balance.currency) }}</span>
                  <span>今日估算 {{ money(balance.today_consumption, balance.currency) }}</span>
                </div>
              </section>
            </div>
            <p v-else class="muted account-pending">尚未取得余额快照。</p>
            <footer class="account-card-foot">
              <span>{{ account.keys.length }} 个 Key</span>
              <time v-if="account.checked_at" :datetime="account.checked_at">{{ timeText(account.checked_at) }}</time>
              <span v-else>等待首轮采集</span>
            </footer>
            <p v-if="account.error" class="account-error" role="alert">{{ account.error }}</p>
          </article>
        </div>
        <div class="section-end">
          <span>低余额阈值 {{ decimalShort(data.threshold) }} CNY · 汇率 人民币 {{ decimalShort(data.usd_cny_rate) }}:1 美元</span>
          <span>{{ newest ? "最近采集 " + timeText(newest) : "采集间隔 " + intervalLabel(data.interval_seconds) }}</span>
        </div>
      </Panel>

      <Panel title="上一次通知" icon="message">
        <template v-if="notification" #actions>
          <button type="button" class="text-btn" @click="previewOpen = true">查看全文<Icon name="expand" /></button>
        </template>
        <EmptyState
          v-if="!notification"
          title="暂无已发送的通知"
          description="企业微信首次接收当前平台报告后，这里将显示实际发送的文本。"
          icon="message"
        >
          <a class="text-btn" :href="pageURL('settings')">查看通知设置<Icon name="settings" /></a>
        </EmptyState>
        <template v-else>
          <div class="notification-body"><pre class="raw excerpt">{{ notification.text }}</pre></div>
          <div class="section-end">
            <span>企业微信 · {{ delivery }}</span>
            <time :datetime="notification.sent_at">{{ timeText(notification.sent_at) }}</time>
          </div>
        </template>
      </Panel>
    </template>
  </div>

  <ModalDialog :open="previewOpen" title="通知原文" preview @close="previewOpen = false">
    <p v-if="notification" class="dialog-help">{{ timeText(notification.sent_at) }} · {{ delivery }}</p>
    <pre v-if="notification" class="raw">{{ notification.text }}</pre>
  </ModalDialog>
</template>
