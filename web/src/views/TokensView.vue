<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import DataTable, { type Column } from "../components/DataTable.vue";
import EmptyState from "../components/EmptyState.vue";
import FormField from "../components/FormField.vue";
import Icon from "../components/Icon.vue";
import ModalDialog from "../components/ModalDialog.vue";
import PageHead from "../components/PageHead.vue";
import StatusBadge from "../components/StatusBadge.vue";
import TokenLabel from "../components/TokenLabel.vue";
import { api } from "../lib/api";
import { timeText } from "../lib/format";
import { notify } from "../lib/toast";
import type { OverviewData, TokenRow } from "../lib/types";

const data = ref<OverviewData | null>(null);
const loading = ref(true);
const error = ref("");

const formOpen = ref(false);
const editing = ref<TokenRow | null>(null);
const apiKey = ref("");
const remark = ref("");
const formError = ref("");
const formBusy = ref(false);

const deleteOpen = ref(false);
const deleting = ref<TokenRow | null>(null);
const deleteBusy = ref(false);

const monitoringBusy = ref(new Set<number>());

const tokens = computed(() => data.value?.tokens ?? []);

const columns: Column[] = [
  { key: "name", title: "令牌名称", value: row => row.name },
  { key: "remark", title: "令牌备注", value: row => row.remark, format: row => row.remark || "—" },
  { key: "created", title: "添加时间", value: row => Date.parse(row.created_at) },
  { key: "monitoring", title: "API 额度查询", value: row => row.monitoring_enabled },
  { key: "actions", title: "操作", cls: "align-right" },
];

async function load() {
  try {
    data.value = await api<OverviewData>("/api/overview");
    error.value = "";
  } catch (failure) {
    error.value = (failure as Error).message;
  } finally {
    loading.value = false;
  }
}

onMounted(load);

function openCreate() {
  editing.value = null;
  apiKey.value = "";
  remark.value = "";
  formError.value = "";
  formOpen.value = true;
}

function openEdit(token: TokenRow) {
  editing.value = token;
  apiKey.value = "#" + token.id + " · " + token.name;
  remark.value = token.remark || "";
  formError.value = "";
  formOpen.value = true;
}

async function submitForm() {
  formBusy.value = true;
  formError.value = "";
  try {
    const note = remark.value.trim();
    if ([...note].length > 256) throw new Error("备注最多可包含 256 个字符。");
    if (editing.value) {
      await api("/api/tokens/" + editing.value.id, { method: "PATCH", data: { remark: note } });
    } else {
      await api("/api/tokens", { method: "POST", data: { api_key: apiKey.value.trim(), remark: note } });
    }
    notify(editing.value ? "令牌备注已更新。" : "令牌已添加，将在下一轮采集时查询余额。");
    formOpen.value = false;
    await load();
  } catch (failure) {
    formError.value = (failure as Error).message;
  } finally {
    formBusy.value = false;
  }
}

function openDelete(token: TokenRow) {
  deleting.value = token;
  deleteBusy.value = false;
  deleteOpen.value = true;
}

async function confirmDelete() {
  const token = deleting.value;
  if (!token) return;
  deleteBusy.value = true;
  try {
    await api("/api/tokens/" + token.id, { method: "DELETE" });
    deleteOpen.value = false;
    notify("令牌已删除。");
    await load();
  } catch (failure) {
    notify((failure as Error).message);
  } finally {
    deleteBusy.value = false;
  }
}

async function toggleMonitoring(token: TokenRow) {
  const enabled = !token.monitoring_enabled;
  monitoringBusy.value = new Set(monitoringBusy.value).add(token.id);
  try {
    await api("/api/tokens/" + token.id + "/monitoring", { method: "PUT", data: { enabled } });
    token.monitoring_enabled = enabled;
    notify(enabled ? "已开启 API 额度查询，将从下一轮开始采集。" : "已暂停 API 额度查询，历史余额和消耗记录仍会保留。");
  } catch (failure) {
    notify((failure as Error).message);
  } finally {
    const next = new Set(monitoringBusy.value);
    next.delete(token.id);
    monitoringBusy.value = next;
  }
}

function monitoringLabel(token: TokenRow): string {
  return (token.monitoring_enabled ? "暂停" : "开启") + " #" + token.id + " " + token.name + " 的 API 额度查询";
}
</script>

