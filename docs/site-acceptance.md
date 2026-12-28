# 五平台网站验收清单

适用于 V5.35 候选版本。按业务任务串联验证，每轮保存分支提交号、环境、时间、请求编号、审核决定和脱敏结果。Octop 与 AI-Tagent 指同一平台。下表列出验收条件，实际执行范围见本轮报告。

| 设计目标 | 验收操作与判定 | 自动化入口 | 上线前仍需的证据 |
| --- | --- | --- | --- |
| 明确自主与代表用户执行 | 对同一工具分别以 Agent 身份、用户委托发起任务。核查主体、应用和委托范围。撤销授权后再次执行应拒绝 | agent-iam/tests/run-keycloak-proxy.sh、Octop/tests/unit/test_governed_operations.py | 目标企业 IdP 账号停用、跨租户隔离及在途任务行为 |
| 业务 API 与 MCP | 从草稿导入接口，拒绝敏感字段。工具发布前核对强制登记清单，验证未登记与越权调用不能执行 | eac 的 make standard-mobile-test、IAM 的 MCP 目录与覆盖范围测试 | 真实业务系统关闭直连旁路、外部凭证轮换、实际工具版本清单 |
| 模型与数据保护 | 对允许及禁止内容验证护栏、预算和调用账本。检查跨项目不可见、已撤权知识源不可用 | 网关 scripts/verify.sh、AKB AgentSourceIT、ai-service 检索测试 | 实际模型脱敏样本及误报复核，外部检索索引权限一致性 |
| 审批与事件 | 验证过期、撤回、重复提交、审批后撤权，回执丢失时按原请求键核对业务结果 | EAC 移动测试、TestLostReceiptRecovery | 目标工单系统确认无重复写入，告警送达和值班签收 |
| 运营排查 | 按项目查看失败分组，打开最近样本，比对调用、预算和上游状态 | 网关 runtime_test.go、console.spec.ts | 现场观察数据库查询耗时和高峰数据量 |

## 复跑网站入口

在五仓库的公共父目录执行。先按各工程锁文件安装依赖并构建网关、AKB、EAC、Octop 的前端生产包，安装网关 web 的开发依赖和 Playwright Chromium。构建路径以脚本内的 root 映射为准。

```sh
mkdir -p /tmp/site-evidence
SITE_EVIDENCE=/tmp/site-evidence node ai-governance-gateway/web/scripts/check-site-entry.mjs
```

可通过 PLAYWRIGHT_CHROMIUM_EXECUTABLE 指定已有 Chromium。脚本只提供本地静态文件，模拟入口 API，检查 1366、390、320 像素宽度。不要把入口截图当作已登录业务操作的证明。IAM 控制台在 agent-iam 目录运行 bash deploy/verify-console.sh ../ai-governance-gateway。网关在专用 PostgreSQL 上设置 AIGW_VERIFY_WEB=1，运行 bash scripts/verify.sh。接入 LiteLLM 合同测试时另设 LITELLM_LAB_PYTHON。

## 放行判断

将模拟、真实服务、跳过、失败分栏记录。若身份在线校验、强制范围覆盖、审批撤销、数据权限或业务去重缺少目标环境证据，保持待验收。AKB 当前允许 DRAFT 与 UNCERTAIN 参与召回，仍受权限标签过滤。仅允许已发布知识进入回答的业务须额外验证发布状态约束。

## 本轮配套工程验证记录

| 配套工程 | 验证通过 | 证据边界 |
| --- | --- | --- |
| Octop 25fb668e | 243 个文件共 1276 项前端测试、4 项治理插件测试 | 纯函数测试隔离了 PDF 渲染依赖。入口测试没有执行真实租户的完整任务 |
| AKB 54f3217 | Java 49 项单元、3 项集成，AI 服务连接 Neo4j 后 84 项通过。真实后端登录并刷新后页面宽度分别为 1366、390、320 | 修复前 390 像素视口被撑至 676 像素。外部模型和外部检索集群未验收 |
| Agent IAM 6d43d64 | 控制台 6 组检查。另以真实 Keycloak、IAM、网关和 EAC 验证委托与撤权 | AD 为测试数据。企业身份源仍需现场验证 |
| EAC af078cf | Go 竞态套件 83 项通过，移动端 8 组通过。企业版 SDK 和控制台通过，50 次相同写入只触发一次业务调用 | Go 套件内 7 项跳过，其中 SDK 另行验证。OpenBao、队列选举、Prometheus、集群静默、分布式节点、容量子进程未覆盖 |

