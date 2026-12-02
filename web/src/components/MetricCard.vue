<script setup lang="ts">
import Icon from "./Icon.vue";

withDefaults(defineProps<{ label: string; icon: string; value: string; note: string; hero?: boolean }>(), { hero: false });
</script>

<template>
  <div :class="['metric', { hero }]">
    <div class="metric-label"><Icon :name="icon" />{{ label }}</div>
    <div :class="[hero ? 'hero-value' : 'metric-value', { 'compact-value': value.length > 15 }]">{{ value }}</div>
    <div class="metric-note">{{ note }}</div>
  </div>
</template>