<template>
  <PageHead title="令牌管理" subtitle="管理参与余额采集的 API Key、备注与额度查询状态。">
    <button type="button" class="btn primary" @click="openCreate"><Icon name="plus" />添加令牌</button>
  </PageHead>

  <p v-if="loading" class="muted">正在加载…</p>
  <section v-else-if="error && !data" class="panel">
    <EmptyState title="数据加载失败" :description="error" icon="info">
      <button type="button" class="btn primary" @click="load"><Icon name="refresh" />重新加载</button>
    </EmptyState>
  </section>
  <section v-else class="panel">
    <div class="panel-head">
      <h2><Icon name="token" extra="panel-icon" />监控令牌</h2>
      <span class="small">共 {{ tokens.length }} 个</span>
    </div>
    <EmptyState
      v-if="!tokens.length"
      title="还没有监控令牌"
      description="添加第一个 API Key 后，即可在下一轮采集中查看余额。"
      icon="token"
    >
      <button type="button" class="btn primary" @click="openCreate"><Icon name="plus" />添加令牌</button>
    </EmptyState>
    <DataTable v-else caption="监控令牌列表" :columns="columns" :rows="tokens">
      <template #name="{ row }"><TokenLabel :token="row" /></template>
      <template #created="{ row }"><time :datetime="row.created_at">{{ timeText(row.created_at) }}</time></template>
      <template #monitoring="{ row }">
        <StatusBadge
          :status="row.monitoring_enabled ? 'normal' : 'paused'"
          :label="row.monitoring_enabled ? '已开启' : '已暂停'"
          extra="monitoring-status"
        />
      </template>
      <template #actions="{ row }">
        <div class="row-actions">
          <button type="button" class="icon-button" :aria-label="'编辑 #' + row.id + ' ' + row.name + ' 的备注'" title="编辑备注" @click="openEdit(row)">
            <Icon name="edit" />
          </button>
          <button
            type="button"
            class="icon-button"
            :aria-label="monitoringLabel(row)"
            :title="monitoringLabel(row)"
            :disabled="monitoringBusy.has(row.id)"
            @click="toggleMonitoring(row)"
          >
            <Icon :name="row.monitoring_enabled ? 'pause' : 'play'" />
          </button>
          <button type="button" class="icon-button" :aria-label="'删除 #' + row.id + ' ' + row.name" title="删除令牌" @click="openDelete(row)">
            <Icon name="trash" />
          </button>
        </div>
      </template>
    </DataTable>
  </section>

  <ModalDialog
    :open="formOpen"
    :title="editing ? '编辑令牌备注' : '添加监控令牌'"
    :busy="formBusy"
    @close="formOpen = false"
  >
    <form method="post" @submit.prevent="submitForm">
      <FormField :label="editing ? '令牌名称' : 'API Key'" :hint="editing ? 'API Key 在添加后保持固定。' : '填写以 sk- 开头的普通 Kimi API Key。保存后仅显示打码名称。'">
        <template #default="{ id, hintId }">
          <input
            :id="id"
            v-model="apiKey"
            :type="editing ? 'text' : 'password'"
            :readonly="!!editing"
            :required="!editing"
            :minlength="editing ? undefined : 15"
            maxlength="4096"
            autocomplete="off"
            spellcheck="false"
            :aria-describedby="hintId"
            :data-autofocus="editing ? undefined : ''"
          >
        </template>
      </FormField>
      <FormField label="令牌备注（选填）" hint="最多 256 个字符，可留空。">
        <template #default="{ id, hintId }">
          <textarea
            :id="id"
            v-model="remark"
            :aria-describedby="hintId"
            :data-autofocus="editing ? '' : undefined"
          />
        </template>
      </FormField>
      <p v-if="formError" class="error" role="alert" tabindex="-1">{{ formError }}</p>
      <div class="form-footer">
        <button type="button" class="btn" :disabled="formBusy" @click="formOpen = false">取消</button>
        <button type="submit" class="btn primary" :disabled="formBusy" :aria-busy="formBusy ? 'true' : undefined">
          {{ editing ? "保存备注" : "添加令牌" }}
        </button>
      </div>
    </form>
  </ModalDialog>

  <ModalDialog :open="deleteOpen" title="删除监控令牌？" :busy="deleteBusy" @close="deleteOpen = false">
    <div v-if="deleting" class="selected-token">
      <div class="token-identity">
        <span class="token-name">{{ deleting.name }}</span>
        <span class="token-id">#{{ deleting.id }}</span>
        <small class="small">{{ deleting.remark || "无备注" }}</small>
      </div>
    </div>
    <p class="dialog-help">删除将一并清除该令牌的余额和消耗历史。此操作无法撤销。</p>
    <div class="form-footer">
      <button type="button" class="btn" :disabled="deleteBusy" data-autofocus @click="deleteOpen = false">取消</button>
      <button type="button" class="btn danger" :disabled="deleteBusy" :aria-busy="deleteBusy ? 'true' : undefined" @click="confirmDelete">
        删除令牌
      </button>
    </div>
  </ModalDialog>
</template>
