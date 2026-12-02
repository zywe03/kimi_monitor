<script setup lang="ts">
import Icon from "./Icon.vue";

defineProps<{ title: string; icon: string }>();
</script>

<template>
  <section class="panel">
    <div class="panel-head">
      <h2><Icon :name="icon" extra="panel-icon" />{{ title }}</h2>
      <slot name="actions" />
    </div>
    <slot />
  </section>
</template>
