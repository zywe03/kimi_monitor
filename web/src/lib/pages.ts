export const pages = {
  overview: {
    title: "监控概览",
    subtitle: "查看最近一次余额采集、今日消耗和企业微信通知。",
  },
  tokens: {
    title: "令牌管理",
    subtitle: "管理参与余额采集的 API Key、备注与额度查询状态。",
  },
  consumption: {
    title: "每日消耗",
    subtitle: "按北京时间查询每个令牌的每日消耗。",
  },
  settings: {
    title: "通知设置",
    subtitle: "配置余额监控报告的企业微信接收地址。",
  },
} as const;

export type PageName = keyof typeof pages;
