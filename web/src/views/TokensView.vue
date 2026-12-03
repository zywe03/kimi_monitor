<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import EmptyState from "../components/EmptyState.vue";
import FormField from "../components/FormField.vue";
import Icon from "../components/Icon.vue";
import ModalDialog from "../components/ModalDialog.vue";
import PageHead from "../components/PageHead.vue";
import PlatformSwitch from "../components/PlatformSwitch.vue";
import StatusBadge from "../components/StatusBadge.vue";
import { api } from "../lib/api";
import { timeText } from "../lib/format";
import { currentPlatform, platformLabel } from "../lib/platform";
import { notify } from "../lib/toast";
import type { AccountRow, KeyRow, OverviewData } from "../lib/types";

const platform = currentPlatform();
const label = platformLabel(platform);
const data = ref<OverviewData | null>(null);
const loading = ref(true);
const loadError = ref("");
const busy = ref("");
const modalError = ref("");

const accounts = computed(() => data.value?.accounts ?? []);

const accountOpen = ref(false);
const editingAccount = ref<AccountRow | null>(null);
const accountName = ref("");
const accountRemark = ref("");

const keyOpen = ref(false);
const keyAccount = ref<AccountRow | null>(null);
const editingKey = ref<KeyRow | null>(null);
const keySecret = ref("");
const keyRemark = ref("");

const archiveTarget = ref<{ account: AccountRow; key?: KeyRow } | null>(null);
const archiveOpen = computed(() => archiveTarget.value !== null);
const archiveTitle = computed(() => archiveTarget.value?.key ? "归档 API Key？" : "归档账号？");

const moveTarget = ref<{ account: AccountRow; key: KeyRow } | null>(null);
const moveAccountID = ref(0);
const moveOpen = computed(() => moveTarget.value !== null);
const moveAccounts = computed(() => accounts.value.filter(account => account.id !== moveTarget.value?.account.id));

const mergeSource = ref<AccountRow | null>(null);
const mergeTargetID = ref(0);
const mergeOpen = computed(() => mergeSource.value !== null);
const mergeTargets = computed(() => accounts.value.filter(account => account.id !== mergeSource.value?.id));

const keyHint = computed(() => {
  switch (platform) {
    case "deepseek":
      return "填写用于 DeepSeek 账号余额查询的 API Key。保存后仅显示打码名称。";
    case "glm":
      return "填写用于 GLM 账号余额查询的智谱开放平台 API Key。保存后仅显示打码名称。";
    default:
      return "填写以 sk- 开头的普通 Kimi API Key。保存后仅显示打码名称。";
  }
});

async function load() {
  loading.value = true;
  try {
    data.value = await api<OverviewData>("/api/overview?platform=" + platform);
    loadError.value = "";
  } catch (failure) {
    loadError.value = (failure as Error).message;
  } finally {
    loading.value = false;
  }
}
onMounted(load);

function openAccount(account?: AccountRow) {
  editingAccount.value = account ?? null;
  accountName.value = account?.name ?? "";
  accountRemark.value = account?.remark ?? "";
  modalError.value = "";
  accountOpen.value = true;
}

async function submitAccount() {
  busy.value = "account-form";
  modalError.value = "";
  try {
    const name = accountName.value.trim();
    const remark = accountRemark.value.trim();
    if (!name) throw new Error("请输入账号名称。");
    if ([...name].length > 128) throw new Error("账号名称最多 128 个字符。");
    if ([...remark].length > 256) throw new Error("备注最多 256 个字符。");
    if (editingAccount.value) {
      await api(`/api/accounts/${editingAccount.value.id}`, { method: "PATCH", data: { name, remark } });
    } else {
      await api("/api/accounts", { method: "POST", data: { platform, name, remark } });
    }
    accountOpen.value = false;
    notify(editingAccount.value ? "账号信息已保存。" : "账号已创建，请继续添加 API Key。");
    await load();
  } catch (failure) {
    modalError.value = (failure as Error).message;
  } finally {
    busy.value = "";
  }
}

