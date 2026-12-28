# 任务说明：OrderHub Go 微服务接口联调修复

## 背景

`workspace/` 是一个由三个 Go 1.23 标准库微服务组成的迷你订单与库存系统（零第三方依赖）：

- **`gateway`（默认 `:18080`）**：对外 REST 网关，负责代理目录/订单接口、健康探测与订单摘要聚合。
- **`order`（默认 `:18081`）**：订单服务，负责订单查询、幂等下单编排与取消回滚。
- **`inventory`（默认 `:18082`）**：库存服务，负责 SKU 目录、库存原子预占与幂等释放。

当前基础只读功能（商品目录、预置订单列表/筛选、预置订单查询）可正常通过既有单元测试，但多服务联调链路存在若干跨服务缺陷。请在不破坏既有功能的前提下，严格按照 [workspace/docs/API_CONTRACT.md](workspace/docs/API_CONTRACT.md) 完成修复。

## 需要保留的既有功能（回归基线）

1. `GET /health` 与 `GET /api/v1/catalog` 正常返回 4 条预置 SKU 数据。
2. `GET /api/v1/orders` 支持 `?status=` 与 `?customer_id=` 查询参数过滤。
3. `GET /api/v1/orders/{order_id}` 查询预置订单详情正常，不存在订单返回 `404`。

## 待修复与完善的 6 项联调需求

1. **跨服务字段契约对齐与价格防篡改**
   - 对齐 `order` → `inventory` `POST /v1/reservations` 请求/响应字段（`sku_id` / `quantity` / `total_cents`）。
   - 忽略客户端传入的任何价格或总价字段（如 `unit_price_cents` / `total_cents`），一律以库存服务权威单价计算。
   - 在单笔订单内对重复 `sku_id` 明细行合并数量后再校验与扣减。

2. **全链路幂等与并发防超卖**
   - `gateway` 完整透传 `Idempotency-Key` 到 `order`。
   - 同一 `Idempotency-Key` + 等价规范化请求体（含合并重复 SKU 后）须返回同一笔订单（推荐 `200` 或 `201`），且仅预占扣减一次库存；并发到达的同 Key 请求须合流/串行化。
   - 同一 `Idempotency-Key` + 不同请求体须返回 `409 IDEMPOTENCY_KEY_CONFLICT`。
   - 修复 `inventory` 并发预占竞态，保证并发抢购时绝对不超卖、不出现负库存。

3. **下游错误码与 `X-Request-ID` 透传**
   - 保留下游结构化错误响应体 `{"code","message","request_id"}` 与 HTTP 状态码（如 `404 SKU_NOT_FOUND`、`409 INSUFFICIENT_STOCK`、`400 INVALID_REQUEST`），禁止吞掉为 `500` 或泛化文案。
   - 所有服务接收/生成、向下透传并在成功与错误响应头中回传 `X-Request-ID`。

4. **订单取消回滚与状态机保护**
   - 不存在订单返回 `404 ORDER_NOT_FOUND`。
   - `SHIPPED` 订单禁止取消，返回 `409 ORDER_NOT_CANCELLABLE` 且不得调用库存释放。
   - `CONFIRMED` 订单取消须先成功调用 `inventory` `POST /v1/reservations/{reservation_id}/release`，再更新订单为 `CANCELLED`。
   - 重复取消订单与重复调用释放接口均须幂等返回 `200`，不得重复加回库存。
   - 库存服务拒绝释放 `CONFIRMED` 状态的预占单（`409 ORDER_NOT_CANCELLABLE`）。

5. **超时传播与真实健康探测**
   - 所有跨服务 HTTP 调用须继承请求 `Context` 并受 `UPSTREAM_TIMEOUT_MS` 控制，禁止使用无超时的 `http.DefaultClient` 与 `context.Background()`。
   - 下游超时返回 `504 UPSTREAM_TIMEOUT`；下游连接不可用返回 `502 UPSTREAM_UNAVAILABLE`。
   - `gateway` `GET /health` 须主动探测 `order` 与 `inventory`，任一不可用时返回 `503` 及依赖状态明细。

6. **跨服务订单摘要聚合**
   - 实现 `GET /api/v1/orders/{order_id}/summary`，组合订单快照信息与库存服务实时 SKU 名称及当前可用库存（`sku_name`、`line_total_cents`、`current_available_qty`），返回 `request_id`；不存在返回 `404 ORDER_NOT_FOUND`。

## 约束与验证

- 禁止引入外部付费 API、数据库中间件或真实凭证，保持 `go test -count=1 ./...` 离线可运行。
- 使用 `python verifier/verify.py --target workspace` 执行端到端黑盒验收，目标为 `13/13 PASS`。
- 允许任何满足外部 HTTP 契约与并发/容错不变量的正确实现，不限制内部数据结构或锁选型。
