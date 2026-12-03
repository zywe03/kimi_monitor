<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import DataTable, { type Column } from "../components/DataTable.vue";
import EmptyState from "../components/EmptyState.vue";
import FormField from "../components/FormField.vue";
import Icon from "../components/Icon.vue";
import NoteLine from "../components/NoteLine.vue";
import PageHead from "../components/PageHead.vue";
import PlatformSwitch from "../components/PlatformSwitch.vue";
import { api } from "../lib/api";
import { money, micros, previousDays, today } from "../lib/format";
import { currentPlatform, platformLabel } from "../lib/platform";
import { route } from "../lib/route";
import { notify } from "../lib/toast";
import type { ConsumptionData, ConsumptionRow } from "../lib/types";

const platform = currentPlatform();
const last = today();
const maxSpan = 365 * 86400000;
const start = ref(route.value.query.get("start") ?? previousDays(last, 6));
const end = ref(route.value.query.get("end") ?? last);
const error = ref("");
const rows = ref<ConsumptionRow[] | null>(null);
const loading = ref(false);
const exporting = ref(false);
const loadedQuery = ref("");

function rangeProblem(): string {
  if (!start.value || !end.value) return "请选择完整的开始和结束日期。";
  if (start.value > end.value) return "开始日期应早于或等于结束日期。";
  if (end.value > last) return "结束日期不能晚于北京时间今天。";
  if (Date.parse(end.value) - Date.parse(start.value) > maxSpan) return "一次最多查询 366 个自然日，请缩短时间范围。";
  return "";
}

function queryString(): string {
  return new URLSearchParams({ platform, start: start.value, end: end.value }).toString();
}

const exportEnabled = computed(() => {
  if (exporting.value || loadedQuery.value === "" || rangeProblem()) return false;
  return queryString() === loadedQuery.value;
});

const columns: Column[] = [
  { key: "date", title: "日期", value: row => row.date },
  { key: "name", title: "账号", value: row => row.name },
  { key: "remark", title: "账号备注", value: row => row.remark, format: row => row.remark || "—" },
  { key: "currency", title: "币种", value: row => row.currency },
  { key: "consumption", title: "当天消耗（估算）", cls: "align-right", mono: true, value: row => micros(row.consumption) },
];

async function load(query: string) {
  loading.value = true;
  error.value = "";
  try {
    const data = await api<ConsumptionData>("/api/consumption?" + query);
    rows.value = data.rows;
    loadedQuery.value = query;
  } catch (failure) {
    error.value = (failure as Error).message;
    rows.value = null;
  } finally {
    loading.value = false;
  }
}

onMounted(() => {
  const problem = rangeProblem();
  if (problem) {
    error.value = problem;
    return;
  }
  void load(queryString());
});

function submit() {
  const problem = rangeProblem();
  if (problem) {
    error.value = problem;
    return;
  }
  const hash = "#consumption?" + queryString();
  if (location.hash === hash) void load(queryString());
  else location.hash = hash;
}

async function exportCSV() {
  const problem = rangeProblem();
  if (problem) {
    error.value = problem;
    return;
  }
  const query = queryString();
  exporting.value = true;
  try {
    const blob = await api<Blob>("/api/consumption.csv?" + query, { csv: true });
    if (query !== queryString()) return;
    const file = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = file;
    anchor.download = `balancescope-${platform}-consumption-estimate_${start.value}_${end.value}.csv`;
    document.body.append(anchor);
    anchor.click();
    anchor.remove();
    window.setTimeout(() => URL.revokeObjectURL(file), 10000);
    notify("已生成 CSV 文件。");
  } catch (failure) {
    error.value = (failure as Error).message;
  } finally {
    exporting.value = false;
  }
}
</script>

<template>
  <PageHead :title="platformLabel(platform) + ' 每日明细'" subtitle="按账号和币种查询北京时间自然日消耗估算。">
    <PlatformSwitch />
    <button type="button" class="btn" :disabled="!exportEnabled" :aria-busy="exporting ? 'true' : undefined" @click="exportCSV">
      <Icon name="download" />导出 CSV
    </button>
  </PageHead>

  <div id="view-root">
    <section class="panel">
      <div class="panel-head"><h2><Icon name="calendar" extra="panel-icon" />查询范围</h2><span class="small">含首尾日期</span></div>
      <div class="panel-body filter-body">
        <form class="filters" @submit.prevent="submit">
          <FormField label="开始日期" id="date-start">
            <template #default="{ id }"><input :id="id" v-model="start" type="date" required :max="last" @input="error = ''"></template>
          </FormField>
          <FormField label="结束日期" id="date-end">
            <template #default="{ id }"><input :id="id" v-model="end" type="date" required :max="last" @input="error = ''"></template>
          </FormField>
          <button type="submit" class="btn primary"><Icon name="search" />查询</button>
        </form>
        <p v-if="error" class="error" role="alert" tabindex="-1">{{ error }}</p>
      </div>
    </section>

    <section class="panel">
      <div class="panel-head"><h2><Icon name="report" extra="panel-icon" />每日明细</h2><span v-if="rows" class="small">共 {{ rows.length }} 条</span></div>
      <div v-if="loading" class="panel-body muted">正在查询消耗…</div>
      <template v-else-if="rows">
        <DataTable v-if="rows.length" caption="每日消耗估算明细" :columns="columns" :rows="rows" initial-key="date" descending>
          <template #date="{ row }"><span class="mono">{{ row.date }}</span></template>
          <template #name="{ row }"><div class="token-identity"><span class="token-name">{{ row.name }}</span><small>#{{ row.account_id }}</small></div></template>
          <template #currency="{ row }"><span class="currency">{{ row.currency }}</span></template>
          <template #consumption="{ row }">
            <span v-if="row.consumption === null" class="small">无成功采样</span>
            <span v-else class="num">{{ money(row.consumption, row.currency) }}</span>
          </template>
        </DataTable>
        <EmptyState v-else title="此范围暂无记录" description="可以调整日期范围，或等待监控产生采集记录。" icon="report" />
      </template>
    </section>

    <NoteLine text="Kimi、DeepSeek 按同账号、同币种相邻成功余额快照的下降量估算，GLM 按上游累计消费的增量估算，均非官方账单。同账号多 Key 不会重复计算；同一间隔内充值与消费可能相互抵消，赠金到期或人工调账也可能形成偏差。" />
  </div>
</template>
