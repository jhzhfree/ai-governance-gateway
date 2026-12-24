# 统一代理与在线授权

安全服务提供一个受 mTLS 和 Agent IAM 双重约束的文本代理。原模型入口 /v1/chat/completions 继续使用项目密钥和原有预算流程。新代理可以把 LLM 路由指向该入口，使用受限的项目密钥。直接指向其他供应商时不会自动获得原网关的项目计费、重试与预算保护。

## 参考与取舍

阅读了 LiteLLM 公开代码快照 [97f27aa](https://github.com/BerriAI/litellm/tree/97f27aa36d8fb01a9dceb9b9b67e302fd2c1342d/litellm/proxy)，重点参考 auth/auth_checks.py 的模型访问控制、guardrails/guardrail_hooks/mcp_end_user_permission 的工具权限、agent_endpoints/auth/agent_permission_handler.py 的 Agent 访问规则及 agent_endpoints/a2a_routing.py 的服务端路由。此处用 Go 实现受控别名、凭证隔离与调用前校验，不依赖 LiteLLM 进程或源码。

| 路由 | 上游协议 | 本版边界 |
|---|---|---|
| llm | OpenAI Chat Completions | 单条用户文本、非流式、最多 512 个输出 token |
| api | 固定 HTTPS POST | 字符串枚举参数与单一 output 字段，必须登记并复核防护范围 |
| mcp | JSON-RPC tools/call | 适用于已处理会话的工具适配器，字符串枚举参数，仅接收 JSON 文本结果 |
| mcp + eac | [EAC REST 适配](business-integration.md) | 固定工作负载、审批写入与按原执行号查单 |
| agent | A2A message/send | 最多三个预设目标，逐次检查 Message 文本，强制审批 |

不处理 MCP 初始化、长连接、Agent 异步任务、文件或多模态结果。工具适配器必须在服务端限定实际资源并核验业务权限。不要把带高权限的通用工具端点直接暴露给代理。

AKB 正文使用独立的 [受控知识片段检索](governed-passages.md) 路由。该路由沿用 MCP 工具作用域，输入为 text 关键词，向 AKB 发送 REST 查询，并在交付前比对两次检索结果。

## 接入步骤

启用代理前必须执行迁移至 006。Agent 路由需设置 caller_agent_id 并使用 DPoP。停用、审批失效及升级步骤见[路由管控](route-controls.md)。

1. 在 Agent IAM 执行 Flyway 迁移至 V7，参照[接入手册](https://github.com/jhzhfree/agent-iam/blob/feat/agent-guardrails-v1/docs/zh-CN/gateway-access.md)配置应用、代理范围和凭证。应用资源、registry 的 audience、DPoP 的 htu 均须匹配对外 POST /api/v1/security/proxy 的完整 URL。
2. 配置 AIGW_DATABASE_URL 并执行 `go run ./cmd/guardrails migrate`。002 增加执行号唯一约束。按[基础部署](guardrails.md)提供 SEC_CERT、SEC_KEY、SEC_CLIENT_CA 及 SEC_LISTEN。显式设置 SEC_REGISTRY 为[路由文件](../deploy/security/registry.example.json)的路径，SEC_POLICY 为[证书授权映射](../deploy/security/proxy-policy.example.json)的路径。未设置 SEC_REGISTRY 时不开启此功能。当前每个实例只有一个 IAM 应用，按租户隔离部署。
3. 替换示例中的测试 UUID、域名、URI SAN、端点和资源。工具标识为 proxy:类型:别名，资源、版本、操作需同时匹配。LLM 与 Agent 不接收工具参数。MCP 仅接收列出的必填枚举。将应用校验密钥注入 SEC_IAM_SECRET，为每个后端独立设置 SEC_UPSTREAM_ 开头的凭证变量。示例共用的测试凭证仅供回环模拟。正式部署启用 HTTPS、独立上游凭证与出口限制。客户端不能指定上游、认证头、价格或模型。
4. 运行 `go run ./cmd/guardrails`。已有 Compose 演示默认没有挂载注册表；若使用 OPA 需另行允许对应的 proxy 工具并同步版本。示例 OPA 仅允许原有两个工具。容器中的回环地址只指向本网络命名空间。
5. 取得证书后 GET /api/v1/security/proxy/routes 返回候选列表，最终权限在调用时决定。POST 需 Content-Type 为 application/json，X-Security-Request 值为 1，另带 Authorization。API Key 使用 Bearer，DPoP 使用 DPoP 方案与每次请求新生成的 DPoP 证明。不得把 IAM 令牌放在 JSON 中。

以下为三个独立请求体，执行号每次业务操作应唯一。

```json
{"execution_mode":"autonomous","tool_id":"chat","execution_id":"job-001","text":"总结本周进度"}
```
```json
{"execution_mode":"autonomous","tool_id":"search","execution_id":"job-002","arguments":{"topic":"docs"}}
```
```json
{"execution_mode":"autonomous","tool_id":"research","execution_id":"job-003","text":"整理公开资料"}
```

只有 ALLOW 且有 output 时才交付文本。APPROVAL 时由另一主体复核，随后在原请求中加入 approval_id 再次提交。审批绑定调用内容、证书映射、IAM 凭证 ID、绑定版本和路由策略版本。修改文本或参数、换凭证或改策略均需重新申请。每次提交均在线校验，无正向授权缓存。IAM 异常拒绝请求，审计提交失败不发送上游。

执行号在租户和主体内唯一。上游调用前先提交审计及执行占位。409、502、503 或网络中断后先核查执行记录与实际业务结果，禁止自动换号重试。BLOCK 也可能代表上游已执行但结果不安全。sec_dispatch 需要按业务防重放保留期制定清理计划。一次提交保护不等于跨系统事务。

## 测试

使用独立 PostgreSQL 测试库设置 TEST_DATABASE_URL，执行 `go test -race ./internal/security ./sdk/guardrails`。在仓库根目录执行 `AIGW_GO_TEST_TIMEOUT=420s bash scripts/verify.sh` 运行完整后端验证。联调使用 Go、Java 控制面、Redis、PostgreSQL、真实 mTLS 与模拟上游，覆盖三类请求、凭证隔离、审批后撤权、输出拦截、强制 DPoP 拒绝普通 API Key 和绑定到期。真实 Keycloak 发证及厂商互操作仍需单独验收。

## 固定多跳委派

[接入和异常处置](agent-chains.md)配套提供[路由注册表](../deploy/security/chain-registry.example.json)和[证书授权映射](../deploy/security/chain-proxy-policy.example.json)。生产环境为每个目标配置专用最小权限凭证。


## 应用权限组

Agent IAM V3 支持[应用权限组和离岗验收](https://github.com/jhzhfree/agent-iam/blob/feat/agent-guardrails-v1/docs/zh-CN/application-groups.md)。升级时先让全部网关识别可选 assignment_version，再升级全部 IAM 服务，最后分组。分组授权由 IAM 在线验证，网关将分配版本纳入审批摘要。组变更不会替代绑定代次，不改变原有回执所有权。查单仍需当前授权，恢复权限不能复用旧审批。
