# V5.16 双仓发版与回退手册

## 124. 联合发布候选包

### 124.1 构建与交付

网关脚本 scripts/build-release.sh 将两个干净仓库的 HEAD 固定为完整提交号，从 Git 归档构建 Linux amd64 版本。构建机使用 Go 1.27.3、Node 24、JDK 21、Maven 3.9、Python 3.12、Docker 和 Playwright Chromium。IAM_TEST_JDBC 必须指向独立的 PostgreSQL 测试库，网关测试默认创建一次性容器。不要使用生产连接。VITE_KEYCLOAK_URL 传入目标环境的 HTTPS Keycloak 源地址，不含路径、查询串和尾斜杠。身份入口编译进控制台，换环境须重建。

在网关目录执行 bash scripts/build-release.sh v5.16.0-rc.1 ../agent-iam /tmp/release.zip。输出路径须为新文件。CI 可在工作流进入默认分支后手动运行 Build reviewed release candidate，指定受信任分支、版本号、已评审的 IAM 提交号和 Keycloak 源地址。私有 IAM 仓库需为 IAM_READ_TOKEN 设置仅该库内容读取权限。工作流只上传制品，不创建标签、不向生产主机推送。

|交付项|内容|放行条件|
|---|---|---|
|网关|gateway、guardrails、migrate、aigw 与 web/dist|Go 竞态测试、API 对齐、前端类型检查与浏览器回归，隔离库迁移和恢复检查|
|身份平台|iam/control-plane.jar、iam/web 与覆盖巡检脚本|IAM 集成测试、V27 迁移资源检查、锁定依赖构建与连接器测试|
|发布证据|release.json 与 ZIP 外部 SHA-256|核对两个提交、目标环境、文件清单及摘要。通过受信任审批渠道保存 ZIP 摘要|

构建输出不包含数据库口令、客户端密钥、系统服务配置或生产策略。发布包版本独立于 JAR 内部模块版本。摘要用于完整性验证，不代替制品签名。部署端使用可信仓库的脚本执行 python3 scripts/release.py verify /tmp/release.zip "$APPROVED_SHA256"。不得从同一个未验证下载位置读取摘要作为批准依据。

### 124.2 发布前检查

将 deploy/security/release-hook.example.sh 安装为主机上的独立受保护可执行文件，按实际环境核对 systemd 服务名、反向代理和路径。主机需有 Python 3.12、PostgreSQL 客户端、curl 与 systemd。发布根目录由运维账号独占写入，服务只读。服务和两个站点通过 current 读取对应目录。IAM 的 /health 需由可信 HTTPS 代理直接转发到控制平面。

生产数据库变更须单独审批并先完成备份和兼容性评估。使用网关迁移工具 up、status、check，独立护栏库运行 guardrails migrate，IAM 确认 Flyway V1 至 V27 成功。不要将服务重启作为首次迁移步骤。示例钩子读取 AIGW_DATABASE_URL、IAM_PG_SERVICE 和 GUARDRAILS_PG_SERVICE，后两者使用受控 libpq 服务配置。BACKUP_DIR 下需有 24 小时内创建的 gateway.dump、guardrails.dump、iam.dump。pg_restore --list 仅检查备份目录可读性，生产仍应单独演练恢复。

配置 IAM_EXPECTED_ISSUER_ORIGIN、IAM_WEB_ORIGIN、GATEWAY_WEB_ORIGIN 和 INVENTORY_CONFIG。后者沿用第 121 章的巡检配置，需提前准备所有必需工作负载的证书、IAM 令牌、节点快照和清单。禁止把演练域名 login.example.invalid 用于正式上线。

### 124.3 切换、验证与失败恢复

在已摘流且具备回退条件的主机执行 python3 scripts/release.py activate /tmp/release.zip "$APPROVED_SHA256" /opt/ai-release /etc/agentiam/release-hook。工具获取主机发布锁，验证 ZIP 和每个文件，以新目录准备制品，再调用 preflight。成功后原子更换 current 软链接并调用 restart 和 health。每个钩子阶段限时 180 秒。示例钩子验证服务、HTTPS 入口及在线覆盖巡检，发现缺口或采集失败时返回非零。通过后还需人工验证真实登录、委托、直接访问拒绝和业务结果再恢复流量。

若重启或健康检查失败，切回原目录，重启并再次检查。首次安装失败时移除 current 并调用 stop。回退本身失败时保持摘流，按第 125 章执行 recover。数据库、密钥与业务副作用不会自动回滚，必须使用兼容版本或独立恢复流程。进程被强制终止后按第 125 章检查恢复记录。工具不自动清理旧目录。多节点环境须逐台摘流验证，不应将单机目录切换视为集群原子发布。