网关集成复跑使用独立 PostgreSQL、LiteLLM 合同环境和 Chromium。共 249 个顶层测试通过，无跳过，其中两个浏览器套件分别通过 19 项主流程和 1 项本地账号流程。主脚本构建体积超过 500 KB，后续评估按页面拆包和首屏加载耗时。

## 五工程视觉规范

网关 web/src/suite.css 和 web/src/suite.ts 维护共享样式和平台切换逻辑。每个工程提交本地副本，单仓库构建无须访问其他仓库。五仓库同级检出时从网关根目录执行以下命令。默认只校验一致性，明确传入 --write 才覆盖其他工程的 suite.css 和 suite.ts。

```sh
node web/scripts/sync-suite.mjs --write
node web/scripts/sync-suite.mjs
```

- 使用深蓝导航、青色主操作、浅灰蓝工作区和白色卡片。保留各产品标识及原有错误、警告与成功语义。表单控件推荐 8px 圆角，内容面板 12px，独立登录卡片 20px。
- 键盘操作需要可见焦点。窄屏保持登录和语言切换可达。表格及导航的局部滚动不能撑宽整页。
- Octop 无已保存偏好时使用内置 teal。显式调色板和深色模式仍由应用控制。AKB 保留原有暗色工作区配色。IAM 的外部 Keycloak 登录页由身份源管理。
- 入口脚本覆盖网关组织登录链接、AKB 普通与管理员切换、EAC 语言与本地表单、Octop 找回密码入口。IAM 的 shell-console.mjs 单独加载控制台，使用模拟身份和只读数据，检查语言、导航和三种宽度。

## 部署跨平台切换器

五个控制台均支持构建变量 VITE_SUITE_LINKS。在各自的前端构建环境中设置同一份 JSON，替换为企业批准的入口地址，再按原流程构建和发布。已发布的静态包不会读取服务进程后设的环境变量。没有配置时保留单平台布局。

```sh
export VITE_SUITE_LINKS='{"gateway":"https://gateway.example.com/","iam":"https://iam.example.com/","octop":"https://agents.example.com/console/","eac":"https://eac.example.com/","akb":"https://kb.example.com/"}'
npm run build
```

只配置实际启用的平台。上例域名仅用于说明。允许 HTTPS 地址及部署子路径，不允许用户名、密码、查询参数和片段。未知平台和无效条目自动忽略。配置进入公开静态资源，请勿填写秘密、内部令牌或带用户信息的路径。部署方须核对目标域名、重定向和访问权限。

登录后从网关、IAM、EAC、AKB 顶栏或 Octop 侧栏账户旁的九宫格按钮进入。列表排除当前平台，只有当前平台时隐藏按钮。用户可核对目标主机，链接在独立标签打开并设置 noopener 和 noreferrer。切换器不复制登录态、项目、租户和任务委托。目标平台仍须自行鉴权，浏览器已有的目标站点会话仍按其 Cookie 和身份源策略生效。

验收时分别检查无配置、单个平台、错误地址、完整配置和受限账号。验证新标签页的地址、目标站点登录及拒绝行为，随后返回原页检查表单和当前项目未变。IAM 的 tests/shell-console.mjs 使用保留示例域名，验证三种宽度、中英文、关闭与焦点恢复、链接隔离和无效配置过滤，不会访问外部站点。

复跑切换器断言时，先按上述五个示例域名构建隔离测试包。网关浏览器套件另设 AIGW_TEST_SUITE_LINKS=1，检查移动端和桌面的四个链接、IAM 示例地址与焦点。EAC 企业版启动后执行 EAC_TEST_SUITE_LINKS=1 make enterprise-ui-test。上述两个测试开关仅用于完整示例清单，不能用于判断生产部署是否应开放所有入口。
