<script setup lang="ts">
import { nextTick, ref, useId, watch } from "vue";
import Icon from "./Icon.vue";

const props = withDefaults(defineProps<{ open: boolean; title: string; preview?: boolean; busy?: boolean }>(), {
  preview: false,
  busy: false,
});

const emit = defineEmits<{ close: [] }>();

const dialog = ref<HTMLDialogElement | null>(null);
const titleId = "dialog-title-" + useId();

watch(
  () => props.open,
  async open => {
    await nextTick();
    const element = dialog.value;
    if (!element) return;
    if (open && !element.open) {
      element.showModal();
      const target =
        element.querySelector<HTMLElement>("[data-autofocus]") ??
        element.querySelector<HTMLElement>("input, textarea, select");
      target?.focus();
    } else if (!open && element.open) {
      element.close();
    }
  },
);

function cancel(event: Event) {
  if (props.busy) event.preventDefault();
  else emit("close");
}

function close() {
  if (!props.busy) emit("close");
}
</script>

<template>
  <dialog ref="dialog" :class="{ preview }" :aria-labelledby="titleId" @cancel="cancel" @close="emit('close')">
    <div class="dialog-header">
      <h2 :id="titleId">{{ title }}</h2>
      <button type="button" class="icon-button close-dialog" aria-label="关闭" :disabled="busy" @click="close">
        <Icon name="close" />
      </button>
    </div>
    <slot />
  </dialog>
</template>
