<script setup lang="ts">
import type { TokenRow } from "../lib/types";

withDefaults(defineProps<{ token: Pick<TokenRow, "id" | "name" | "remark">; withRemark?: boolean }>(), { withRemark: false });
</script>

<template>
  <div class="token-identity">
    <span class="token-name">{{ token.name }}</span>
    <span class="token-id">#{{ token.id }}</span>
    <small v-if="withRemark" class="small">{{ token.remark || "无备注" }}</small>
  </div>
</template>
