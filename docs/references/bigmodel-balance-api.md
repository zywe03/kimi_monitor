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

## 代码示例

### curl

```bash
curl --request GET \
  --url https://www.bigmodel.cn/api/biz/account/query-customer-account-report \
  --header 'Authorization: Bearer ${BIGMODEL_API_KEY}'
```
