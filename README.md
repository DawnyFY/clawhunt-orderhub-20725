# OrderHub Go 微服务接口联调评测题（ClawHunt `#20725`）

本交付包对应 ClawHunt 任务 [`#20725` — B5 接口联调·Go 微服务·中等·#11712](https://clawhunt.store/p/20725)，包含完整 5 件套：

| 文件 / 目录 | 说明 |
| :--- | :--- |
| [PROBLEM.md](PROBLEM.md) | 任务说明与 6 项联调需求（含回归基线与约束） |
| [workspace/](workspace/) | 初始待修复 Go 1.23 三服务工程（含 API 契约、脱敏种子数据、Dockerfile / Docker Compose、既有通过的单测） |
| [solution/](solution/) | 参考解完整工程（`solution/workspace/`）、可 `git apply` 的补丁（`solution/reference.patch`）与根因说明 |
| [verifier/](verifier/) | 独立纯 Python 3 标准库黑盒 verifier（`verify.py`）与反作弊元测试（`test_anti_cheat.py`） |
| [LICENSE](LICENSE) / [ATTRIBUTION.md](ATTRIBUTION.md) | MIT 许可证（明确覆盖 AI 训练、评测及改写加工）与来源合规声明 |

## 快速验证

### 1. 运行初始工程基线单元测试
```bash
cd workspace
go test -count=1 ./...
```

### 2. 运行参考解单元测试
```bash
cd solution/workspace
go test -count=1 ./...
```

### 3. 运行独立黑盒 Verifier
```bash
# 初始工程：T01-T03 通过（回归基线），T04-T12 失败
python verifier/verify.py --target workspace

# 参考解：13/13 全部通过
python verifier/verify.py --target solution/workspace
```

### 4. 运行反作弊元测试（一键验证初始/参考解/补丁/3组变异）
```bash
python verifier/test_anti_cheat.py
```

### 5. 容器化启动（可选）
```bash
cd workspace   # 或 cd solution/workspace
docker compose up --build
```
