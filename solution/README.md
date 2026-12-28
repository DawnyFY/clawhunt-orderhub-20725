# 参考解说明（`OrderHub Go 微服务联调`）

本目录包含修复全部 6 类联调缺陷后的完整代码（`solution/workspace/`）以及可直接通过 `git apply` 应用到初始 `workspace/` 的补丁文件（`solution/reference.patch`）。

## 修复清单与根因

1. **跨服务字段契约对齐（`internal/order/client.go` & `handler.go`）**
   - 将下游 `POST /v1/reservations` 请求体从旧字段 `sku` / `qty` 修正为契约字段 `sku_id` / `quantity`。
   - 将响应金额字段从 `amount_cents` 修正为 `total_cents`，并忽略客户端传入的任意价格字段。
   - 新增 `NormalizeItems` 合并重复 `sku_id` 行并按 `sku_id` 升序规范化，保证计价、校验与幂等指纹一致。

2. **全链路幂等与并发防超卖（`internal/gateway/handler.go`, `internal/order/store.go`, `internal/inventory/store.go`）**
   - 网关完整透传 `Idempotency-Key`。
   - 订单服务实现 `BeginIdempotent` / `FinishIdempotent`（含 `done` channel 在途合流 + SHA-256 规范化请求指纹）：同 Key 等价并发请求合流返回同一笔订单（仅预占一次）；同 Key 不同请求体返回 `409 IDEMPOTENCY_KEY_CONFLICT`；下游失败会清理在途条目以便重试。
   - 库存服务移除锁外 `time.Sleep` 检查-扣减竞态，在同一把 `sync.Mutex` 内完成聚合重复 SKU 校验、全量检查与原子扣减，杜绝并发超卖。

3. **下游结构化错误与 `X-Request-ID` 透传（`internal/order/client.go`, `internal/gateway/handler.go`）**
   - 订单服务解析库存服务返回的标准 `ErrorBody`，保留 `404 SKU_NOT_FOUND`、`409 INSUFFICIENT_STOCK` 等语义向上透传。
   - 网关启用 `common.EnsureRequestID` 中间件，对全部下游请求透传 `X-Request-ID`，并原样保留下游状态码与结构化错误体。

4. **取消回滚与状态机保护（`internal/order/handler.go`, `internal/inventory/store.go`）**
   - `SHIPPED` 订单返回 `409 ORDER_NOT_CANCELLABLE`，且不触发库存释放。
   - 已是 `CANCELLED` 的订单幂等返回 `200`，不重复释放库存。
   - `CONFIRMED` 订单使用按订单粒度的取消锁，先成功调用 `POST /v1/reservations/{reservation_id}/release`，再更新本地状态为 `CANCELLED`。
   - 库存释放实现幂等（`RELEASED` 直接返回 `200`）并拒绝释放已发货确认单（`CONFIRMED` 返回 `409 ORDER_NOT_CANCELLABLE`）。

5. **超时传播与真实健康探测（`internal/common/http.go`, `internal/order/client.go`, `internal/gateway/client.go`, `internal/gateway/handler.go`）**
   - 所有下游调用使用带 `UPSTREAM_TIMEOUT_MS` 的专用 `http.Client` 与基于 `r.Context()` 的 `context.WithTimeout`。
   - 超时统一映射为 `504 UPSTREAM_TIMEOUT`，连接不可用映射为 `502 UPSTREAM_UNAVAILABLE`。
   - 网关 `GET /health` 并发探测 `order` 与 `inventory`，任一异常返回 `503` 及依赖状态明细。

6. **跨服务订单摘要聚合（`internal/gateway/handler.go`）**
   - 实现 `GET /api/v1/orders/{order_id}/summary`，组合订单快照价格与库存实时可用量、SKU 名称，去重查询 SKU 并透传 `X-Request-ID` 与错误码。

## 应用补丁方式

```bash
cp -r workspace /tmp/orderhub-test
cd /tmp/orderhub-test
git apply /path/to/solution/reference.patch
go test -count=1 ./...
```
