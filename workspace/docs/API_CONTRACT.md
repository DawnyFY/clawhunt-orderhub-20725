# OrderHub HTTP API 契约

本文档定义 `gateway`、`order`、`inventory` 三个 Go 微服务之间的正式 HTTP/JSON 契约与错误码规范。

## 1. 通用约定

- **编码与格式**：UTF-8 JSON，`Content-Type: application/json`。
- **金额单位**：统一使用整数美分（`*_cents`），币种默认 `"USD"`。
- **链路追踪头**：所有服务接收并回传 `X-Request-ID`。若客户端未携带，入口服务应生成新 ID；所有下游调用必须透传该 Header，所有成功与错误响应均须携带该 Header。
- **标准错误响应体**：

```json
{
  "code": "INSUFFICIENT_STOCK",
  "message": "insufficient stock for SKU-MN-003",
  "request_id": "req-abc123"
}
```

| HTTP 状态码 | `code` | 含义 |
| :--- | :--- | :--- |
| `400` | `INVALID_REQUEST` | JSON 格式非法、必填字段缺失、数量 `<= 0` 或 `items` 为空 |
| `404` | `SKU_NOT_FOUND` | SKU 不存在 |
| `404` | `ORDER_NOT_FOUND` | 订单不存在 |
| `404` | `RESERVATION_NOT_FOUND` | 预占记录不存在 |
| `409` | `INSUFFICIENT_STOCK` | 库存不足 |
| `409` | `IDEMPOTENCY_KEY_CONFLICT` | 同一 `Idempotency-Key` 对应不同请求体 |
| `409` | `ORDER_NOT_CANCELLABLE` | 当前订单状态不允许取消（如 `SHIPPED`） |
| `502` | `UPSTREAM_UNAVAILABLE` | 下游服务不可达或返回无法解析的异常 |
| `503` | `SERVICE_UNAVAILABLE` | 网关健康检查发现至少一个下游不可用 |
| `504` | `UPSTREAM_TIMEOUT` | 下游服务在 `UPSTREAM_TIMEOUT_MS` 内未响应 |
| `500` | `INTERNAL_ERROR` | 未预期的内部错误 |

## 2. 环境变量

| 服务 | 变量 | 默认值 | 说明 |
| :--- | :--- | :--- | :--- |
| `inventory` | `PORT` | `18082` | 监听端口 |
| `inventory` | `SEED_FILE` | `data/inventory_seed.json` | 初始 SKU 与预占记录文件 |
| `order` | `PORT` | `18081` | 监听端口 |
| `order` | `SEED_FILE` | `data/orders_seed.json` | 初始订单文件 |
| `order` | `INVENTORY_BASE_URL` | `http://127.0.0.1:18082` | 库存服务地址 |
| `order` | `UPSTREAM_TIMEOUT_MS` | `1500` | 调用库存服务超时（毫秒） |
| `gateway` | `PORT` | `18080` | 监听端口 |
| `gateway` | `ORDER_BASE_URL` | `http://127.0.0.1:18081` | 订单服务地址 |
| `gateway` | `INVENTORY_BASE_URL` | `http://127.0.0.1:18082` | 库存服务地址 |
| `gateway` | `UPSTREAM_TIMEOUT_MS` | `1500` | 调用下游服务超时（毫秒） |

## 3. Inventory Service (`:18082`)

### `GET /health`
- 返回 `200 {"status":"ok","service":"inventory"}`。

### `GET /v1/skus`
- 返回 `200 {"skus":[...]}`，按 `sku_id` 升序排列。

### `GET /v1/skus/{sku_id}`
- 成功：`200` 返回 SKU 对象（`sku_id`, `name`, `unit_price_cents`, `available_qty`, `reserved_qty`）。
- 不存在：`404 SKU_NOT_FOUND`。

### `POST /v1/reservations`
- 请求体：
```json
{
  "order_id": "ord-...",
  "items": [
    { "sku_id": "SKU-KB-001", "quantity": 2 }
  ]
}
```
- 行为：
  - 对重复 `sku_id` 按合并后的总数量校验与扣减。
  - 全部 SKU 校验通过后在同一个原子操作内扣减 `available_qty`、增加 `reserved_qty` 并写入预占记录；任一失败则整单不扣减。
  - 单价以库存服务权威 `unit_price_cents` 计算 `total_cents`。
- 成功：`201`
```json
{
  "reservation_id": "res-...",
  "order_id": "ord-...",
  "status": "RESERVED",
  "items": [
    { "sku_id": "SKU-KB-001", "quantity": 2, "unit_price_cents": 8900 }
  ],
  "total_cents": 17800,
  "created_at": "2026-12-26T00:00:00Z"
}
```
- 错误：`400 INVALID_REQUEST` / `404 SKU_NOT_FOUND` / `409 INSUFFICIENT_STOCK`。

