# 业务系统接入与回执恢复

## 23. 接入场景与责任划分

首个场景是运维助手提交 OA 维护工单。业务系统保存原始申请、操作人和执行号，网关控制允许发起的动作，EAC 用独立账号执行业务操作。只有业务系统确认成功，前端才能显示“已办理”。本版采用固定工作负载身份，不能据此推断发起人的个人权限。

| 场景 | 权限及数据边界 | 交付状态 |
|---|---|---|
| OA 工单 | 限定 desk/submit 和维护类标题，审批人与申请人分离。工单正文保留在业务域。 | 已实现测试环境适配，待客户 OA 联调 |
| ERP 库存查询 | 按组织、仓库和物料过滤，服务端限制页数及字段。冻结库存需另设写权限。 | 设计示例，未连接 ERP |
| AKB 知识检索 | 检索前按用户 ACL 过滤，返回前复查引用权限，缺少用户映射则拒绝。 | 待对接用户委派和文档权限 |
| Octop 多步任务 | 编排器保存步骤执行号，重启后先查单。补偿操作单独申请、审批和审计。 | 待编排器集成 |

### 23.1 接入登记

业务负责人登记租户、应用、Agent、数据等级、允许动作、审批人、对账人和最长等待时间。需要个人权限的场景先完成用户委派，不得将共享技术账号当作人级授权。企业系统继续执行记录级权限及业务校验。

平台管理员在 Agent IAM 登记应用，资源 URI 与外部代理 URL 完全一致。将 Agent 绑定到本地主体，授予精确作用域 proxy:mcp:ticket，启用该应用的访问策略并要求 DPoP。证书 URI 与本地策略对应，代理每次在线校验。离职或停用时撤销凭证、关闭授权，存量未决工单转给授权对账人员。

### 23.2 路由与密钥

网关采用 deploy/security/eac-registry.example.json 和 eac-proxy-policy.example.json 两份独立样例。替换演示 UUID、证书身份、受众、IAM 地址和 EAC 的 HTTPS 源站。配置 SEC_REGISTRY、SEC_POLICY、SEC_IAM_SECRET、SEC_UPSTREAM_EAC 和 SEC_UPSTREAM_EAC_DPOP_SEED，密钥通过部署环境注入。样例仅允许 analyst 调用 ticket，参数 title 的唯一可选值为 maintenance。

可选 OPA 策略见 deploy/security/eac-guard.example.rego。替换演示身份后加载独立策略包，SEC_OPA_URL 指向 OPA 的 /v1/data/enterprise/ticket/decision，SEC_OPA_REVISION 设为 ticket-1。原演示策略不包含工单别名。查单也会按写工具权限复核。

EAC 配置启用 RequireProof 的专属实例、业务账号及已发布的 desk/submit 工具，授予最小 invoke 权限。此路由复用 MCP 工具授权模型，实际通过 REST 调用。网关只发送受控参数、EAC 服务凭证及幂等键。业务请求不得选择上游地址、账号、委派人或幂等键。

网关至 EAC 使用独立设备密钥。将已登记设备的 Ed25519 种子以 64 位十六进制写入 token_env 对应变量名后追加 _DPOP_SEED 的密钥项。公钥须与 EAC 登记一致，EAC Origin 须与网关配置的源站一致。每次提交和查单均签发新的证明，绑定方法、目标 URI 和设备令牌，禁止转发调用者的 DPoP。

## 24. 工单提交、审批与查单

业务应用首先持久化业务单号与 execution_id 的映射。同一租户和本地主体下，每个业务动作使用独立执行号。以下请求均发往 POST /api/v1/security/proxy，使用 mTLS、Content-Type: application/json、X-Security-Request: 1 和本次请求的新 DPoP 证明。

### 24.1 提交申请

```json
{"tool_id":"ticket","execution_id":"job-01","arguments":{"title":"maintenance"}}
```

返回 APPROVAL 时保存 approval_id，界面显示“等待网关审批”。独立审批人先核对工单原文与审批摘要，再用审批证书向 /api/v1/security/approvals/{id}/approve 提交 POST，正文为 {}。审批有效期至多再延续 60 秒且不超过原期限。通过后原调用者按原参数提交一次，示例占位符须替换。

```json
{"tool_id":"ticket","execution_id":"job-01","arguments":{"title":"maintenance"},"approval_id":"<approval_id>"}
```

网关在同一数据库事务内兑换审批、占用执行号、建立回执记录并写审计，提交后才向 EAC 发出 POST /v1/call/desk/submit。执行阶段的 decision_id 用作 Idempotency-Key。审批阶段的决策号不可用于对账。EAC 可独立要求业务审批，网关审批不会绕过它。

### 24.2 回执丢失或业务未完成

```json
{"tool_id":"ticket","execution_id":"job-01","operation":"status"}
```

查单省略正文参数和审批号。网关重新验证身份和策略，按租户、应用、主体、Agent、路由和 IAM 绑定代次核对原记录。查单只调用 GET /v1/receipt/desk/submit，沿用原幂等键。EAC 核对实例、工具、授权、账号、委派及发布版本，必要时向工单系统查询原交易。

