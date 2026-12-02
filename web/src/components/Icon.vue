<script setup lang="ts">
import { iconsURL } from "../lib/assets";

defineProps<{ name: string; extra?: string }>();
</script>

<template>
  <svg :class="['icon', extra]" aria-hidden="true"><use :href="`${iconsURL}#${name}`" /></svg>
</template>
