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
