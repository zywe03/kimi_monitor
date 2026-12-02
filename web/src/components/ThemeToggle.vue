<script setup lang="ts">
import Icon from "./Icon.vue";
import { theme, toggleTheme } from "../lib/theme";
</script>

<template>
  <button
    type="button"
    class="icon-button theme-toggle"
    :aria-label="theme === 'dark' ? '切换到白天模式' : '切换到夜间模式'"
    :title="theme === 'dark' ? '切换到白天模式' : '切换到夜间模式'"
    @click="toggleTheme"
  >
    <Icon :name="theme === 'dark' ? 'sun' : 'moon'" />
  </button>
</template>