### `POST /v1/reservations/{reservation_id}/release`
- 行为：
  - `RESERVED` → 转为 `RELEASED`，恢复 `available_qty`、扣减 `reserved_qty`，返回 `200`。
  - 已为 `RELEASED` → **幂等**返回 `200` 且不再重复加回库存。
  - `CONFIRMED` → 返回 `409 ORDER_NOT_CANCELLABLE`。
  - 不存在 → 返回 `404 RESERVATION_NOT_FOUND`。

## 4. Order Service (`:18081`)

### `GET /health`
- 返回 `200 {"status":"ok","service":"order"}`。

### `GET /v1/orders`
- 支持可选查询参数 `?status=&customer_id=`，返回 `200 {"orders":[...]}`。

### `GET /v1/orders/{order_id}`
- 成功：`200` 返回订单对象；不存在：`404 ORDER_NOT_FOUND`。

### `POST /v1/orders`
- 可选 Header：`Idempotency-Key`、`X-Request-ID`。
- 请求体：
```json
{
  "customer_id": "cust-alice",
  "items": [
    { "sku_id": "SKU-KB-001", "quantity": 1 },
    { "sku_id": "SKU-KB-001", "quantity": 2 }
  ]
}
```
- 规则：
  - 忽略客户端可能传入的任何价格字段（如 `unit_price_cents`、`total_cents`），总价必须以库存服务返回为准。
  - 合并重复 `sku_id` 行后再请求库存预占。
  - 若携带 `Idempotency-Key`：
    - 同 Key + 等价规范化请求体（含合并重复 SKU 后）返回同一笔订单（重复请求返回 `200` 或 `201`，且 `order_id`、`reservation_id` 相同、库存仅扣减一次）。
    - 同 Key + 不同请求体（客户或规范化商品明细不同）返回 `409 IDEMPOTENCY_KEY_CONFLICT`。
    - 并发到达的同 Key 相同请求必须串行/合流，不得产生重复订单或重复预占。
    - 仅成功创建的订单固化幂等结果（或失败后允许重试/返回正确错误）。
  - 下游库存 `404` / `409` / `504` / `502` 必须保留结构化错误码语义并向上透传。
- 成功：`201`（首次创建）；幂等重放推荐 `200`。

### `POST /v1/orders/{order_id}/cancel`
- 规则：
  - 不存在：`404 ORDER_NOT_FOUND`。
  - `SHIPPED`：`409 ORDER_NOT_CANCELLABLE`（不调用库存释放）。
  - 已是 `CANCELLED`：幂等返回 `200` 当前订单对象，不得重复加回库存。
  - `CONFIRMED`：必须先成功调用库存 `POST /v1/reservations/{reservation_id}/release`，再更新订单状态为 `CANCELLED` 并返回 `200`。若库存释放超时/失败，不得静默改写订单为 `CANCELLED`。

## 5. Gateway Service (`:18080`)

### `GET /health`
- 主动探测 `order` 与 `inventory` 的 `/health`（受 `UPSTREAM_TIMEOUT_MS` 控制）。
- 两个均健康：`200 {"status":"ok","service":"gateway","dependencies":{"order":"ok","inventory":"ok"}}`。
- 任一不可用：`503 {"status":"degraded","service":"gateway","dependencies":{...}}`。

### `GET /api/v1/catalog`
- 代理 `inventory` `GET /v1/skus`，透传 `X-Request-ID`。

### `GET /api/v1/orders`
- 代理 `order` `GET /v1/orders` 并保留查询参数（`status`、`customer_id`），透传 `X-Request-ID`。

### `GET /api/v1/orders/{order_id}`
- 代理 `order` `GET /v1/orders/{order_id}`，透传错误码与 `X-Request-ID`。

### `POST /api/v1/orders`
- 代理 `order` `POST /v1/orders`，**必须**透传 `Idempotency-Key`、`X-Request-ID`、下游状态码、结构化错误体。

### `POST /api/v1/orders/{order_id}/cancel`
- 代理 `order` `POST /v1/orders/{order_id}/cancel`，透传状态码、结构化错误体与 `X-Request-ID`。

### `GET /api/v1/orders/{order_id}/summary`
- 跨服务聚合接口：先查 `order` 获取订单，再并发或顺序查 `inventory` 获取各明细 SKU 的实时信息，合并返回 `200`：
```json
{
  "order_id": "ord-1002",
  "customer_id": "cust-bob",
  "status": "CONFIRMED",
  "reservation_id": "res-1002",
  "currency": "USD",
  "total_cents": 13400,
  "items": [
    {
      "sku_id": "SKU-KB-001",
      "sku_name": "Mechanical Keyboard TKL",
      "quantity": 1,
      "unit_price_cents": 8900,
      "line_total_cents": 8900,
      "current_available_qty": 20
    }
  ],
  "request_id": "req-..."
}
```
- 若订单不存在返回 `404 ORDER_NOT_FOUND`；若下游超时返回 `504 UPSTREAM_TIMEOUT`；若下游不可用返回 `502 UPSTREAM_UNAVAILABLE`。