function openKey(account: AccountRow, key?: KeyRow) {
  keyAccount.value = account;
  editingKey.value = key ?? null;
  keySecret.value = "";
  keyRemark.value = key?.remark ?? "";
  modalError.value = "";
  keyOpen.value = true;
}

async function submitKey() {
  const account = keyAccount.value;
  if (!account) return;
  busy.value = "key-form";
  modalError.value = "";
  try {
    const remark = keyRemark.value.trim();
    if ([...remark].length > 256) throw new Error("备注最多 256 个字符。");
    if (editingKey.value) {
      await api(`/api/keys/${editingKey.value.id}`, { method: "PATCH", data: { remark } });
    } else {
      const secret = keySecret.value.trim();
      if (!secret) throw new Error("请输入 API Key。");
      await api(`/api/accounts/${account.id}/keys`, { method: "POST", data: { api_key: secret, remark } });
      keySecret.value = "";
    }
    keyOpen.value = false;
    notify(editingKey.value ? "Key 备注已保存。" : "Key 已添加；同账号余额不会重复汇总。");
    await load();
  } catch (failure) {
    modalError.value = (failure as Error).message;
  } finally {
    busy.value = "";
  }
}

async function toggleAccount(account: AccountRow) {
  busy.value = `account-${account.id}`;
  try {
    const enabled = !account.monitoring_enabled;
    await api(`/api/accounts/${account.id}/monitoring`, { method: "PUT", data: { enabled } });
    account.monitoring_enabled = enabled;
    notify(enabled ? "账号已恢复采集。" : "账号已暂停采集，历史数据保留。");
  } catch (failure) {
    notify((failure as Error).message);
  } finally {
    busy.value = "";
  }
}

async function toggleKey(key: KeyRow) {
  busy.value = `key-${key.id}`;
  try {
    const enabled = !key.monitoring_enabled;
    await api(`/api/keys/${key.id}/enabled`, { method: "PUT", data: { enabled } });
    key.monitoring_enabled = enabled;
    notify(enabled ? "Key 已允许用于账号采集。" : "Key 已停用；其他启用 Key 仍可查询该账号。");
  } catch (failure) {
    notify((failure as Error).message);
  } finally {
    busy.value = "";
  }
}

function askArchive(account: AccountRow, key?: KeyRow) {
  archiveTarget.value = { account, key };
}

async function confirmArchive() {
  const target = archiveTarget.value;
  if (!target) return;
  busy.value = "archive";
  try {
    if (target.key) await api(`/api/keys/${target.key.id}`, { method: "DELETE" });
    else await api(`/api/accounts/${target.account.id}`, { method: "DELETE" });
    archiveTarget.value = null;
    notify(target.key ? "Key 已归档，密文已清除，历史仍保留。" : "账号已归档，所有凭据密文已清除，历史仍保留。");
    await load();
  } catch (failure) {
    notify((failure as Error).message);
  } finally {
    busy.value = "";
  }
}

function openMove(account: AccountRow, key: KeyRow) {
  const targets = accounts.value.filter(item => item.id !== account.id);
  if (!targets.length) {
    notify("请先创建同平台的另一个账号。");
    return;
  }
  moveTarget.value = { account, key };
  moveAccountID.value = targets[0].id;
}

async function submitMove() {
  const target = moveTarget.value;
  if (!target) return;
  busy.value = "move";
  try {
    await api(`/api/keys/${target.key.id}/move`, { method: "POST", data: { target_account_id: moveAccountID.value } });
    moveTarget.value = null;
    notify("Key 已移动；移动前的历史仍属于原账号。");
    await load();
  } catch (failure) {
    notify((failure as Error).message);
  } finally {
    busy.value = "";
  }
}

function openMerge(account: AccountRow) {
  const targets = accounts.value.filter(item => item.id !== account.id);
  if (!targets.length) {
    notify("请先创建同平台的另一个账号。");
    return;
  }
  mergeSource.value = account;
  mergeTargetID.value = targets[0].id;
}

