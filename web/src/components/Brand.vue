<script setup lang="ts">
import { markURL } from "../lib/assets";

withDefaults(defineProps<{ size?: number }>(), { size: 37 });
</script>

<template>
  <span class="brand"><img :src="markURL" :width="size" :height="size" alt=""><span>Balance<b>Scope</b></span></span>
</template>
