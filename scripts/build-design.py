"""Run from the parent of both repositories with python-docx and the original V1.0 Word file."""
import argparse
import docx,zipfile,re
from copy import deepcopy
from docx.oxml import OxmlElement
from docx.opc.constants import RELATIONSHIP_TYPE as RT
from docx.oxml.ns import qn
from docx.shared import Pt,RGBColor
from docx.enum.table import WD_CELL_VERTICAL_ALIGNMENT
from pathlib import Path
parser=argparse.ArgumentParser(description=__doc__)
parser.add_argument('original',type=Path)
parser.add_argument('output',type=Path)
args=parser.parse_args()
if args.output.exists():
 parser.error('Use a new output path')
src=args.original
d=docx.Document(src)
p=d.paragraphs
md=Path('ai-governance-gateway/docs/business-integration.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/governed-passages.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/route-controls.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/agent-chains.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/route-limits.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/policy-insights.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/design-alignment.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/application-groups.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/directory-lifecycle.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/directory-groups.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/organization.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/execution.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/workforce.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/workforce-policy.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/lifecycle-access.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/identity-events.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/disable-retry.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/workforce-mfa.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/management-mfa.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/directory-connector.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/group-connector.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/scheduled-sync.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/source-console.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/source-relations.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/coverage.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/asset-sync.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/asset-console.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/workflow-inventory.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/operations.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/route-graph.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/runtime-traces.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/incident-center.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/incident-response.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/risk-policy.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/alert-delivery.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/iam-receipt.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/revocations.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/security-overview.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/onboarding.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/releases.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/rollout.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/fleet.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/assets.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/connectors.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/profile.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/profile-history.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/role.md').read_text()
md+='\n\n'+Path('agent-iam/docs/zh-CN/certification.md').read_text()
md+='\n\n'+Path('ai-governance-gateway/docs/release.md').read_text()
for i,t in {
1:'详细软件设计方案（V5.35）｜备用模型与项目运营驾驶舱版',
3:'版本基线　原始设计 V1.0　｜　前版实现 V5.34　｜　本次评审 V5.35',
4:'文档状态：开发验证版，供架构、安全与业务负责人联合评审',
8:'阅读说明　前 22 章保留总体建设目标，按现有工程校正技术栈和接口。第 23 至 150 章说明本版业务流程、异常处置和验收证据。规划中的能力、部署拓扑和性能指标仍需独立验收。',
7:'评审摘要　员工、管理员和 Agent 使用独立身份域。第 77 至 150 章说明如何核对在线路由、外部资产和登记证据，追踪定时任务和 MCP 服务的配置变化，追溯审批、派发与业务回执，并复查异常事件、登记整改工单、隔离智能体、独立复核解除、调整风险阈值、核对 IAM 撤权审计、复查严重事件通知、在线核对隔离与撤权结果、双人审批、跨平台风险汇总和业务接入核查。生产放行还需要证明业务端禁止绕行、撤权及时、上游操作可追溯。',
41:'入口分为统一代理、独立检测 API 和启用护栏的模型网关。代理能阻止发往注册上游的调用。独立 API 只返回决定，应用必须执行决定。原图为目标拓扑，第 39 章列出当前实际覆盖。',
52:'本版支持文本检测。统一代理接收一条文本，模型、Agent 与 AKB 文本路由可附加动态规则。图像、音频、附件、跨轮上下文和批量检测属于规划。',
53:'启用模型护栏时检查聚合后的内容和推理文本。统一代理以非流式方式请求模型。动态路由词表仅在统一代理执行，不能据此推断模型直连入口已受相同策略约束。工具参数通过完整校验后才可派发。',
60:'已实现常见个人信息、凭证、注入模式和路由词表的文本检测。命中后阻断并记录原因码。NER、数据指纹、文档扫描和按字段脱敏为后续目标。下表为企业数据分级建议，尚需数据所有者确认。',
68:'MCP 路由面向已处理会话的适配器，发送 JSON-RPC tools/call，支持受限字符串枚举参数和文本结果。初始化、通知、取消及长连接治理待实现。EAC 工单使用独立 REST 适配器。',
73:'当前控制台提供审批复核、近期事件、七日趋势、路由开关、双人策略发布、输入长度模拟和 EAC 回执。调用链按近期决策号归组。外部告警和跨全部服务的分布式追踪待实现。',
76:'Go 护栏服务执行内置规则、权限与审批约束。可选 OPA 根据固定版本进一步拒绝调用，不能扩大本地授权。Agent IAM 提供在线授权，目标服务执行最终资源检查。D003 的原定选型已按此修订。',
79:'4.3 已实现的路由策略示例',
80:'{"operation":"propose","scope":"proxy:llm:chat","revision":2,"policy_version":"v2-example","input_limit":2048,"content_rules":{"terms":["项目蓝杉"]}}',
81:'管理员提交时同步校验，另一主体复核后在事务内发布。变更与回滚共用路由版本，草稿可撤销。历史模拟只比较字节数。通用 DSL、签名策略包、分批灰度和任意版本恢复仍属目标。',
82:'4.4 当前决策协议与目标扩展',
83:'当前租户、应用、主体与 Agent 来自证书映射和在线授权。调用方提交工具别名、执行号以及规定的输入。发起人与执行人关系、完整分布式追踪上下文仍需逐业务系统对接。',
84:'检测原因通过 reason 返回。代理响应与审计按 decision_id 关联。以下为简化示例，实际字段以 OpenAPI 为准。',
85:'{"decision_id":"example","policy_version":"v2-example","decision":"BLOCK","reason":"ROUTE_TERM","risk_score":100,"risk_level":"CRITICAL"}',
86:'主要决定为 ALLOW、BLOCK 和 APPROVAL。工单业务结果还需检查 RECEIPT 与 business_status。脱敏、隔离与受限执行是计划中的处理方式，客户端不得把未识别状态解释成成功。',
88:'下表为原始校准建议。当前 Go 实现依据工具动作、环境和敏感标记计算分数。写入和删除至少要求审批，生产删除直接拒绝。身份无效、无授权或内容硬拦截不能由较低风险分数覆盖。',
94:'当前审批记录可处于 pending、approved、rejected、cancelled 或 redeemed。到期按 expires 判断。申请默认十分钟，批准后的兑换窗口最长六十秒，且不超过原有效期。禁止申请人自审。并行会签和转交仍待设计。',
105:'当前由网关按预配置路径串行调用最多三个助手，入口授权覆盖整条链，目标凭证相互独立。网关不向下一跳转发用户凭证。动态委派与逐跳计算权限交集属于后续目标。',
109:'检测逻辑位于 Go 安全包，实例内运行内置规则和已发布路由规则。检测器 SPI、外部推理服务与独立健康检查属于目标设计。',
154:'16.2 Octop（AI-Tagent）任务执行上下文',
156:'上例为企业工作流适配目标。当前 Octop 使用 governed-operations 插件保留执行号并恢复已审批任务。调用端不得自行声明可信身份。同一平台使用 business_operation 接入已登记业务工具，见第 50 章。',
157:'16.3 MCP 注册元数据（规划示例）',
180:'业务应用 → 统一代理 → 已注册模型、工具或固定 Agent 链\n身份校验 → Agent IAM 与 Keycloak\n决策 → Go 内置约束与路由规则，按需调用 OPA\n审批和审计 → PostgreSQL\n业务执行 → EAC 和目标业务系统，或 AKB 授权检索',
183:'本版建议按已封闭的业务入口逐项试点。Go 服务负责本地判断，OPA 按需叠加，IAM 在线验证身份与作用域，业务系统保留最终授权。独立检测服务、多副本容灾与分批发布作为扩展设计。',
107:'当前实现采用 Go 网关与独立护栏进程，共用 internal/security。Agent IAM 由 Java 控制面与 Keycloak 协作，EAC 负责业务授权和执行。OPA 可作为附加约束。下表区分现有模块与后续规划。',
108:'ai-governance-gateway/\n  cmd/guardrails          安全 API 与迁移入口\n  internal/security       检测、审批、代理、回执\n  deploy/security         路由及权限样例\n  api/openapi/security.json\nagent-iam/                身份、在线校验与 SDK\neac/internal/pilot/       工具发布、执行与查单',
113:'9.2 核心数据模型与规划表',
114:'当前安全服务以 internal/security 下的 001、002 脚本与 internal/database/migrations/guardrails 下的 003 至 006 脚本为准。sec_route_control 按租户、应用及作用域保存停用状态、版本、文本上限、内容规则、上次有效值和待发布草稿。sec_approval 管理审批，sec_event 记录审计，sec_dispatch 对租户、主体和执行号强制唯一，sec_business_receipt 按执行决策号关联上游调用号和业务状态。下表其他逻辑模型按后续需求建设。',
120:'基础路径 /api/v1/security。安全代理采用 mTLS 与在线 IAM 校验，POST 请求携带 X-Security-Request: 1。已交付接口、鉴权和响应结构见 api/openapi/security.json。下表包含规划接口，仅凭表中路径不能判断服务已上线。',
121:'10.2 当前代理请求与回执',
122:'文本模型调用示例',
123:'{"tool_id":"chat","execution_id":"chat-01","text":"请总结维护计划"}',
124:'工单写入示例（第 24 章说明审批与查单）',
125:'{"tool_id":"ticket","execution_id":"job-01",\n "arguments":{"title":"maintenance"}}',
126:'已派发但首次响应丢失时的回执示例',
127:'{"decision":"RECEIPT","decision_id":"example",\n "execution_id":"job-01","business_status":"UNKNOWN",\n "invocation_id":""}',
135:'高风险执行前先将审批兑换、执行占位和审计落库。EAC 写入同时建立初始回执。业务执行与本地事务之间存在中断窗口，遇到不确定结果先查单。后续异步通知可采用事务 Outbox。',
144:'本版先部署 Go 护栏、PostgreSQL 和可选 OPA。业务联调另需 Agent IAM、Keycloak、Redis、EAC 与工单服务。各工程按独立配置部署，客户环境须规划独立数据库角色、证书、密钥交付及网络访问策略。',
153:'当前代理调用 Agent IAM 的 POST /api/v1/verify，校验资源 URI、方法、凭证、证明、应用和工具作用域。调用者在 TypeScript SDK 中使用面向代理的凭证，EAC 设备私钥由网关独立保管。授权失效时停止调用。已关联人员或已分组的绑定返回 assignment_version，组策略及分配版本共同约束审批兑换。',
161:'当前已交付文本代理、工具权限、独立审批、EAC 回执恢复、AKB 片段授权、路由管控与固定多跳委派。下一阶段以真实 OA 试点为先，完成业务权限映射、超时核账与轮换演练，再推进动态用户委派和 Octop 多步补偿。以下阶段表保留原目标用于排期。',
164:'本版验证路由停用和恢复后旧审批失效、在途结果拦截及跨段输出检测。业务验证主线为受管 Agent 经 Go 代理提交工单，独立审批后由 EAC 执行，连接中断后查单核实。内容检测、模型调用和知识检索需按各自的验收用例评估。',
184:'试点前由业务方确认账号可访问的数据范围、审批人与代理人、对账时限和补偿权限。平台团队确认外部 URL、证书轮换、审计留存和撤权响应目标。第 23 至 150 章给出验收方法。'
}.items():p[i].text=t
for i,v in enumerate(['实现或规划','Go · cmd/guardrails','Go · internal/security','规划独立检测进程','Go 对接可选 OPA','规则评分，行为基线待建设','Go 受控代理与 EAC 适配','Go + PostgreSQL','PostgreSQL，告警联动待完善','现有控制台，功能逐步接入']):d.tables[10].cell(i,2).text=v
import json
spec=json.loads(Path('ai-governance-gateway/api/openapi/security.json').read_text())
t=d.tables[12]
for row in list(t.rows)[1:]:t._tbl.remove(row._tr)
t.cell(0,0).text='已实现方法与路径'
labels={'/detect/input':'输入检查','/detect/output':'输出检查','/rag/check':'检索内容检查','/mcp/check-result':'工具结果检查','/mcp/authorize':'工具决策','/agent/authorize-action':'操作决策','/approvals':'申请审批','/execution-grants/redeem':'兑换授权','/approvals/{id}/approve':'批准','/approvals/{id}/reject':'拒绝','/approvals/{id}/cancel':'撤销','/approvals/{id}':'查询审批','/policies':'读取当前映射及版本','/audit/events':'最近一百条事件','/proxy':'代理调用或查单','/proxy/routes':'当前主体的可用路由','/audit/receipts':'近期回执','/proxy/controls':'查询、停用或恢复路由','/proxy/limits':'提交、复核、撤销或回滚策略','/audit/incidents':'近 24 小时租户安全事件','/audit/incidents/rule':'设置租户短时重复阈值','/audit/incidents/response':'隔离智能体或独立复核解除','/iam/inbox':'IAM 专用证书读取租户待审与临期数量','/iam/overview':'IAM 专用证书读取租户风险汇总','/iam/revocation':'IAM 专用证书核验隔离与回传撤权结果','/audit/incidents/link':'登记整改工单编号','/audit/traces/{decision_id}':'复核员代理运行轨迹与业务回执','/audit/trends':'七日事件趋势','/proxy/limits/preview':'模拟长度与查询发布历史'}
for path,ops in spec['paths'].items():
 a,b=t.add_row().cells
 a.text='/'.join(k.upper() for k in ops if k in ['get','post'])+' '+path
 b.text=labels[path]
