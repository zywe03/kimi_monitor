<script setup lang="ts">
import Icon from "./Icon.vue";

defineProps<{ text?: string }>();
</script>

<template>
  <div class="note-line"><Icon name="info" /><p><slot>{{ text }}</slot></p></div>
</template>
