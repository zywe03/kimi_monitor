<script setup lang="ts">
import { computed, ref, shallowRef, useId, watch } from "vue";
import Icon from "./Icon.vue";
import { compareText } from "../lib/format";

export interface Column {
  key: string;
  title: string;
  cls?: string;
  mono?: boolean;
  /** 提供排序值时该列可点击排序。 */
  value?: (row: any) => string | number | bigint | boolean | null | undefined;
  /** 默认单元格文本，缺省时读取 row[key]。 */
  format?: (row: any) => string;
}

const props = withDefaults(
  defineProps<{
    caption: string;
    columns: Column[];
    rows: any[];
    kind?: string;
    initialKey?: string;
    descending?: boolean;
    pageSize?: number;
  }>(),
  { kind: "", initialKey: "", descending: false, pageSize: 25 },
);

const captionId = "table-caption-" + useId();
const announcement = ref("");
const page = ref(0);
// 列对象来自父组件的普通数组，使用 shallowRef 保持身份比较，避免被包成响应式代理。
const sortColumn = shallowRef<Column | null>(props.initialKey ? props.columns.find(col => col.key === props.initialKey) ?? null : null);
const direction = ref(props.descending ? -1 : 1);

function baseCompare(a: unknown, b: unknown): number {
  if (a == null) return b == null ? 0 : 1;
  if (b == null) return -1;
  if (typeof a === "string" || typeof b === "string") return compareText(String(a), String(b));
  return a > b ? 1 : a < b ? -1 : 0;
}

const ordered = computed(() => {
  const column = sortColumn.value;
  if (!column?.value) return props.rows;
  const key = column.value;
  return [...props.rows].sort((a, b) => direction.value * baseCompare(key(a), key(b)));
});

const pageCount = computed(() => Math.max(1, Math.ceil(props.rows.length / props.pageSize)));
const pageRows = computed(() => ordered.value.slice(page.value * props.pageSize, (page.value + 1) * props.pageSize));

watch(
  () => props.rows,
  () => {
    page.value = 0;
  },
);

watch(pageCount, count => {
  if (page.value >= count) page.value = count - 1;
});

function sortBy(column: Column) {
  if (!column.value) return;
  direction.value = column === sortColumn.value ? -direction.value : 1;
  sortColumn.value = column;
  page.value = 0;
  announcement.value = "已按" + column.title + (direction.value === 1 ? "升序" : "降序") + "排列。";
}

function text(column: Column, row: any): string {
  if (column.format) return column.format(row);
  const value = row[column.key];
  return value == null ? "—" : String(value);
}

function ariaSort(column: Column): "ascending" | "descending" | undefined {
  if (column !== sortColumn.value) return undefined;
  return direction.value === 1 ? "ascending" : "descending";
}
</script>

<template>
  <div>
    <div class="table-region" tabindex="0" role="region" :aria-labelledby="captionId">
      <table :class="kind">
        <caption :id="captionId" class="sr-only">{{ caption }}</caption>
        <thead>
          <tr>
            <th v-for="column in columns" :key="column.key" scope="col" :class="column.cls" :aria-sort="ariaSort(column)">
              <button v-if="column.value" type="button" @click="sortBy(column)">{{ column.title }}<Icon name="sort" /></button>
              <template v-else>{{ column.title }}</template>
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, index) in pageRows" :key="index">
            <template v-for="(column, cell) in columns" :key="column.key">
              <th v-if="cell === 0" scope="row" :class="column.cls">
                <slot :name="column.key" :row="row">{{ text(column, row) }}</slot>
              </th>
              <td v-else :class="column.cls">
                <slot :name="column.key" :row="row">
                  <span v-if="column.mono" class="num">{{ text(column, row) }}</span>
                  <template v-else>{{ text(column, row) }}</template>
                </slot>
              </td>
            </template>
          </tr>
        </tbody>
      </table>
    </div>
    <div v-if="rows.length > pageSize" class="pager">
      <span class="small">第 {{ page + 1 }} / {{ pageCount }} 页 · 共 {{ rows.length }} 条</span>
      <div class="actions">
        <button type="button" class="btn" :disabled="page === 0" @click="page--">上一页</button>
        <button type="button" class="btn" :disabled="(page + 1) * pageSize >= rows.length" @click="page++">下一页</button>
      </div>
    </div>
    <div class="sr-only" role="status">{{ announcement }}</div>
  </div>
</template>
