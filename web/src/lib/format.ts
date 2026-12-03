export const states: Record<string, string> = {
  normal: "正常",
  low: "余额不足",
  exhausted: "已用尽",
  error: "采集异常",
  unavailable: "平台不可用",
  pending: "待采集",
  paused: "已暂停",
};

const dayFormat = new Intl.DateTimeFormat("en-CA", {
  timeZone: "Asia/Shanghai",
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
});

const timestampFormat = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai",
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});

const collator = new Intl.Collator("zh-CN", { numeric: true, sensitivity: "base" });

export function compareText(a: string, b: string): number {
  return collator.compare(a, b);
}

export function timeText(value: string | null | undefined): string {
  return value ? timestampFormat.format(new Date(value)) : "尚未采集";
}

export function today(): string {
  return dayFormat.format(new Date());
}

export function previousDays(date: string, count: number): string {
  const value = new Date(date + "T00:00:00Z");
  value.setUTCDate(value.getUTCDate() - count);
  return value.toISOString().slice(0, 10);
}

/** 将接口返回的十进制金额字符串转换为微元整数，避免浮点误差。 */
export function micros(value: string | null | undefined): bigint | null {
  if (value == null) return null;
  const [whole, fraction = ""] = String(value).replace(/^-/, "").split(".");
  const units = BigInt(whole) * 1000000n + BigInt(fraction.padEnd(6, "0"));
  return String(value).startsWith("-") ? -units : units;
}

export function money(value: string | bigint | null | undefined, currency = "CNY"): string {
  if (value == null) return "—";
  const units = typeof value === "bigint" ? value : micros(value);
  if (units == null) return "—";
  const abs = units < 0n ? -units : units;
  const decimal = (abs % 1000000n).toString().padStart(6, "0").replace(/0+$/, "").padEnd(2, "0");
  const symbol = currency === "USD" ? "US$" : currency === "CNY" ? "¥" : currency + " ";
  return (units < 0n ? "−" : "") + symbol + (abs / 1000000n).toLocaleString("zh-CN") + "." + decimal;
}

export function decimalShort(value: string): string {
  if (!value.includes(".")) return value;
  return value.replace(/0+$/, "").replace(/\.$/, "");
}

export function sumKnown<T extends Record<string, unknown>>(items: T[], key: keyof T): bigint | null {
  let total: bigint | null = null;
  for (const item of items) {
    const units = micros(item[key] as string | null | undefined);
    if (units == null) continue;
    total = (total ?? 0n) + units;
  }
  return total;
}

export function intervalLabel(seconds: number): string {
  if (seconds < 60) return seconds + " 秒";
  if (seconds % 3600 === 0) return seconds / 3600 + " 小时";
  return Number((seconds / 60).toFixed(1)) + " 分钟";
}
