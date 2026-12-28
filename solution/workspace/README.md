# OrderHub Go Microservices Workspace

OrderHub 是一个使用纯 Go 1.23 标准库构建的三服务电商订单与库存联调工程（零第三方依赖）：

- `cmd/inventory`（默认 `:18082`）：SKU 目录、库存预占与释放
- `cmd/order`（默认 `:18081`）：订单查询、下单编排、幂等控制与取消回滚
- `cmd/gateway`（默认 `:18080`）：对外 API 网关、健康探测与订单聚合视图

详细接口与错误码契约请见 [docs/API_CONTRACT.md](docs/API_CONTRACT.md)。

## 运行现有测试

```bash
go test -count=1 ./...
```

## 本地启动

```bash
bash scripts/run_local.sh
```

或使用 Docker Compose：

```bash
docker compose up --build
```
