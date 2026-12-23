# AI 安全护栏与 Agent 行为治理

开发版基于 Go 1.27.3、PostgreSQL 17 和可选的 OPA。安全服务与现有网关可以独立部署。共享同一数据库和租户命名时，审批员可以在安全控制台看到模型检测记录。原有网关默认关闭这项新功能。

## 本机演示

从仓库根目录运行。需要 Linux、Docker Compose v2、Go、Python 3 和 OpenSSL。请使用隔离测试机。端口 8443 仅绑定回环地址。演示数据库的随机口令要在同一卷的生命周期内保持一致。以下命令只用于第一次启动。

```bash
set -eu
work="$(mktemp -d)"
export SEC_TLS_DIR="$work/tls"
export SEC_DB_PASSWORD="$(openssl rand -hex 24)"
export COMPOSE_FILE="$PWD/deploy/security/compose.yaml"
export COMPOSE_PROJECT_NAME=guardrailsdemo
deploy/security/dev-certs.sh "$SEC_TLS_DIR"
mkdir "$work/image"
CGO_ENABLED=0 go build -trimpath -o "$work/image/guardrails" ./cmd/guardrails
docker build -f deploy/security/Dockerfile -t local/guardrails:dev "$work/image"
docker compose up -d
docker compose ps -a
python deploy/security/smoke.py "$SEC_TLS_DIR"
```

预期数据库健康、migrate 退出码为 0、opa 与 guardrails 运行中。冒烟测试用分析员和审批员两个证书完成检测、审批和一次性兑换。测试只调用安全决策服务，不修改真实工单。停止使用 `docker compose down`，数据库卷保留。再次启动需保留相同环境变量。演示证书仅一天有效，过期后创建新目录并重新部署证书。

控制台位于安全服务的根路径。使用仅信任测试 CA 的独立浏览器配置，导入 analyst 或 reviewer 客户端证书，访问 127.0.0.1 的 HTTPS 8443 端口。审批员可查看本租户最近 100 条事件，展开工具、资源、参数摘要与状态后决定是否批准。输入检测会写入风险事件，事件中不保存原文或工具参数值。审批摘要包含受控资源标识，应限制审批员权限。

## 模型网关

1. 指定原网关的 AIGW_DATABASE_URL，先按原流程执行 `go run ./cmd/migrate up`。另执行 `go run ./cmd/guardrails migrate` 初始化独立安全表。迁移由显式命令运行，服务启动只检查表。上线前备份数据库。
2. 对启用正式 provider 路由的网关设置 `AIGW_GUARDRAILS=1` 后重启。输入在项目鉴权之后、预算预留与对外发送之前检测。保留现有供应商路由、计费、关键字和内容审计。启用时旧 mock-only 路径返回 503。模型审计以组织为租户、项目为主体。请核对组织与证书租户映射。
3. 非流式响应在供应商用量结算后检测。严格 SSE 模式缓存最多 4 MiB 规范化帧，在收到结束标记、结算及全量输出检测通过后再按序释放。首字延迟会增加。被拦截的上游消耗仍需计费。安全库写入失败时停止放行。原有独立内容审计若已启用，仍按其自身的加密留存策略执行。
4. 回退时关闭开关并重启原网关，停止独立服务，保留审批和审计数据。回退会停用新增拦截，应先确认替代防护。

## 决策与执行边界

[OpenAPI 3.1](../api/openapi/security.json) 定义 /api/v1/security 下的接口。TLS 1.3 双向认证要求客户端证书恰有一个 URI SAN。服务端从 SEC_POLICY 文件解析该 URI 对应的租户、应用、主体、Agent、审批角色与授权清单。使用专属签发机构并确保同一自然人不能同时控制申请与复核身份。请求体不接受自报身份。POST 使用 application/json、X-Security-Request 头值 1 和不超过 64 KiB 的 JSON。HTTP 200 仍需检查 decision。