async function submitMerge() {
  const source = mergeSource.value;
  if (!source) return;
  busy.value = "merge";
  try {
    await api(`/api/accounts/${source.id}/merge`, { method: "POST", data: { target_account_id: mergeTargetID.value } });
    mergeSource.value = null;
    notify("账号已归并；源账号已归档，历史快照归属未改写。");
    await load();
  } catch (failure) {
    notify((failure as Error).message);
  } finally {
    busy.value = "";
  }
}
</script>

<template>
  <PageHead :title="label + ' 账号与 Key'" subtitle="同账号多个 Key 共用一份账号余额和历史估算。">
    <PlatformSwitch />
    <button type="button" class="btn primary" @click="openAccount()"><Icon name="plus" />创建账号</button>
  </PageHead>

  <p v-if="loading" class="muted">正在加载…</p>
  <section v-else-if="loadError && !data" class="panel">
    <EmptyState title="数据加载失败" :description="loadError" icon="info">
      <button type="button" class="btn primary" @click="load"><Icon name="refresh" />重新加载</button>
    </EmptyState>
  </section>
  <template v-else>
    <EmptyState
      v-if="!accounts.length"
      class="panel"
      :title="'还没有 ' + label + ' 账号'"
      description="先创建账号，再在账号下添加一个或多个 API Key。"
      icon="token"
    >
      <button type="button" class="btn primary" @click="openAccount()"><Icon name="plus" />创建账号</button>
    </EmptyState>
    <div v-else id="view-root" class="management-list">
      <section v-for="account in accounts" :key="account.id" class="panel account-management">
        <div class="panel-head">
          <div>
            <h2><span class="token-id">#{{ account.id }}</span> {{ account.name }}</h2>
            <p class="small subhead">{{ account.remark || "无账号备注" }} · {{ account.keys.length }} 个 Key</p>
          </div>
          <StatusBadge :status="account.monitoring_enabled ? 'normal' : 'paused'" :label="account.monitoring_enabled ? '采集中' : '已暂停'" />
        </div>
        <div class="panel-body account-management-body">
          <div class="account-actions">
            <button type="button" class="btn" @click="openAccount(account)"><Icon name="edit" />编辑账号</button>
            <button type="button" class="btn" :disabled="busy === `account-${account.id}`" @click="toggleAccount(account)">
              <Icon :name="account.monitoring_enabled ? 'pause' : 'play'" />{{ account.monitoring_enabled ? "暂停采集" : "恢复采集" }}
            </button>
            <button type="button" class="btn" @click="openMerge(account)">归并到其他账号</button>
            <button type="button" class="btn danger" @click="askArchive(account)">归档账号</button>
            <span class="small">创建于 {{ timeText(account.created_at) }}</span>
          </div>

          <div class="key-list">
            <article v-for="key in account.keys" :key="key.id" class="key-row">
              <div class="key-identity">
                <strong class="token-name">{{ key.name }}</strong>
                <span class="token-id">#{{ key.id }}</span>
                <small>{{ key.remark || "无 Key 备注" }}</small>
              </div>
              <StatusBadge :status="key.monitoring_enabled ? 'normal' : 'paused'" :label="key.monitoring_enabled ? '可用' : '已停用'" />
              <div class="row-actions">
                <button type="button" class="btn" :aria-label="`编辑 ${key.name} 备注`" @click="openKey(account, key)">编辑</button>
                <button type="button" class="btn" :disabled="busy === `key-${key.id}`" @click="toggleKey(key)">
                  {{ key.monitoring_enabled ? "停用" : "启用" }}
                </button>
                <button type="button" class="btn" @click="openMove(account, key)">移动</button>
                <button type="button" class="icon-button" :aria-label="`归档 ${key.name}`" title="归档 Key" @click="askArchive(account, key)">
                  <Icon name="trash" />
                </button>
              </div>
            </article>
          </div>
          <button type="button" class="btn add-key" @click="openKey(account)"><Icon name="plus" />添加 Key</button>
        </div>
      </section>
    </div>
  </template>

  <ModalDialog :open="accountOpen" :title="editingAccount ? '编辑账号' : '创建 ' + label + ' 账号'" :busy="busy === 'account-form'" @close="accountOpen = false">
    <form @submit.prevent="submitAccount">
      <FormField label="账号名称" hint="用于区分上游账号，最多 128 个字符。">
        <template #default="{ id, hintId }"><input :id="id" v-model="accountName" required maxlength="128" :aria-describedby="hintId" data-autofocus></template>
      </FormField>
      <FormField label="账号备注（选填）" hint="最多 256 个字符。">
        <template #default="{ id }"><textarea :id="id" v-model="accountRemark" /></template>
      </FormField>
      <p v-if="modalError" class="error" role="alert">{{ modalError }}</p>
      <div class="form-footer"><button type="button" class="btn" @click="accountOpen = false">取消</button><button type="submit" class="btn primary">保存账号</button></div>
    </form>
  </ModalDialog>

  <ModalDialog :open="keyOpen" :title="editingKey ? '编辑 Key 备注' : '向 ' + keyAccount?.name + ' 添加 Key'" :busy="busy === 'key-form'" @close="keyOpen = false">
    <form @submit.prevent="submitKey">
      <FormField v-if="!editingKey" label="API Key" :hint="keyHint">
        <template #default="{ id, hintId }">
          <input :id="id" v-model="keySecret" type="password" required minlength="12" maxlength="4096" autocomplete="off" spellcheck="false" :aria-describedby="hintId" data-autofocus>
        </template>
      </FormField>
      <FormField label="Key 备注（选填）" hint="例如主用、备用或所属环境。">
        <template #default="{ id }"><textarea :id="id" v-model="keyRemark" data-autofocus /></template>
      </FormField>
      <p v-if="modalError" class="error" role="alert">{{ modalError }}</p>
      <div class="form-footer"><button type="button" class="btn" @click="keyOpen = false">取消</button><button type="submit" class="btn primary">保存 Key</button></div>
    </form>
  </ModalDialog>

  <ModalDialog :open="archiveOpen" :title="archiveTitle" :busy="busy === 'archive'" @close="archiveTarget = null">
    <p class="dialog-help">
      {{ archiveTarget?.key ? "归档后该 Key 不再参与采集，密文会清除。" : "归档后账号停止采集，其下所有 Key 的密文会清除。" }}
      历史余额和每日估算仍会保留，不会级联删除。
    </p>
    <div class="form-footer"><button type="button" class="btn" data-autofocus @click="archiveTarget = null">取消</button><button type="button" class="btn danger" @click="confirmArchive">确认归档</button></div>
  </ModalDialog>

  <ModalDialog :open="moveOpen" title="移动 Key 到其他账号" :busy="busy === 'move'" @close="moveTarget = null">
    <p class="dialog-help">只影响移动后的采集归属；已有历史快照仍属于原账号，不会重写。</p>
    <FormField label="目标账号">
      <template #default="{ id }"><select :id="id" v-model.number="moveAccountID" data-autofocus><option v-for="account in moveAccounts" :key="account.id" :value="account.id">#{{ account.id }} {{ account.name }}</option></select></template>
    </FormField>
    <div class="form-footer"><button type="button" class="btn" @click="moveTarget = null">取消</button><button type="button" class="btn primary" @click="submitMove">确认移动</button></div>
  </ModalDialog>

  <ModalDialog :open="mergeOpen" title="归并账号" :busy="busy === 'merge'" @close="mergeSource = null">
    <p class="dialog-help">源账号 <strong>#{{ mergeSource?.id }} {{ mergeSource?.name }}</strong> 的活跃 Key 将移到目标账号，随后源账号归档。只影响未来采集，历史每日明细仍属于原账号，不做追溯去重。</p>
    <FormField label="目标账号">
      <template #default="{ id }"><select :id="id" v-model.number="mergeTargetID" data-autofocus><option v-for="account in mergeTargets" :key="account.id" :value="account.id">#{{ account.id }} {{ account.name }}</option></select></template>
    </FormField>
    <div class="form-footer"><button type="button" class="btn" @click="mergeSource = null">取消</button><button type="button" class="btn danger" @click="submitMerge">确认归并</button></div>
  </ModalDialog>
</template>