for i,v in enumerate(['当前实现','注册表与双人发布的路由文本策略','证书映射、IAM 在线授权、工具和资源属性、检测结果','Go 内置与动态规则，附加可选 OPA 拒绝','代理在派发和交付前执行，业务系统核验实际资源权限']):d.tables[7].cell(i,1).text=v
d.tables[11].cell(0,0).text='目标逻辑表'
d.tables[20].cell(1,2).text='员工单点登录、应用分配、本人委托、在线校验与撤权'
d.tables[1].cell(2,0).text='Octop（AI-Tagent）'
d.tables[20].cell(4,2).text='AKB 受控片段查询与权限复查，入库扫描待建'
for cell,value in zip(d.tables[20].rows[3].cells,['Octop（AI-Tagent）','任务编排、执行身份与审批恢复','固定模式及工具别名，调用前在线授权，未知结果需核账']):cell.text=value
d.tables[23].cell(3,1).text='Go 本地决策与可选 OPA'
d.tables[23].cell(3,2).text='修订原选型，OPA 只增加约束，执行仍受本地校验'
d.tables[13].cell(0,0).text='建议错误分类，非强制响应体'
d.tables[4].cell(0,1).text='目标检测方法'
d.tables[8].cell(0,1).text='规划权重'
d.tables[14].cell(0,0).text='目标菜单'
for i,fields in [(20,['EAC','执行授权、审批及工单回执','受控设备 DPoP、幂等键及结果核查'])]:
 for c,v in zip(d.tables[i].add_row().cells,fields):c.text=v
