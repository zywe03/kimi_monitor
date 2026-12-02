<script setup lang="ts">
import { toast } from "../lib/toast";
</script>

<template>
  <div id="notice" class="toast" role="status" aria-atomic="true">{{ toast }}</div>
</template>
