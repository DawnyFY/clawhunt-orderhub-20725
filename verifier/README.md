# 独立黑盒 Verifier 说明

`verifier/verify.py` 仅依赖 Python 3 标准库，通过纯黑盒 HTTP 调用验证目标工程是否完整满足 [API_CONTRACT.md](../workspace/docs/API_CONTRACT.md) 与 [PROBLEM.md](../PROBLEM.md)。

## 运行方式

```bash
python verifier/verify.py --target workspace
python verifier/verify.py --target solution/workspace --json-out report.json
```

运行反作弊元测试（同时验证初始工程、参考解、补丁应用与 3 组合成缺陷变异）：

```bash
python verifier/test_anti_cheat.py
```

## 用例清单（`T01`–`T13`）

| 编号 | 类别 | 验证内容 |
| :--- | :--- | :--- |
| `T01_health_and_catalog` | 回归 | 网关健康探测与 SKU 目录完整 |
| `T02_seeded_orders_list_and_filter` | 回归 | 预置订单列表、`customer_id` / `status` 查询过滤 |
| `T03_seeded_order_detail_and_404` | 回归 | 预置订单详情查询与不存在返回 `404` |
| `T04_create_order_e2e_and_stock_deduction` | 功能 | 端到端下单、重复 SKU 合并、忽略篡改价格、库存扣减、`X-Request-ID` 回显 |
| `T05_error_mapping_and_request_id` | 契约 | `404 SKU_NOT_FOUND`、`409 INSUFFICIENT_STOCK`（含重复行超量）、`400 INVALID_REQUEST` 及链路 ID 透传 |
| `T06_idempotent_retry_sequential_and_conflict` | 幂等 | 同 Key 等价重放复用同一订单且不重复扣库存；同 Key 不同请求体返回 `409 IDEMPOTENCY_KEY_CONFLICT` |
| `T07_concurrent_idempotent_burst` | 并发 | 12 并发同 Key 请求仅生成 1 笔订单与 1 次扣减 |
| `T08_concurrent_oversell_protection` | 并发 | 16 并发抢购 5 件显示器：精确 5 成功、11 返回 `409 INSUFFICIENT_STOCK`、最终可用 0 |
| `T09_cancel_order_releases_stock_and_is_idempotent` | 回滚 | 取消订单恢复库存、重复取消及重复调用释放接口均不二次加回库存 |
| `T10_cancel_shipped_order_rejected` | 状态机 | 取消 `SHIPPED` 订单（`ord-1001`）返回 `409 ORDER_NOT_CANCELLABLE` 且状态不变 |
| `T11_order_summary_aggregation` | 聚合 | `/api/v1/orders/{id}/summary` 合并订单快照与库存实时数据，不存在返回 `404 ORDER_NOT_FOUND` |
| `T12_upstream_timeout_and_degraded_health` | 容错 | 注入慢下游（sleep `2.5s`）在 `UPSTREAM_TIMEOUT_MS=350` 下于 `<1.5s` 内返回 `504 UPSTREAM_TIMEOUT`；下游宕机时 `/health` 返回 `503` |
| `T13_normal_latency_check` | 性能 | 20 次正常读/聚合请求 P95 `< 200ms` |

## 多解兼容与防作弊设计

- **黑盒行为驱动**：不检查任何源码字符串、函数名或锁实现方式。无论是 `sync.Mutex`、`sync.RWMutex`、channel actor 还是本地事务实现，只要外部 HTTP 契约、并发不变量与错误语义正确均可通过。
- **动态端口与临时数据**：每次运行将目标代码编译到临时目录并使用随机空闲端口及临时 seed 副本，不污染目标目录，防止通过硬编码或预置结果绕过。
- **元测试担保**：`test_anti_cheat.py` 自动验证初始工程必挂 `T04–T12`、参考解与补丁工程 `13/13` 通过、且跳过库存释放 / 跳过幂等冲突检查 / 跳过超时映射的 3 组伪实现均被精准拦截。
