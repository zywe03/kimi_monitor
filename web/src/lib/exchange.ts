import { readonly, ref } from "vue";

const current = ref("7.000000");

/** 顶栏与设置页共享当前生效的 1 USD 对应 CNY 汇率。 */
export const usdCNYRate = readonly(current);

export function setUSDCNYRate(value: string) {
  current.value = value;
}
