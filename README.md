# ai-governance-gateway

[五平台切换器部署](docs/site-acceptance.md#部署跨平台切换器)

[五平台网站验收](docs/site-acceptance.md) · [执行失败分析](docs/release.md#150-五平台网站验收和执行失败分析)

[V5.35 开发中 · 跨实例执行趋势](docs/release.md#149-跨实例执行趋势) · 按小时核对项目执行结果，跳转调用账本。

[V5.35 开发中 · 项目运营驾驶舱](docs/release.md#148-项目运营驾驶舱) · 异常路由、开放占额、实例错误率和 P95 耗时区间。

[V5.35 开发中 · Go 推理 SDK](docs/inference-failover.md) · 仅在主路由明确熔断且尚未派发时尝试指定备用模型。

[V5.34 RC1 · 路由切换与签名复核](docs/provider-review.md) · 绑定部署、版本和完整配置，回退需重新签发。

[V5.34 RC1 · 熔断与恢复通知](docs/monitoring.md#供应商熔断与恢复通知) · 跨实例事件去重、监控规则和验证样例。

[V5.34 RC1 · 成本构成](docs/release.md#143-供应商与模型成本构成) · 按币种查看供应商和模型的结算排名与占比。

[V5.34 RC1 · 供应商故障预警](docs/release.md#142-供应商故障预警) · 项目授权路由的共享故障计数与异常筛选。

[V5.33 本机 LiteLLM 适配](docs/litellm-bridge.md) · 可选启用，核对供应商原始用量。

[V5.32 模型登记与主机独立审核](docs/mainland-providers.md) · 账户引用、部署编号、别名及 JSON / SSE 能力控制。

[V5.32 执行身份、强制防护核验与发布手册](docs/release.md) · Linux amd64 候选包、数据库检查、已安装文件核验与中断恢复。

[V5.6 连接器认证、密钥轮换与连接测试](docs/connectors.md) 支持 Bearer、X-API-Key 和 OAuth 客户端凭证。

[V5.5 业务接口目录采集和导入](docs/connectors.md) 支持 OpenAPI 3 与 MCP 工具目录。

[V5.3 实例同步采集](scripts/fleet_status.py) 为 IAM 路由发布中心提供脱敏快照，详见[部署说明](docs/fleet.md)。

[V5.2 多实例路由发布](docs/rollout.md) 支持 IAM 审批核对、逐台热加载、mTLS 摘要确认和异常恢复。

[V5.0 业务接入清单](docs/execution.md) 支持 API、MCP、模型和单跳 Agent 代理。

[V4.9 租户风险汇总授权](docs/iam-receipt.md) 支持 IAM 运营首页只读查询，默认关闭。

V4.8 起，IAM 跨应用撤权接口提交申请后需另一管理员批准。[升级说明](docs/iam-receipt.md)

[隔离核验与 IAM 撤权回传](docs/iam-receipt.md) 支持在线核验、原事件对账与独立补传。

[严重事件通知](docs/alert-delivery.md) 支持签名 Webhook、重试和投递状态查询。[定时任务示例](deploy/security/notify-cronjob.example.yaml) 默认暂停。

[风险策略与撤权审计](docs/risk-policy.md) 支持调整租户阈值、筛选待关联严重事件和复制 IAM 撤权引用。

[智能体隔离与恢复](docs/incident-response.md) 支持按工单临时隔离调用方、独立复核解除和到期自动恢复。

[安全事件中心](docs/incident-center.md) 支持查看近 24 小时风险趋势、复查短时重复事件并关联整改工单。

[代理运行轨迹与回执核对](docs/runtime-traces.md) 支持租户内按入口决策号追溯审批、交接、输出检查及业务回执。

[执行模式、业务工具配置与强制防护验收](docs/execution.md) · [接入清单样例](deploy/security/business-tools.example.json)

[AI 安全护栏与 Agent 行为治理 · 开发版](docs/guardrails.md) 提供独立服务、控制台、模型拦截和工具执行 SDK。

[统一代理与 Agent IAM 在线授权](docs/unified-proxy.md) 支持模型、MCP 工具和 Agent 文本调用。

[业务系统接入与工单回执](docs/business-integration.md) 覆盖独立审批、EAC 写入、丢失回执恢复及撤权。

[受控知识片段检索](docs/governed-passages.md) 介绍 AKB 双层权限、交付前复核及审计处置。

[路由管控与单跳委派](docs/route-controls.md) 说明应急停用、恢复、审批失效及模型输出拦截。

[固定多跳委派与 OA 验收](docs/agent-chains.md) 介绍凭证隔离、文本交接和异常恢复。

[文本策略发布与安全运营](docs/route-limits.md) 介绍双人复核、单步回滚、调用链排查及运行约束。

[策略模拟与七日风险趋势](docs/policy-insights.md) 说明输入上限影响评估、发布历史和统计口径。

[V1.8 设计比对与业务验收](docs/design-alignment.md) 对照原始方案、工程实现和试点门槛，说明在线词表与迁移 006。

AI 治理网关：面向团队的统一模型接入、访问控制、预算限额和调用审计平台。

当前状态：已实现预算/SSE、组织/项目权限、项目密钥，以及带 OIDC 服务端会话的 Web 控制台、只读 CLI/TUI 与 Device Flow 登录。另已实现百炼北京、火山方舟北京、智谱国内服务的受控适配与人民币计价；真实账号、模型参数、价格与大陆数据驻留仍待验收。已补充共享限流、熔断、运行状态、标准账单人工对账、项目密钥模型发现与 Web 成员管理。企业 IdP、原生钥匙串、真实账单及生产部署尚未验收，整体仍为开发集成版本。

- [正式本地身份与离线初始化](docs/local-identity.md)
- [预算运营与关键字匹配](docs/budget-and-keywords.md)
- [P0/P1 交付跟踪](docs/p0-p1-delivery.md)
- [真实供应商页面配置与应用接入](docs/provider-management.md)
- [Ubuntu 24.04 环境搭建、开发与部署](docs/deployment/ubuntu-24.04.md)
- [开发环境安装记录（本机实测）](docs/dev-environment-setup.md)
- [开发调试与构建发布命令](docs/dev-and-release-commands.md)
- [V1.0 可行性与交付计划](docs/v1.0-feasibility-and-delivery-plan.md)
- [V1.0 交付一页纸](docs/v1.0-plan-onepager.md)
- [全局产品说明（开发与发布基线）](docs/product-handbook.md)
- [深层技术可行性评估（Token 治理 + 内容审计 + 软硬一体）](docs/technical-feasibility.md)
- [项目密钥模型发现与成员管理](docs/model-discovery-and-members.md)
- [加密内容审计与维护](docs/content-audit.md)
- [整体功能覆盖与剩余工作](docs/functional-coverage.md)
- [标准账单与人工对账](docs/billing-reconciliation.md)
- [共享熔断与运行状态](docs/supplier-resilience.md)
- [项目限流与故障核查](docs/traffic-and-recovery.md)
- [执行结果与 attempt 元数据](docs/execution-metadata.md)
- [三家大陆供应商与人民币计价](docs/mainland-providers.md)
- [调用账本查询与排障](docs/request-history.md)
- [CLI 与终端控制台](docs/terminal-client.md)
- [Web 控制台与浏览器会话](docs/web-console.md)
- [版本化数据库迁移](docs/database-migrations.md)

- [管理 API 与鉴权开发切片](docs/management-api.md)
- [OpenAPI 契约](api/openapi/management.json)

- [运行预算与 SSE 原型验证](docs/prototype.md)：`bash scripts/verify.sh`

- [工程分析与产品设计](docs/product-design.md)
- [系统与前端架构](docs/architecture.md)
- [开源架构参考](docs/open-source-references.md)
- [源码研究与验证结果](docs/research/findings.md)
- [代码与交付规范](docs/engineering.md)
- [开发计划与验收](docs/roadmap.md)

首期提供 Web 控制台、终端 TUI 和兼容 OpenAI 常用接口的网关。终端暂指命令行交互界面，移动端、桌面壳及 Agent 编排不在首期范围。

供应商 API Key 现支持页面录入/替换与加密存储（迁移 0013），配置前完成独立主密钥初始化，详见[页面凭证配置](docs/provider-credentials.md)。

部署级指标：见 [境内 Prometheus 监控配置](docs/monitoring.md)。`AIGW_METRICS_TOKEN` 为空时关闭 `/metrics`，启用后需要独立抓取令牌。

成本统计：见 [Web/CLI/终端 UI 成本报表](docs/cost-reports.md)，分别统计已结算、估算终结与开放占额，CSV 导出留痕。

预算提醒：见 [持久站内阈值告警](docs/budget-alerts.md)。组织/项目策略默认关闭，提醒与预算变更原子提交，确认不改变额度与占额。

审计恢复：见 [加密持久检查点与恢复工具](docs/content-audit-recovery.md)，开启审计的输出在转发前提交加密片段，租约超时后可封存为未完整结束；恢复不重放推理或改动账本。

成员治理：见 [两方确认的组织所有权交接](docs/organization-ownership.md)，现任所有者发起、接收成员本人登录确认，原子切换角色并留痕。

组织离职回收：见 [成员停用与显式恢复](docs/organization-member-lifecycle.md)，原子回收当前组织的密钥、项目与审计员授权，恢复需重新配置权限。

部门治理：见 [部门层级、项目归属与继承授权](docs/department-authorization.md)，组织内配置、祖先继承、版本比较与成员停用联动。

部门成本：见 [入账时快照与历史筛选](docs/department-cost-attribution.md)，旧账不回填，移动/重命名不改历史归属，Web/CLI/TUI 与审计 CSV 共用口径。

预算审批：见 [双人调额流程与升级](docs/budget-approvals.md)，所有者可启用策略，禁止自审，批准时重检周期/版本/余额，事务原子留痕。

终端基础准入：见 [设备登记、DPoP 和 Linux SDK 代理](docs/device-admission.md)，管理员人工确认公钥，五分钟凭证与共享防重放，项目可强制启用；不冒充 TPM 或终端安全体检。