| 入口 | 使用方式 |
|---|---|
| detect/input、detect/output、rag/check、mcp/check-result | 提交 text，检查常见提示注入、凭证、手机号和身份证特征。RAG 先由知识库执行原有 ACL，逐段检测只会收窄可用范围 |
| agent/authorize-action、mcp/authorize、approvals | 提交 tool_id、tool_version、resource、action、execution_id、arguments。只支持字符串枚举参数、精确资源匹配。未知工具、越权、额外参数及生产删除直接拦截 |
| approvals/{id} | GET 查询。POST 子路径 approve、reject 或 cancel，正文为 {}。同租户不同主体复核，申请人可撤销 |
| execution-grants/redeem | 重发完整调用并附 approval_id。重新执行本地及 OPA 策略。审批与身份、执行号、参数摘要、策略版本绑定。10 分钟待审，批准后最多 60 秒，数据库条件更新和审计同一事务 |
| policies、audit/events | GET 当前身份权限和策略版本，或审批员查询近期事件 |

在真正持有业务凭证的执行服务接入 [Go SDK](../sdk/guardrails/client.go)。通过 New 注入可信 CA、客户端证书及安全服务源地址。Execute 使用冻结的参数副本调用授权服务，只有 ALLOW 才调用业务回调。ErrPending 时保存原调用和返回的 Approval，批准后用相同执行号及参数再次调用并设置 Approval。不可绕过服务直接调用工具。回调必须再次检查业务权限、目标状态和资源绑定，并以执行号进行业务幂等控制。ErrUnknown 或 ErrWithheld 后先查业务执行状态，禁止自动重放。该 SDK 只处理文本结果，没有替代完整 MCP 协议实现。只读直接放行不提供一次性兑换。

策略由 [身份映射](../deploy/security/policy.json) 和 [Rego 示例](../deploy/security/guard.rego) 管理。SEC_OPA_URL 和 SEC_OPA_REVISION 成对配置。OPA 只可追加拒绝，错误、超时、版本不符返回 503。策略变更必须更新对应版本并同步重启实例，排空旧实例，禁止不同策略版本并行提供审批。评分基于操作、敏感度、环境和固定的未知行为先验。40 分起审批，70 分起拒绝。写入和敏感工具至少进入审批。硬性禁止优先。模型与文本检测使用本地规则。

## 验证与限制

```bash
AIGW_GO_TEST_TIMEOUT=360s bash scripts/verify.sh
# 下面的测试需要隔离 PostgreSQL 实例，缺少 TEST_DATABASE_URL 会跳过集成用例
go test -race -count=1 -v ./internal/security ./sdk/guardrails ./internal/gateway
openapi-spec-validator api/openapi/security.json
```

现有测试覆盖跨 SSE 分片拦截、预算前阻断、无授权工具、上下文伪造、跨租户复核、参数篡改、过期与撤销、并发兑换、策略失效、工具结果拦截。演示 Compose 使用隔离网络内的明文数据库连接与数据库管理员，生产需使用独立最小权限账号、受管证书、密钥托管、数据库 TLS、入口限流和审计保留策略。

当前只实现静态授权与规则检测。未实现策略在线发布/回滚、实时身份撤销、通用 JSON Schema、跨会话语义检测、脱敏复核、完整审计检索及外部系统强制接入。真实 IAM、EAC、Octop、AKB 和模型供应商仍需联调。未做生产性能、误报率或高可用验收。

### 本次开发环境验证记录

在 Linux、Go 1.27.3、PostgreSQL 17.6、OPA 1.4.2 上，原工程 verify.sh 设置单包超时 360 秒后通过 209 个顶层测试，无跳过。追加契约及审批状态测试后，针对 api/openapi、internal/security、sdk/guardrails 和 internal/gateway 的竞态检测通过 19 个顶层测试。两次统计有重叠。八路并发兑换仅一次允许。OpenAPI 3.1 通过 openapi-spec-validator 校验。Chromium 使用测试证书完成注入样例拦截、事件列表和审批详情检查。独立进程与 Docker Compose 均通过 smoke.py。测试使用合成数据和模拟工具回调。
