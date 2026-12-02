<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import DataTable, { type Column } from "../components/DataTable.vue";
import EmptyState from "../components/EmptyState.vue";
import Icon from "../components/Icon.vue";
import MetricCard from "../components/MetricCard.vue";
import ModalDialog from "../components/ModalDialog.vue";
import PageHead from "../components/PageHead.vue";
import Panel from "../components/Panel.vue";
import StatusBadge from "../components/StatusBadge.vue";
import TokenLabel from "../components/TokenLabel.vue";
import { api } from "../lib/api";
import { intervalLabel, micros, money, states, sumKnown, timeText } from "../lib/format";
import { notify } from "../lib/toast";
import type { OverviewData } from "../lib/types";

const data = ref<OverviewData | null>(null);
const loading = ref(true);
const error = ref("");
const previewOpen = ref(false);
const view = ref<HTMLElement | null>(null);

let timer: number | undefined;

const tokens = computed(() => data.value?.tokens ?? []);
const funded = computed(() => tokens.value.filter(token => token.available != null).length);
const observed = computed(() => tokens.value.filter(token => token.today_consumption != null).length);
const problematic = computed(() => tokens.value.filter(token => ["low", "exhausted", "error"].includes(token.status)).length);
const newest = computed(() =>
  tokens.value.reduce<string | null>(
    (max, row) => (row.checked_at && (!max || Date.parse(row.checked_at) > Date.parse(max)) ? row.checked_at : max),
    null,
  ),
);
const notification = computed(() => data.value?.notification ?? null);
const delivery = computed(() =>
  notification.value ? "已记录送达 " + notification.value.delivered + " / " + notification.value.total + " 段" : "",
);

const columns: Column[] = [
  { key: "name", title: "令牌 / 备注", value: row => row.name },
  { key: "status", title: "状态", value: row => states[row.status] },
  { key: "available", title: "可用余额", cls: "align-right", mono: true, value: row => micros(row.available), format: row => money(row.available) },
  { key: "cash", title: "现金", cls: "align-right", mono: true, value: row => micros(row.cash), format: row => money(row.cash) },
  { key: "voucher", title: "代金券", cls: "align-right", mono: true, value: row => micros(row.voucher), format: row => money(row.voucher) },
  {
    key: "today_consumption",
    title: "今日消耗",
    cls: "align-right",
    mono: true,
    value: row => micros(row.today_consumption),
    format: row => money(row.today_consumption),
  },
  { key: "checked_at", title: "最近采集", value: row => (row.checked_at ? Date.parse(row.checked_at) : null) },
];

function schedule(seconds?: number) {
  window.clearTimeout(timer);
  const delay = seconds ? seconds * 1000 : Math.max(30000, Math.min(600000, (data.value?.interval_seconds ?? 60) * 1000));
  timer = window.setTimeout(() => {
    const editing =
      document.hidden ||
      document.querySelector("dialog[open]") != null ||
      (view.value?.contains(document.activeElement) ?? false);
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
    data.value = await api<OverviewData>("/api/overview");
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

function openPreview() {
  previewOpen.value = true;
}
</script>

<template>
  <PageHead title="监控概览" subtitle="查看最近一次余额采集、今日消耗和企业微信通知。">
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
      <section class="metrics">
        <MetricCard
          hero
          label="可用余额合计"
          icon="wallet"
          :value="money(sumKnown(tokens, 'available'))"
          :note="'汇总 ' + funded + ' 个令牌最近一次成功余额'"
        />
        <MetricCard
          label="今日累计消耗"
          icon="report"
          :value="money(sumKnown(tokens, 'today_consumption'))"
          :note="data.today + ' · ' + observed + ' 个已采集'"
        />
        <MetricCard
          label="监控令牌"
          icon="token"
          :value="String(tokens.length)"
          :note="'需关注 ' + problematic + ' 个 · 待采集 ' + tokens.filter(t => t.status === 'pending').length + ' 个'"
        />
      </section>

      <Panel title="令牌余额" icon="pulse">
        <template #actions>
          <a class="text-btn" href="#tokens">管理令牌<Icon name="chevron" /></a>
        </template>
        <EmptyState
          v-if="!tokens.length"
          title="还没有监控令牌"
          description="添加第一个 API Key 后，即可在下一轮采集中查看余额。"
          icon="token"
        >
          <a class="btn primary" href="#tokens">添加令牌</a>
        </EmptyState>
        <DataTable v-else caption="令牌余额明细" kind="balances" :columns="columns" :rows="tokens">
          <template #name="{ row }"><TokenLabel :token="row" with-remark /></template>
          <template #status="{ row }"><StatusBadge :status="row.status" /></template>
          <template #checked_at="{ row }">
            <div>
              <time v-if="row.checked_at" :datetime="row.checked_at">{{ timeText(row.checked_at) }}</time>
              <template v-else>{{ row.monitoring_enabled ? "等待首轮" : "尚未采集" }}</template>
              <small v-if="row.monitoring_enabled && row.status === 'error' && row.error" class="small">{{ row.error }}</small>
              <small v-if="row.monitoring_enabled && row.status === 'error' && row.balance_at" class="small">
                余额采集于 {{ timeText(row.balance_at) }}
              </small>
              <small v-if="!row.monitoring_enabled" class="small">已暂停查询，历史数据不再更新</small>
            </div>
          </template>
        </DataTable>
        <div class="section-end">
          <span>低余额预警线 {{ money(data.threshold) }}</span>
          <span>{{ newest ? "最近采集 " + timeText(newest) : "采集间隔 " + intervalLabel(data.interval_seconds) }}</span>
        </div>
      </Panel>

      <Panel title="上一次通知" icon="message">
        <template v-if="notification" #actions>
          <button type="button" class="text-btn" @click="openPreview">查看全文<Icon name="expand" /></button>
        </template>
        <EmptyState
          v-if="!notification"
          title="暂无已发送的通知"
          description="企业微信首次接收报告后，这里将显示实际发送的文本。"
          icon="message"
        >
          <a class="text-btn" href="#settings">查看通知设置<Icon name="settings" /></a>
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