```json
{"decision":"RECEIPT","decision_id":"example","execution_id":"job-01","business_status":"UNKNOWN","invocation_id":""}
```

| 结果 | 业务界面 | 调用方动作 |
|---|---|---|
| APPROVAL / BLOCK | 待审批 / 受限 | 按审批流程处理或停止。重复兑换被拒绝时查询原执行。 |
| UNKNOWN | 待核实 | 可暂缺 invocation_id。按原执行号查单，禁止自动换号重发。 |
| PENDING_APPROVAL | 待业务审批 | 进入 EAC 审批流程，保留原执行号。 |
| QUEUED、LEASED、DISPATCHING、RUNNING | 处理中 | 建议从 2 秒起退避查询，上限 30 秒，超出业务时限转人工。 |
| SUCCESS | 已办理 | 保存 48 位小写十六进制 invocation_id。凭业务系统权限查看实体。 |
| FAILED、DENIED、REJECTED、CANCELLED、EXPIRED | 未成功 | 保留原因和审计关联。需要再次办理时先由业务方核实。 |

## 25. 异常处置与上线控制

| 现象 | 排查与处置 |
|---|---|
| 403 或查单 404 | 核对证书、授权、路由、绑定代次和原执行号。查不到记录不能证明业务未发生。 |
| 409、连接中断或 503 | 暂停写入，按原执行号查单。持续失败时由对账人核对网关台账、EAC 调用和工单流水。 |
| 回执编号变化导致 502 | 隔离对应路由，保留原回执与审计，核查实例、工具版本及账号是否变更。 |
| 已占用执行号但未送达 | 进程可能在事务提交后、发出请求前退出。无自动补发，须先取得业务方未执行的证据。 |

### 25.1 变更与回退

先备份 PostgreSQL，再部署 EAC 查单接口，配置 AIGW_DATABASE_URL 并运行 go run ./cmd/guardrails migrate，确认新增 sec_business_receipt 表后启用网关和 SDK。配置 EAC 的实例会在启动时只读检查回执表。未启用 EAC 的旧路由仍可使用原执行表。先放行一个测试主体。切换路由或重置 IAM 绑定前先清点未完结交易，变更后原绑定可能无法查单。

回退时先停业务入口并保留受控对账通道，再核清未决交易。紧急撤权优先，无法在线查单时走人工核账。保留 sec_dispatch、sec_business_receipt 和审计数据，禁止通过删除占位记录实现重试。留存期须覆盖业务对账与重放风险窗口。

### 25.2 运维指标

建议按租户与工具监控未决数、最老 UNKNOWN 时长、查单失败率和重复兑换拦截数。超过登记时限通知业务负责人，回执编号冲突立即告警。指标标签不包含执行号或个人信息。对账工单记录执行号、决策号、EAC 调用号及核实结论，不记录令牌、私钥和业务正文。

## 26. 联调与验收

| 验证层 | 复现入口 | 通过标准 |
|---|---|---|
| 网关与 PostgreSQL | internal/security 的 TestApprovedTicketRecovery | 重启可查，重复兑换、越权和撤权均被拒绝，终态不回退，业务写入一次。 |
| EAC 与工单服务 | internal/pilot 的 TestLostReceiptRecovery | PostgreSQL、Redis 与本地 TLS 工单服务模拟提交后断线，按键找回且仅一张工单。 |
| 身份及客户端 | agent-iam 的 tests/run-keycloak-proxy.sh | 真实 Keycloak、IAM、Go 网关及模拟 EAC 验证 DPoP、独立审批、断线查单和撤权。 |
| 客户环境 | 试点前由业务与安全团队共同验收 | 在真实 OA 中核对工单数、越权拒绝、撤权时延、审批记录和人工补偿。 |

OPA 1.4.2 单独加载工单样例验证，允许登记的 analyst 并拒绝其他主体。网关测试另覆盖 OPA 拒绝查单和 IAM 重新绑定后无法沿用旧执行号。

### 26.1 跨仓库验证记录

在本地隔离环境中，从 EAC 的 TestLostReceiptRecovery 设置 EAC_IAM_LAB 指向同级 agent-iam 工程，启动实际 Keycloak 26.8.2、IAM 控制面、TypeScript SDK、Go 网关、EAC 运行时、PostgreSQL、Redis 和本地 TLS 工单服务。EAC 审批人和调度动作由测试程序模拟。

本轮验证在工单提交后断开工单服务响应，再断开 EAC 对网关的响应。应用收到 UNKNOWN 后按原执行号查询，恢复为 SUCCESS。EAC 收到一次写请求和一次查单请求，数据库只生成一张工单。撤销后应用再次查单返回 403，未到达 EAC。

测试环境无法替代真实业务环境的联调。上线前还需演练证书轮换、数据库恢复与业务系统长时间不可用。性能目标和告警阈值需在客户环境实测后确定。
