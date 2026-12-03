<script setup lang="ts">
import { computed } from "vue";
import { currentPlatform, pageURL, platforms } from "../lib/platform";
import { route } from "../lib/route";

const active = computed(() => currentPlatform());
</script>

<template>
  <nav class="platform-switch" aria-label="选择上游平台">
    <a
      v-for="platform in platforms"
      :key="platform.value"
      :href="pageURL(route.name, platform.value, true)"
      :aria-current="active === platform.value ? 'page' : undefined"
      :title="platform.description"
    >{{ platform.label }}</a>
  </nav>
</template>
