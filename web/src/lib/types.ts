export interface TokenRow {
  id: number;
  name: string;
  remark: string;
  created_at: string;
  monitoring_enabled: boolean;
  checked_at: string | null;
  balance_at: string | null;
  available: string | null;
  cash: string | null;
  voucher: string | null;
  today_consumption: string | null;
  status: string;
  error?: string;
}

export interface NotificationRow {
  text: string;
  sent_at: string;
  delivered: number;
  total: number;
}

export interface OverviewData {
  tokens: TokenRow[];
  notification: NotificationRow | null;
  threshold: string;
  interval_seconds: number;
  today: string;
}

export interface ConsumptionRow {
  date: string;
  name: string;
  remark: string;
  consumption: string | null;
}

export interface ConsumptionData {
  rows: ConsumptionRow[];
}

export interface WebhookSettings {
  source: "override" | "config" | "none";
  has_fallback: boolean;
}
