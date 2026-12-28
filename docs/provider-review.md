# 供应商路由切换与独立签名复核

适用于数据库路由的 PUT /api/v1/providers。默认关闭。签名复核约束整份配置发布，覆盖初次上线、改价、增加、移除和回退。发布者使用已配置的管理身份，复核人独立保管 Ed25519 私钥。网关验证两种凭据，人员分离依靠企业密钥托管和权限分配。不能授权发布者读取复核私钥、修改网关启动参数、公钥或直接写配置数据库。

## 启用

在所有可写网关节点同时配置以下三个参数。升级期间先阻断旧节点的发布入口。公钥是 X.509 SubjectPublicKeyInfo 格式的 PEM 文件，进程启动时加载。目录和公钥均为绝对路径，网关只读。scope 为部署唯一标识，不能在测试和生产间复用。数据库恢复至历史版本后必须更换 scope，防止重用旧批件。

```sh
--provider-review-scope cn-prod \
--provider-review-key /etc/aigw/reviewer.pem \
--provider-review-dir /etc/aigw/reviews
```

支持同时启用 --approved-providers。主机清单仍限制可用路由，签名不能放宽清单。静态和模拟模式不接受签名复核参数。签名不覆盖独立凭证轮换、项目授权和数据库外修改，仍需分别限制。原有 approval_required 字段只表示主机清单限制。

## 签发和执行

1. 发布者读取 GET /api/v1/providers，记录当前 revision 和原 configuration。复核人独立读回变更工单，对照原配置核查全部目标模型、供应商、账户、部署、响应模式、价格、驻留凭据、授权及预算。确认切换影响的项目和密钥。文件仅放 configuration 对象，不包含密钥。新供应商使用自己的模型标识，须另外授权并显式调整业务端调用，禁止自动重放在途请求。
2. 在独立的复核环境准备批件。下例基于当前版本 7，首次发布使用 0。使用独立工作目录。准备工具拒绝覆盖同名批件及重复字段，默认有效期 30 分钟。有效期由签名人承诺，工具限制为 1 至 1440 分钟。网关验证到期时间，不限制外部签发工具设定的最长时限。

```sh
umask 077
python3 /opt/aigw/scripts/prepare-provider-review.py target.json \
  --scope cn-prod --revision 7 --ticket CHG-42 --minutes 30
# 签名前逐项复核 7.review 的首行及完整配置
openssl pkeyutl -sign -inkey signer.pem -rawin -in 7.review -out 7.review.sig
openssl pkeyutl -verify -pubin -inkey reviewer.pem -rawin -in 7.review -sigfile 7.review.sig
```

3. 仅将 7.review 和 7.review.sig 放入各节点的复核目录。签名覆盖首行和全部 JSON 原始字节。发布者通过原接口提交 expected_revision 为 7 和完整 configuration。服务端比较解码后的配置，模型数组顺序必须一致。在发布事务内锁定版本并串行核查凭证及到期时间。批件缺失、过期或不匹配返回 400，已使用的有效批件再次发布同一旧版本返回 409。批件过期不会下线已生效版本。需要撤回时先暂停发布，等待已开始的发布完成，再移除所有节点的批件并核对版本。
4. 确认版本为 8。检查 provider_configuration_events 中的发布人、配置摘要与快照。按版本和 configuration_sha256 关联提交后的 provider_review_applied 日志，归档批件、签名和公钥。reviewer_sha256 是原始 Ed25519 公钥字节的摘要。日志为尽力记录，签名证据需要独立留存。使用受限测试密钥核对目标路由、计费与旧路由拒绝行为。
5. 如需回退，以当前版本 8 和原完整配置重新签发，成功后版本为 9。先检查原驻留证据是否仍有效、模型是否仍获主机批准以及凭证是否可用。同步恢复调用端及项目授权。禁止手工降低数据库版本或绕过复核。已派发的请求按原路由处理，未决用量逐笔核查。