## 125. 发布中断恢复与已安装文件核验

### 125.1 升级已有主机

发布根目录、外部钩子和摘要记录只允许可信运维账号写入。服务账号只读制品，日志与运行数据放在目录外。新版本从批准的 ZIP 提取 release.json，在制品目录外保存清单摘要。切换前校验旧版本，预检后和健康检查后复核新版本。检查覆盖清单、文件集合、逐文件 SHA-256、符号链接和二进制可执行位。

V5.16 已安装目录缺少摘要时，先从独立批准记录取得旧包摘要，执行 python3 scripts/release.py adopt /tmp/old.zip "$OLD_APPROVED_SHA256" /opt/ai-release。命令比对原包与当前目录，拒绝覆盖已有记录。不能直接用现场文件生成信任基线。

### 125.2 摘流状态下恢复

切换 current 前原子写入 .release-pending.json，记录原目录与候选目录。钩子同步执行并继承发布锁，禁止启动长期持锁的后台任务。激活成功或回退验证成功才删除记录。未完成时禁止再次激活。记录存在时，核对目录与审计日志，执行 python3 scripts/release.py recover /opt/ai-release /etc/agentiam/release-hook。

|现场状态|恢复动作|验收条件|
|---|---|---|
|升级中断|重新核验旧目录，切回并重启，即使链接已恢复也重新检查|健康检查通过且旧文件一致|
|首次安装中断|移除候选链接并调用可重复执行的 stop|服务停止且链接不存在|
|链接指向第三方目录或旧文件损坏|保留记录，停止操作|人工查明原因并按批准包恢复原状后重试|
|钩子失败或锁被占用|保持摘流并排查服务及钩子进程|锁释放且故障修复后重试|

无记录时先核对实际服务版本、链接与健康状态。恢复完成后仍须验证真实身份登录、授权与业务结果再放流。此机制处理单机进程中断，不保证主机掉电后的文件系统一致性，也不恢复数据库或外部业务写入。

## 126. 多节点灰度、审批与上线验收

### 126.1 控制机与发布计划

每个集群固定使用一台受控发布机和一个专用状态目录，例如 /var/lib/ai-fleet。预先创建目录并限制为运维账号读写。计划 plan.json 示例为 {"change":"CHG-518","environment":"prod","requester":"user01","nodes":["gw01","gw02","gw03"],"soak_seconds":600,"sha256":"替换为批准包的64位小写十六进制摘要"}。节点顺序决定发布顺序。适配器应向权威审批系统确认申请人、环境、节点清单、制品摘要及观察时长，按企业策略限制最短观察时间。

执行 python3 scripts/fleet_release.py canary plan.json release.zip /var/lib/ai-fleet /etc/ai/fleet-adapter。首节点验收放流并完成观察时间后，将 canary 换成 promote 再执行。两次均验证联合包，分别请求独立于申请人的审批，按排序紧凑 JSON 的 SHA-256 绑定计划。扩大发布前复查首节点，后续节点逐台执行，最后复核全体。

### 126.2 外部适配器契约

可信绝对路径可执行程序接收一个动作参数，标准输入为 JSON，包含 plan、fingerprint、stage、action、node、bundle（控制机绝对路径）。标准输出只写 JSON，回显 fingerprint、stage、action、node，返回布尔 ok 和证据编号 evidence。编号使用 1 至 96 位字母、数字、点、下划线或短横线，以字母或数字开头。单次超时 900 秒。日志写标准错误，禁止输出密钥。

|动作|适配器责任|放行条件|
|---|---|---|
|approve|node 为空值，向审批平台校验当前阶段的有效批准并返回规范账号 approver 与 Unix 秒整数 expires|申请人与审批人不同且批准未到期|
|drain、activate|检查剩余容量，摘流并等待连接排空，再传输批准包并执行第 124 章单机激活|节点确认摘流、摘要一致且健康|
|accept、restore|定向验证实际版本、登录、代理授权、越权拒绝和业务结果，再恢复流量|每项检查均成功并留存证据|
|observe|检查在线版本、错误率、延迟和强制防护覆盖|满足审批单指定的阈值与观察窗口|

### 126.3 中断处理与边界