for s in d.sections:
 for para in s.footer.paragraphs:
  for r in para.runs:
   if 'V1.0' in r.text:r.text=r.text.replace('V1.0','V5.35')
for title in re.findall(r'^## \d+\. (.+)$',md,re.M):
 node=deepcopy(p[31]._p);node.find('.//'+qn('w:t')).text=title;p[32]._p.addprevious(node)
def elem(tag,**attrs):
 x=OxmlElement('w:'+tag)
 for k,v in attrs.items():x.set(qn('w:'+k),v)
 return x
def table(rows):
 t=d.add_table(rows=0,cols=3);t.style=d.tables[10].style
 for i,row in enumerate(rows):
  tr=t.add_row()
  prop=tr._tr.get_or_add_trPr();prop.append(elem('cantSplit'))
  if not i:prop.append(elem('tblHeader'))
  for c,v in zip(tr.cells,row):
   c.vertical_alignment=WD_CELL_VERTICAL_ALIGNMENT.CENTER
   c._tc.get_or_add_tcPr().append(elem('shd',fill='144966' if not i else ('EAF3F6' if i%2 else 'F7FAFB')))
   par=c.paragraphs[0];par.paragraph_format.space_before=Pt(4);par.paragraph_format.space_after=Pt(4)
   r=par.add_run(v);r.font.size=Pt(10);r.bold=not i;r.font.color.rgb=RGBColor.from_string('FFFFFF' if not i else '163C50')
