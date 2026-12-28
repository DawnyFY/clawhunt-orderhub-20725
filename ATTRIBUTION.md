# 来源与授权合规说明

## 1. 原创性与脱敏声明

- 本交付包中的全部 Go 源代码、HTTP API 契约文档、任务说明、示例种子数据（`SKU-*`、`ord-1001..1003`、`cust-alice`、`cust-bob` 等）、参考解补丁与 Python verifier 脚本均为 **2026-12-26 原创编写** 的教学/评测示例。
- **不含**任何真实生产数据、个人隐私信息（PII）、有效 API Key/Token/凭证、或未经授权的第三方代码与素材。
- 所有内部模块命名（`github.com/clawhunt-bench/orderhub-go`）均为合成示例标识。

## 2. 第三方依赖与许可证清单

| 组件 | 用途 | 许可证 | 说明 |
| :--- | :--- | :--- | :--- |
| Go Standard Library (`go 1.23`) | 三微服务业务代码与单元测试 | BSD-3-Clause | 零第三方 Go module（`go.mod` 无外部 `require`） |
| Python 3 Standard Library | `verifier/verify.py` 与 `test_anti_cheat.py` | PSF License | 零第三方 pip 依赖 |
| Docker Base Images (`golang:1.23-alpine`, `alpine:3.20`) | 仅在可选容器化构建 `Dockerfile` 中引用 | Go: BSD-3-Clause / Alpine: MIT 等开源组件 | 未打包二进制镜像进仓库 |

## 3. 授权范围

本交付包全部原创内容采用根目录 [LICENSE](LICENSE)（MIT License + 显式 AI 训练与评测授权条款）发布：
- 来源清晰可追溯；
- 授权覆盖 **AI 模型训练、评测、基准测试与改写加工**。