状态文件按变更号保存。pending 表示动作结果有待确认，observing 表示等待扩大发布，accepted 表示全体复核通过。未完成变更会阻止其他变更。失败后核对最后动作与远端实际结果，必要时摘流并按第 125 章恢复。已放流节点不会自动回退。经人工处置、复核和审批后，将中止记录归档至状态目录外，使用新变更号重新发布。不得直接改写状态为成功。

审批服务、节点执行、负载均衡和监控均由企业提供可信适配器。控制机只校验回执并保存证据索引，需另行保护审批源与审计日志。测试使用模拟适配器，未验证生产集群。

## 127. 控制台发布管理工作区

组织所有者和管理员进入发布管理，填写变更号、环境、申请人、观察秒数、节点列表和制品摘要。首节点用于灰度。下载的 JSON 是待审批计划，保存在控制机状态目录以外。交由控制机按第 126 章执行。组织角色只决定工作区入口，生产发布权限由审批平台和控制机独立校验。

### 127.1 核对控制机快照

通过 HTTPS 或 localhost 打开控制台，导入第 126 章生成的单个变更状态 JSON。上限 2 MB、1000 个节点。浏览器重新计算计划指纹，核对两阶段动作顺序、审批人与申请人分离、审批时效和观察窗口。快照只在当前页面内存处理。切换组织或退出页面后需要重新导入。使用节点筛选时保留阶段审批回执，便于对照证据编号。

|显示状态|依据|值班操作|
|---|---|---|
|灰度观察中|首节点放流回执齐全|按最早扩大时间核对指标及下一阶段审批|
|待核实|控制机尚未确认阶段完成|核对最后节点和动作，按回退清单判断是否需要单机恢复|
|记录显示已验收|所有节点均有最终复核回执|与审批平台、监控系统及审计记录交叉确认|

计划指纹无法证明回执来源。导入记录不触发网络发布、审批或回退。放流数量仅统计历史放流回执，实际流量以负载均衡器为准。若校验失败，页面清除旧快照，应从受控来源重新获取文件。

## 128. 发布机在线审批与受控执行

### 128.1 部署与身份

每个集群独立部署一套控制服务，使用专用低权限账号和私有管理网络。服务默认监听 127.0.0.1:9443。提前创建权限为 0700 的 /srv/fleet，将第 126 章已有状态迁入 states，并停用旧的直接执行入口。将核准 ZIP 按小写 SHA-256 加 .zip 命名，置于 bundles。工单保存在 orders。适配器、配置、证书和制品由可信运维人员维护，调用方不得写入。

启动命令为 python3 scripts/release_control.py /srv/fleet config.json /etc/ai/fleet-adapter server.crt server.key clients-ca.crt。配置格式示例为 {"environment":"prod","nodes":["gw01","gw02"],"min_soak":600,"clients":{}}。空 clients 拒绝所有调用。以证书 DER 内容的 SHA-256 小写十六进制作为 clients 键，值示例为 {"id":"alice","roles":["request","read"]}。分别登记审批人和执行人。账号使用统一身份源的唯一标识，同一人员换证保持相同标识。证书轮换或撤权后移除旧指纹并重启。使用网络访问控制和连接数限制保护此内部服务。

### 128.2 客户端及约束

客户端命令前缀为 python3 scripts/release_client.py localhost client.crt client.key server-ca.crt。各操作使用对应人员的证书，服务端证书须匹配主机名。客户端可以直接使用第 127 章下载的计划。审批人应独立核对变更内容及批准的制品摘要。

|客户端参数与接口|权限|处理结果|
|---|---|---|
|submit plan.json · POST /submit/{change}|request|校验申请人、环境、登记节点、最短观察时间，变更号不可重复|
|approve plan.json canary · POST /approve/{change}|approve|核对阶段和指纹，拒绝自审，批准有效期 30 分钟|
|execute plan.json canary · POST /execute/{change}|execute|消费一次批准，复核范围与制品，并调用第 126 章外部审批和执行流程|
|status CHG-518 · GET /status/{change}|read|查询工单历史及最近节点快照，追加 --snapshot 可导出供控制台导入的 JSON|

观察期完成后用 promote 替换 canary，重新审批并执行。审批与执行请求体为 stage 和 fingerprint 两个字段，提交请求体为完整计划。控制机串行处理写入，读取不等待远端动作完成。调用超时不代表发布停止。先查询状态，unconfirmed 表示结果尚未确认，interrupted 表示调用异常，需结合节点记录排查。无节点动作时可重新审批，有 pending 时按第 126 章人工核验。每次开始动作前检查审批有效期，已开始的动作不会因过期自动中断。

