# 业务接口目录采集和导入

在 Agent IAM 业务接入向导的工具边界步骤选择已有 API 或 MCP 权限。可尝试导入 [OpenAPI 订单示例](../deploy/security/catalog-openapi.example.json) 或 [MCP 工具示例](../deploy/security/catalog-mcp.example.json)。只支持固定 POST 或普通 MCP 工具和必填字符串枚举。导入时请勿提供真实凭证。

## 只读采集

由运维核实服务地址与证书，通过安全环境注入只读 MCP_CATALOG_TOKEN。使用独立的受限目录。以下命令只读取目录，不调用业务工具。

```sh
umask 077
python3 scripts/mcp_catalog.py https://erp.example.org/mcp --ca /run/ca.pem > catalog.tmp && mv catalog.tmp catalog.json
```

仅支持 MCP 2025-06-18 Streamable HTTP 的 JSON 响应。采集上限为 20 页、500 个工具、每页及最终文件各 1 MiB。工具输入模式可能含示例数据，请人工检查后再导入。采集使用的会话不传递给网关，网关仍要求直接支持 tools/call 的适配端点。

## 校验

运行 python3 -B scripts/test_mcp_catalog.py 在本机验证 TLS、会话头、分页与凭证拒绝。对导出草稿运行 go run ./cmd/register-tools < business-tools.json > bundle.json。核对 SEC_UPSTREAM_ 加权限别名所指向的密钥，仅在退出码为零时继续[受控部署](execution.md)。导入和采集不替代 IAM 在线校验、强制登记和独立证据复核。
