# Bilibili API OpenAPI 3.0.3 规范集合

本目录包含基于 `docs/**/*.md` 自动解析、并结合实际接口实测校对后生成的 **OpenAPI 3.0.3** 规范文件，便于直接导入 Apifox / Postman / Swagger UI / Redoc，或使用 `oapi-codegen`、`openapi-generator` 等工具生成多语言客户端 SDK。

## 文件结构

- [`openapi.yaml`](openapi.yaml)：完整合并版 OpenAPI 3.0.3 规范（包含全部 36 个模块、616 个唯一路径、627 个已解析接口操作）。
- [`specs/`](specs)：按 `docs/` 一级业务目录拆分的 36 个独立模块 OpenAPI 3.0.3 规范文件（如 `specs/video.yaml`、`specs/user.yaml`、`specs/live.yaml` 等）。
- [`TEST_REPORT.md`](TEST_REPORT.md)：全量接口安全实测统计报告、修复与更新清单。
- [`../tools/openapi/`](../tools/openapi)：纯 Go 编写（零第三方依赖）的 OpenAPI 生成、校验与实测工具源码。

## 扩展字段说明

每个接口 Operation 上附带以下扩展字段（Vendor Extensions）：

- `x-bili-doc`：对应的原始 Markdown 文档路径（如 `docs/video/info.md`）。
- `x-bili-sign`：签名算法要求（`wbi` 或 `app`，无特殊签名则省略）。
- `x-bili-status`：接口实测状态：
  - `verified`：已通过真实 Cookie / WBI 签名实测返回 `code: 0`（或有效非 JSON 响应）。
  - `dry-probed-alive`：写操作/登录态变更等敏感接口，采用无 Cookie / 无 CSRF 的安全空探针确认路由存活。
  - `role-gated`：路由存活，但受限于账号身份/状态（如风纪委员权限、转正答题资格、主播开播记录等）。
  - `template-only`：动态路径模板（如 `/bfs/dm/{data}.bin`、`/correspond/1/{correspondPath}`）。
  - `app-auth-required`：需特定客户端签名、设备标识或 `access_key` 才能正常调用。
  - `deprecated`：已确认下线、废弃或 HTTP 404/410/502 失效的接口（同时标注标准 `deprecated: true`）。

## 本地重新生成、校验与实测（Go 1.25+）

无需安装任何第三方依赖，在 `tools/openapi` 目录下直接运行 Go 命令即可：

```shell
cd tools/openapi

# 1. 运行单元测试与 OpenAPI 结构校验
go test -v ./...

# 2. 重新解析 docs/ 并结合 overrides.json 生成 OpenAPI 规范
go run . generate --docs ../../docs --out ../../openapi --overrides ./overrides.json

# 3. 校验生成的全部 YAML 规范文件
go run . validate --dir ../../openapi

# 4. 使用实际 Cookie 对全量接口执行安全实测（写操作仅发无鉴权探针，不会改动账号状态）
BILI_COOKIE="SESSDATA=xxx; bili_jct=xxx; buvid3=xxx" go run . test --docs ../../docs --out test_results.json
```

> **安全提示**：切勿将包含真实 `SESSDATA`、`bili_jct`、`bili_ticket` 等敏感 Cookie 的测试文件或报告提交到版本库。
