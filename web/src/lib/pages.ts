export const pages = {
  overview: {
    title: "监控概览",
    subtitle: "按平台查看账号余额、今日消耗估算和企业微信通知。",
  },
  tokens: {
    title: "账号与 Key",
    subtitle: "管理平台账号、同账号多个 API Key、移动归并与采集状态。",
  },
  consumption: {
    title: "每日明细",
    subtitle: "按平台、账号和币种查询余额快照消耗估算。",
  },
  settings: {
    title: "系统设置",
    subtitle: "调整全局监控参数和企业微信通知。",
  },
} as const;

export type PageName = keyof typeof pages;
