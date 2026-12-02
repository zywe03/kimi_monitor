import { ref } from "vue";

export const toast = ref("");

let timer: number | undefined;

export function notify(message: string) {
  window.clearTimeout(timer);
  toast.value = message;
  timer = window.setTimeout(() => {
    toast.value = "";
  }, 4500);
}
