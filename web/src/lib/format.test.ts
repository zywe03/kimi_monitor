import { expect, test } from "bun:test";
import { decimalShort, micros, money } from "./format";

test("金额使用 bigint 微单位并区分币种", () => {
  expect(micros("433256.456100")).toBe(433256456100n);
  expect(micros("-6.404450")).toBe(-6404450n);
  expect(money("433256.456100", "CNY")).toBe("¥433,256.4561");
  expect(money("110.00", "CNY")).toBe("¥110.00");
  expect(money("20.00", "USD")).toBe("US$20.00");
  expect(money("-6.404450", "USD")).toBe("−US$6.40445");
  expect(money(null, "USD")).toBe("—");
});

test("预警线只缩短展示，不改变精确金额交换", () => {
  expect(decimalShort("400.000000")).toBe("400");
  expect(decimalShort("10.500000")).toBe("10.5");
  expect(decimalShort("0.000001")).toBe("0.000001");
});