for block in md.strip().split('\n\n'):
 block=block.strip()
 if not block or block.startswith('# '):continue
 if block.startswith('## '):
  h=d.add_paragraph(block[3:],p[32].style);h.paragraph_format.page_break_before=True
 elif block.startswith('### '):d.add_paragraph(block[4:],p[45].style)
 elif shot:=re.fullmatch(r'!\[(.+?)\]\(((?:operations-(desktop|mobile|graph|history)|runtime-trace|incident-center|incident-response|risk-policy|alert-delivery|iam-receipt|revocations|security-overview|onboarding|releases|fleet|assets|connectors|profile|profile-history|role|role-review|impact|recheck|ledger|certification|cert-sync|separation)\.png)\)',block):
  par=d.add_paragraph()
  par.alignment=1
  par.paragraph_format.keep_with_next=True
  par.add_run().add_picture(str(Path('agent-iam/docs/zh-CN' if shot[3] or shot[2] in ('revocations.png','security-overview.png','onboarding.png','releases.png','fleet.png','assets.png','connectors.png','profile.png','profile-history.png','role.png','role-review.png','impact.png','recheck.png','ledger.png','certification.png','cert-sync.png','separation.png') else 'ai-governance-gateway/docs')/shot[2]),width=Pt(385 if shot[3]!='mobile' else 149))
  caption=d.add_paragraph(shot[1])
  caption.alignment=1
 elif block.startswith('|'):table([[v.strip() for v in row.strip('|').split('|')] for row in block.splitlines() if not row.startswith('|---')])
 elif block.startswith('```'):
  import json
  text=json.dumps(json.loads(block.splitlines()[1]),indent=2,ensure_ascii=False)
  para=d.add_paragraph(text,p[123].style);para.paragraph_format.keep_together=True
  para._p.get_or_add_pPr().append(elem('shd',fill='EDF4F8'))
 elif '](https://github.com/' in block:
  para=d.add_paragraph(style=p[107].style)
  offset=0
  for match in re.finditer(r'\[([^\]]+)\]\((https://github.com/[^)\s]+)\)',block):
   para.add_run(block[offset:match.start()])
   link=elem('hyperlink')
   link.set(qn('r:id'),para.part.relate_to(match[2],RT.HYPERLINK,is_external=True))
   run=para.add_run(match[1])
   run.font.color.rgb=RGBColor.from_string('145C91')
   run.underline=True
   link.append(run._r)
   para._p.append(link)
   offset=match.end()
  para.add_run(block[offset:])
 else:d.add_paragraph(block,p[107].style)
