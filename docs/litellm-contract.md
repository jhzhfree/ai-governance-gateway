# LiteLLM 协议验证

本试验只运行在开发测试机。网关发布包不包含 LiteLLM 及其依赖，生产网关也不会通过本试验转发流量。SDK 来源是 PyPI litellm 1.115.0，未核对其与指定 GitHub 分叉提交的对应关系。运行前依组织流程审查依赖及许可证。以下命令使用一次性 Python 3.12 环境，另需仓库固定版本 Go 和独立 PostgreSQL 测试库。

```sh
python3 -m venv /tmp/aigw-llm-lab
/tmp/aigw-llm-lab/bin/python -m pip install --only-binary=:all: -r scripts/litellm-lab-requirements.txt
export LITELLM_LAB_PYTHON=/tmp/aigw-llm-lab/bin/python
# TEST_DATABASE_URL 由测试环境注入。禁止使用业务数据库。
go test -tags litellm_lab -race -count=1 -run '^TestLiteLLMContract$' -v ./internal/gateway
```

## 验证方法

1. Go 测试以临时目录和独立环境启动 Python。SDK 端仅接受本机随机端口的合成 OpenAI 接口，使用测试密钥，不加载真实供应商配置。关闭遥测和自动重试，使用本地成本表。严禁传入客户数据，建议由测试环境额外限制网络出口。
2. 各执行一次普通 JSON、流式 SSE 和 429。模拟端检查路径、模型名称、凭据、最大输出和流式用量参数。每种情形必须仅有一次供应商请求。
3. 用 SDK 序列化的普通及流式响应驱动 Go 网关的本地 TLS 供应商样例，另模拟返回 429。网关使用测试授权、限流和熔断，执行记录和账本使用 PostgreSQL 临时 schema。校验别名、最终用量、SSE 结束及未知计费冻结。
4. 100 个并发请求回放同一组 SSE 事件。每次按输入 3、输出 2 和测试费率结算 14 微元。含一次普通请求，组织与项目各累计已花费 1414 微元。429 请求的预占 288 微元继续保留，等待对账。此处为处理结果未知时的保守策略，不能据此推断厂商实际计费。

## 进入生产前的门槛

试验不等于 LiteLLM Proxy 或 Router 的持续并发测试。未验证真实供应商、跨节点取消、原生重试、模型候选限制、工具调用、数据驻留和断流清算。未来适配服务必须仅接受受信内部请求，沿用 Go 准入与权威账本，拒绝未经批准的模型、区域及能力切换。客户端收到首个内容后禁止自动重放。若不能逐次核对实际尝试和费用，维持原生直连路径。
