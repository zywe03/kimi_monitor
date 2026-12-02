<script setup lang="ts">
import Icon from "./Icon.vue";

defineProps<{ title: string; description: string; icon: string }>();
</script>

<template>
  <div class="empty">
    <span class="icon-tile"><Icon :name="icon" /></span>
    <h3>{{ title }}</h3>
    <p>{{ description }}</p>
    <slot />
  </div>
</template>
