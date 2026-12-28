# 境内监控与指标抓取

网关支持 Prometheus 文本格式 0.0.4。`/metrics` 默认返回 404；部署时注入独立的 `AIGW_METRICS_TOKEN`（32～256 个可见 ASCII 字符，建议随机 32 字节的十六进制表示），重启后启用。密钥不能复用供应商凭据、项目密钥或用户令牌。轮换需更新网关环境和抓取端令牌文件后重启网关。令牌不进入指标与日志。

Prometheus、Grafana、持久盘和备份必须部署在中国大陆。程序提供被动抓取接口，不向公共监控服务发送数据。HTTPS 终止层只允许境内监控网络访问 `/metrics`，不记录 Authorization；如现有代理只转发 `/v1/`、`/api/`、`/auth/`，需要单独增加此路径。不要将指标端点直接暴露公网。TLS 校验保持开启。

在境内 Prometheus 配置（域名与证书按实际部署替换）：

```yaml
scrape_configs:
  - job_name: aigw
    scrape_interval: 15s
    scrape_timeout: 5s
    scheme: https
    metrics_path: /metrics
    static_configs:
      - targets: [gateway.example.cn]
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/secrets/aigw-token
    tls_config:
      ca_file: /etc/prometheus/certs/gateway-ca.pem
```

令牌文件限监控服务账号读取，不写入 Git。HTTPS 入口 `/metrics` 应原样转发至 `127.0.0.1:8080/metrics`，关闭缓存。即使凭据有效，也只支持 GET；无效或重复 Authorization 返回 401。此令牌拥有整个部署的聚合指标读取权，不绑定组织角色。

| 指标 | 含义 |
| --- | --- |
| `aigw_gateway_requests_total` | `/v1/` 网关响应计数，包含认证前拒绝 |
| `aigw_gateway_request_duration_seconds` | 从进入网关至处理结束的直方图；流式包含整个流生命周期 |
| `aigw_process_start_time_seconds` | 进程启动 Unix 时间，可识别重启 |

请求指标标签仅有固定的 `route=chat/models/other` 和 `status_class=2xx/3xx/4xx/5xx/other`。不加入动态路径、query、请求编号、组织、用户、模型、原文、令牌或 IP。管理 API、静态资源、健康检查和抓取自身不计入请求指标。进程启动前/首次请求前没有请求序列，不能把缺失当成零流量。

统计 HTTP 状态，不把已经发出 HTTP 200 后发生的 SSE 错误伪装成 HTTP 5xx；SSE 内部失败和供应商结算情况仍需调用账本/核查。耗时不代表首 token 延迟。指标不能替代预算账本、财务账单或审计证据。

常用 PromQL：

```promql
# 每秒网关请求
sum(rate(aigw_gateway_requests_total[5m]))

# 按接口分类的 P95（流式为完整响应时间）
histogram_quantile(0.95, sum by (route, le) (rate(aigw_gateway_request_duration_seconds_bucket[5m])))

# HTTP 服务端失败比例；低流量应另设最小请求阈值
sum(rate(aigw_gateway_requests_total{status_class="5xx"}[5m]))
/
sum(rate(aigw_gateway_requests_total[5m]))
```

持久历史由境内 Prometheus TSDB 保存，按容量配置保留周期（例如 30 天）和备份。计数为进程内累积值，重启归零；用 `rate`/`increase` 处理重启，不能直接跨实例相加累计值来生成财务报表。网关本地持久采样、成本报表、OTel 追踪与通知仍在交付计划中，当前实现未宣称这些能力已完成。

## 供应商熔断与恢复通知

网关提交共享熔断状态变更后，首次从放行转为暂停时在处理实例上增加 `aigw_supplier_circuit_transitions_total{event="opened"}`。单次探测成功恢复放行时增加同名计数器的 `event="recovered"`。重复拒绝、失败或取消的探测、过期回执不会重复通知。两个序列从零起步，重启后清零。计数器不含组织、项目、模型或路由标签。

1. 按上文配置认证，逐实例抓取，避免用轮询负载均衡地址混合不同进程的计数器。多集群共用 Prometheus 时，在各目标的 static_configs.labels 中设置唯一的 cluster 值。同一集群内的实例使用相同值。
2. 在源码目录检查规则，按需调整 job 名称及配套测试。将 `supplier.rules.yml` 复制到监控主机，将其路径加入 Prometheus 的 rule_files，执行配置检查后重载。测试文件无需部署。

```sh
cd deploy/monitoring  # 联合包使用 ops/monitoring
promtool check rules supplier.rules.yml
promtool test rules supplier.test.yml
```

3. 在现有境内 Alertmanager 按 cluster、job、alertname 分组，将 AIGWSupplierCircuitOpened 分配给值班组，AIGWSupplierCircuitRecovered 用作信息提示。对这两类事件建议关闭接收端的 send_resolved。告警按最近五分钟的增量聚合，窗口结束仅表示近期未观察到新事件。不同路由可能同时产生两种通知，请勿据此自动关闭工单或重放请求。
4. 查阅受控网关日志中的 `event=supplier_circuit_opened` 与 `event=supplier_circuit_recovered`。在同一数据库生命周期内用 route_sha256 关联同一版本的路由，以 generation 判断顺序。该摘要由完整路由键计算，不能跨版本关联。用项目「流量与核查」确认当前状态。对已撤销的路由应结合变更记录人工核对。

这是尽力通知。提交后进程退出、首次抓取前已发生变更、抓取中断或配置版本切换均可能造成事件缺失。应独立监控抓取可用性。禁止将计数器差值解释为当前熔断数量。回滚前先移除规则并重载监控配置，网关回退无需修改数据库。
