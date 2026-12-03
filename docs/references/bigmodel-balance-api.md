# 查询余额

## 接口

```http
GET /api/biz/account/query-customer-account-report
```

### 服务地址

- https://www.bigmodel.cn

## 身份验证

**Bearer Token**

`Authorization: Bearer <API_KEY>`

## 响应

### 200

#### application/json

```json
{
  "code": 200,
  "msg": "操作成功",
  "data": {
    "balance": 29.938992400,
    "rechargeAmount": 31.000000,
    "giveAmount": 0.000000,
    "totalSpendAmount": 1.061007600,
    "todaySpendAmount": null,
    "availableBalance": 29.938992400,
    "frozenBalance": 0E-9,
    "creditBalance": null,
    "availableCreditBalance": null,
    "creditStatus": "NOT_OPEN",
    "modelSpendAmountList": null,
    "isKA": false
  },
  "success": true
}
```

### 结构说明

```text
{"code":200,"msg":"操作成功","data":{"balance":0E-9,"rechargeAmount":0.000000,"giveAmount":0.000000,"totalSpendAmount":0E-9,"todaySpendAmount":null,"availableBalance":0E-9,"frozenBalance":0E-9,"creditBalance":null,"availableCreditBalance":null,"creditStatus":"NOT_OPEN","modelSpendAmountList":null,"isKA":false},"success":true}

▍外层
code：200，业务状态码，200 表示成功
msg：操作成功，状态描述
success：true，请求是否成功，和余额是否为 0 无关

▍金额字段
balance：账户总余额
availableBalance：可用余额，实际能花的钱
frozenBalance：冻结余额，如预扣费、未结算订单占用
rechargeAmount：累计充值
giveAmount：累计赠送（赠金、活动奖励）
totalSpendAmount：累计消费
todaySpendAmount：今日消费，null 表示无数据
modelSpendAmountList：按模型拆分的消费明细，null 表示无数据

▍信用和账户类型
creditStatus：NOT_OPEN，未开通信用额度（先用后付）
creditBalance：信用额度总额，未开通所以为 null
availableCreditBalance：剩余信用额度，同样为 null
isKA：false，不是 KA 大客户，普通用户都是 false
```

## 代码示例

### curl

```bash
curl --request GET \
  --url https://www.bigmodel.cn/api/biz/account/query-customer-account-report \
  --header 'Authorization: Bearer ${BIGMODEL_API_KEY}'
```
