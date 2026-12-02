<script setup lang="ts">
import { states } from "../lib/format";

withDefaults(defineProps<{ status: string; label?: string; extra?: string }>(), { label: "", extra: "" });
</script>

<template>
  <span :class="['status', status, extra]">{{ label || states[status] || "未知" }}</span>
</template>
