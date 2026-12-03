import type { Platform } from "./platform";
export type { Platform } from "./platform";

export interface KeyRow {
  id: number;
  account_id: number;
  name: string;
  remark: string;
  created_at: string;
  monitoring_enabled: boolean;
}

export interface BalanceRow {
  currency: string;
  balance_at: string | null;
  available: string | null;
  cash: string | null;
  voucher: string | null;
  is_available: boolean | null;
  today_consumption: string | null;
}

export interface AccountRow {
  id: number;
  platform: Platform;
  name: string;
  remark: string;
  created_at: string;
  monitoring_enabled: boolean;
  checked_at: string | null;
  status: string;
  error?: string;
  keys: KeyRow[];
  balances: BalanceRow[];
}

export interface CurrencyTotal {
  currency: string;
  available: string;
  today_consumption: string | null;
}

export interface NotificationRow {
  text: string;
  sent_at: string;
  delivered: number;
  total: number;
  platform: Platform;
}

export interface OverviewData {
  platform: Platform;
  accounts: AccountRow[];
  totals: CurrencyTotal[];
  notification: NotificationRow | null;
  threshold: string;
  usd_cny_rate: string;
  interval_seconds: number;
  today: string;
  estimated: true;
  source: "balance_snapshot_estimate";
}

export interface ConsumptionRow {
  date: string;
  platform: Platform;
  account_id: number;
  name: string;
  remark: string;
  currency: string;
  consumption: string | null;
  estimated: true;
}

export interface ConsumptionData {
  platform: Platform;
  source: "balance_snapshot_estimate";
  estimated: true;
  rows: ConsumptionRow[];
}

export type SettingSource = "database" | "config";

export interface MonitorSettings {
  interval_seconds: number;
  low_balance: string;
  concurrency: number;
  usd_cny_rate: string;
  sources: {
    interval: SettingSource;
    low_balance: SettingSource;
    concurrency: SettingSource;
    usd_cny_rate: SettingSource;
  };
}

export interface WebhookSettings {
  source: "override" | "config" | "none";
  has_fallback: boolean;
}
