<script setup lang="ts">
import { computed, useId } from "vue";

const props = withDefaults(defineProps<{ label: string; hint?: string; id?: string }>(), { hint: "", id: "" });

const generated = useId();
const fieldId = computed(() => props.id || "field-" + generated);
const hintId = computed(() => fieldId.value + "-hint");
</script>

<template>
  <div class="field">
    <label :for="fieldId">{{ label }}</label>
    <slot :id="fieldId" :hint-id="hint ? hintId : undefined" />
    <p v-if="hint" :id="hintId" class="hint">{{ hint }}</p>
  </div>
</template>
