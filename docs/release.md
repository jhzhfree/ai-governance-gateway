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

若重启或健康检查失败，切回原目录，重启并再次检查。首次安装失败时移除 current 并调用 stop。回退本身失败时保持摘流，按上次批准的制品重新执行 activate。数据库、密钥与业务副作用不会自动回滚，必须使用兼容版本或独立恢复流程。进程被强制终止后需核对 current、服务实际版本和审计日志。工具不自动清理旧目录。多节点环境须逐台摘流验证，不应将单机目录切换视为集群原子发布。
