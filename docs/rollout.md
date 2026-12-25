# V5.2 网关多实例路由发布

## 108. 从 IAM 审批到网关生效

### 108.1 适用范围与信任边界

本版为第 107 章增加可选的运维发布工具。适用于共享可信 POSIX 存储的 Linux 网关集群。每组实例固定一个应用、一名 Agent 和一条已有强制路由。仅支持单一主体可见的普通 API、MCP、模型或单跳 Agent 路由。共享路由、多跳、EAC 与 AKB 专用适配器仍使用原部署流程。

策略、IAM 地址、上游密钥变量名、OPA 配置和证书均沿用启动配置。新旧路由必须同时匹配本地工具策略。配置切换按请求进行，正在处理的请求保留原服务对象。未启用时启动行为不变。

发布控制器具有配置部署权限。发布计划和证书路径由可信运维维护，禁止接受用户上传的计划或使用不受控的 IAM 地址。保护共享卷、控制器令牌和 Agent 客户端私钥。每台网关只能挂载本机子目录，控制器和网关使用一致的受限文件身份，目录权限 0700。卷须支持跨节点文件锁、原子替换和同步写入。网关信任本机发布文件，在线审批检查由控制器执行，运行时仍须 IAM 身份验证。

### 108.2 启用与发布

为每个实例创建独立目录，例如 /srv/releases/east 与 /srv/releases/west。各放置初始 desired.json，内容如下。只在首次初始化时使用，重启不得覆盖已发布文件。

```json
{"id":"initial","base":true}
```

设置 SEC_RELEASE_DIR 为对应实例目录，SEC_RELEASE_AGENT 为绑定的 Agent UUID，SEC_RELEASE_SCOPE 为完整权限名。保留 SEC_REGISTRY、SEC_POLICY 和原有 TLS、数据库及密钥设置。初次读取失败时返回 503。已运行的实例遇到非法文件则保留上一次有效配置，不确认错误版本。

以下计划使用示例地址。先把 change 对象单独保存为 change.json，留空 hash。使用与部署相同的环境执行 guardrails fingerprint < change.json。将输出填入计划并在 IAM 路由发布中心提交相同模式和摘要。独立管理员批准后，填入申请 UUID。节点地址须直连实例，不能使用同一个负载均衡入口。

```json
{"iam":"https://iam.example.org","iam_ca":"/run/iam-ca.pem","release":"33333333-3333-3333-3333-333333333333","gateway_ca":"/run/gateway-ca.pem","cert":"/run/agent.crt","key":"/run/agent.key","nodes":{"east":"https://east.example.org:8443","west":"https://west.example.org:8443"},"change":{"app":"22222222-2222-2222-2222-222222222222","agent":"11111111-1111-1111-1111-111111111111","scope":"proxy:llm:chat","mode":"autonomous","hash":"","route":{"kind":"llm","alias":"chat","mandatory":true,"execution_mode":"autonomous","endpoint":"https://models.example.org/chat","target":"pilot","token_env":"SEC_UPSTREAM_LAB","version":"1","resource":"chat","action":"read"}}}
```

通过受控作业注入短期 IAM_ADMIN_TOKEN。运行 python3 scripts/rollout.py /srv/releases plan.json。控制器在开始、每台切换前和结束时查询 IAM 当前基线和最近 30 条申请。审批不可见、版本过期、风险未解除或各实例初始摘要不同均会中止。按节点声明顺序逐台切换，所有实例最终须返回目标摘要。

### 108.3 健康检查与恢复

|阶段|判定依据|失败处置|
|---|---|---|
|实例加载|每两秒读取新指令，校验主体、权限、密钥、摘要和数据库结构|不确认异常配置|
|控制器复核|核对新指令 ID、八秒内的确认时间和 mTLS 路由目录|单节点等待约二十秒，失败时恢复原配置|
|进程中断|根目录存在 pending.json|修复存储与节点，使用原命令追加 --recover，再核对逐台结果|
|业务开放|重新登记、独立核验证据并测试业务回执|保留拒绝状态，按第 107 章申请 IAM 基线回滚|

控制器只恢复网关配置，不回退 IAM、恢复旧证据或重放业务请求。节点需校时。配置确认不证明模型和业务上游可用，也不代表流量按比例切换。投产前应演练共享卷故障、节点失联、证书轮换和跨主机恢复。

### 108.4 可复现验收

在仓库根目录构建 guardrails，设置 GUARDRAILS 为二进制绝对路径，AIGW_DATABASE_URL 指向可丢弃的 PostgreSQL 数据库。运行 python3 -B scripts/test_rollout.py。此测试执行数据库迁移，使用临时证书、两个本机 Go 实例和模拟 HTTPS 审批响应，验证中途出现风险后的恢复与后续成功发布。真实 IAM 令牌、跨主机存储及上游业务须另行验收。
