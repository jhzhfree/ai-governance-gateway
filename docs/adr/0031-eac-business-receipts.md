# ADR 0031 · 业务写入与回执查询分离

状态为开发验证通过，适用于独立 guardrails 服务的 EAC 路由。

业务系统提交与 HTTP 响应之间可能断线。代理在派发前原子兑换审批、写入执行占位、审计和初始回执，使用执行决策号作为 EAC 幂等键。网络调用位于事务外。原执行号仅用于对账，发生未知结果时不自动补发。因数据库提交到网络发送之间存在窗口，本方案无法保证跨系统恰好一次执行。

客户端和 EAC 设备分别持有密钥，代理重新签发仅针对该次 EAC 请求的证明。查单需通过当前授权，与原身份、路由和 IAM 绑定代次一致。上游调用号变化时拒绝覆盖记录。终态不可逆。上游工单内容不回传给模型。

安全服务可独立使用数据库。增量脚本 internal/database/migrations/guardrails/003.sql 由 cmd/guardrails migrate 显式安装，沿用前两版独立表。原模型网关的 cmd/migrate 继续只管理模型网关表。注册 EAC 路由时，启动只读检查回执表结构。回退保留表和占位，旧代理仍可读取原执行记录。

验证入口包括 TestReceiptMigrationReadiness、TestApprovedTicketRecovery 和 EAC 的 TestLostReceiptRecovery。部署顺序与业务验收见[接入指南](../business-integration.md)。