服务使用本机文件持久化，查询反映最近一次写入，工单与节点快照可能短暂不同步。需独立备份和外送审计。该接口不与浏览器共享凭证，未接入企业生产证书、IAM 目录或负载均衡器。生产接入前需验证实际身份映射、外部审批、故障恢复及监控告警。

## 129. 在线发布台与个人证书

### 129.1 入口及隔离

部署第 128 章服务时一并安装 scripts/release_ui 目录。直接访问控制机 HTTPS 根路径，或在构建网关控制台时指定 VITE_RELEASE_ORIGIN=https://release.example.org:9443。变量只接受 HTTPS 源，不带路径和尾斜线。未指定时保留离线工作区。组织管理员点击链接后进入独立页面，浏览器须信任服务端证书并提供已登记的个人证书。网关登录不会授予发布权限。

页面仅从发布机同源读取资源。GET /identity 返回证书账号和角色。审批和执行人员需要同时具备 read 权限以查看工单。禁止将多人映射到共享代理证书。POST 请求须使用 application/json，携带 Sec-Fetch-Site 时仅允许 same-origin。浏览器不保存私钥到页面存储，发布机不接收网关会话令牌作为授权依据。

### 129.2 操作与核验

|操作|人员与输入|页面结果|
|---|---|---|
|提交计划|申请人导入第 127 章生成的计划|确认变更号、环境和制品摘要，提交后由读者查询|
|审批及执行|分别导入独立取得的计划，核对节点顺序和工单历史|计划指纹匹配且阶段条件满足时显示操作，需再次确认|
|跟踪异常|读者输入变更号|显示最近节点回执、历史操作人和证据编号，异常时提示核对流量与回退手册|

查询未验收的工单时每五秒刷新，读取失败后手动重查。页面使用本机时钟辅助显示，批准有效性与观察窗口由控制机最终裁定。请求断开、页面关闭和刷新均不等于取消执行。页面仅跟踪单个变更，不提供回退执行按钮。需要回退时执行第 125 至 126 章流程。

设置 RELEASE_BROWSER_TEST=1 后运行 python3 -m unittest discover -s scripts -p 'test_*.py' 可使用已安装的 Playwright Chromium 验证独立页面。测试使用临时证书、模拟时间及节点适配器，不连接生产环境。

## 130. 业务系统接入与发布前强制防护核验

### 130.1 登记和复核

业务负责人列出应用、智能体、接口或 MCP 工具，并为每条路由选定 autonomous 或 on_behalf_of。使用 Agent IAM 的 asset_sync.py 对照 OpenAPI、MCP 清单、Octop 工具和网关目录。先处理未映射资产，再登记必保范围、核实实际路由和独立防护证据。完成绑定复核后，由独立审批人按环境汇总完整计划，禁止直接把当前发现结果当作批准范围。

计划沿用 version 1 的 entries 数组。每条记录包含应用与智能体 UUID（app、agent）、scope、execution_mode、route_hash 和审批引用 reference。示例见 deploy/security/coverage-plan.example.json。计划必须列出本次检查涉及的全部工作负载与路由。相同应用和智能体下禁止重复 scope。工具校验引用格式，工单真实性和清单写权限由企业审批流程保障。

### 130.2 发版与回退

安装新版外部 release-hook.example.sh 时，设置 COVERAGE_CHECKER_DIR 指向受保护的 Agent IAM V5.22 connectors 目录，设置 COVERAGE_PLAN_DIR 指向本环境独立审批清单目录。按联合 ZIP 的完整小写 SHA-256 命名文件，后缀为 .json。新旧包的清单均需保留。预检读取两份清单并检查格式，健康检查按实际目标版本选择清单，回退也使用同一套外部核验程序。旧钩子须显式更新。

|检查对象|阻断条件|业务处置|
|---|---|---|
|应用与智能体|整组漏配、绑定失效、未复核、角色不匹配或撤权未同步|核对接入配置和 IAM 绑定，处理冲突并重新复核|
|代表用户执行|缺少关联员工，或实际模式偏离批准模式|核对员工关系和委托授权，禁止降级为自主执行|
|强制防护范围|未登记、超出批准清单、路由摘要漂移或节点证据不一致|暂停放流，重新登记、验证并独立审批|

执行 python3 coverage_watch.py inventory.json --required approved.json，退出码 0 表示本次核对通过，1 表示采集或配置异常，2 表示存在缺口。查看 release_blockers、gaps 和 unassigned 定位原因。此检查不替代执行时的在线 IAM 验证，也无法发现同时遗漏于批准清单与采集配置之外的业务系统。