# Derive navigation from the final headings rather than the original abbreviated TOC.
heads=[par for par in d.paragraphs if re.match(r'^\d+\. ',par.text)]
assert [int(h.text.split('.')[0]) for h in heads]==list(range(1,151))
for index,(entry,heading) in enumerate(zip(d.paragraphs[10:10+len(heads)],heads),1):
 anchor='DesignChapter'+str(index)
 mark=str(8000+index)
 heading._p.insert(1,elem('bookmarkStart',id=mark,name=anchor))
 heading._p.append(elem('bookmarkEnd',id=mark))
 entry.clear()
 link=elem('hyperlink',anchor=anchor)
 run=entry.add_run(heading.text.split('. ',1)[1])
 run.font.color.rgb=RGBColor.from_string('155B77')
 link.append(run._r)
 entry._p.append(link)
d.core_properties.title='企业级 AI 安全护栏与 Agent 行为治理平台｜V5.35 备用模型与项目运营驾驶舱版'
out=args.output
d.save(out)
check=docx.Document(out)
print(len(check.paragraphs),len(check.tables),len(check.inline_shapes))
assert len(check.inline_shapes)==33 and len(check.tables)==131 and zipfile.ZipFile(out).testzip() is None

for entry,heading in zip(check.paragraphs[10:10+len(heads)],heads):
 assert ''.join(entry._p.xpath('.//w:hyperlink/w:r/w:t/text()'))==heading.text.split('. ',1)[1]
text=''.join(p.text for p in check.paragraphs)
assert '企业目录自动同步仍属规划' not in text and '当前没有终端用户交互式登录确认' not in text
