# 业务系统接入 Go 推理 SDK

V5.35 开发阶段。适用于使用项目密钥、允许将同一文本发送至两个已批准模型的服务端应用。默认网关行为不变。业务方在可信配置中固定一个 HTTPS 网关和一对模型标识，禁止直接使用终端用户输入决定网关或备用模型。备用标识传空字符串即可关闭切换。

## 接入前核对

1. 在数据分级、合同、驻留、模型能力和预算上同时审查两个目标。若使用动态配置，建议启用[独立签名复核](provider-review.md)。两条路由需分别登记，项目和密钥均须授权。备用模型可能有不同的价格、上下文和输出格式。
2. 确认反向代理不会重试 POST、伪造网关错误、改写请求编号或缓存拒绝响应。部署前核对 TLS 根证书。使用同一网关、同一项目密钥和同一请求上下文。SDK 直接连接指定入口，不读取 HTTP 代理环境变量。
3. 本 SDK 支持文本 Chat Completions 的 JSON 与 SSE，不生成设备证明，不处理 Agent 委托令牌。需要这些身份凭据的业务必须保留原验证链，禁止借此绕过设备或 Agent 策略。

## Go 示例

在使用该模块的服务中导入 github.com/jhzhfree/ai-governance-gateway/sdk/inference。客户端可复用。服务启动时从受控配置读取 origin 和模型标识，调用时从密钥管理服务注入项目密钥。

```go
client, err := inference.New(origin, primary, alternate, nil)
if err != nil {
    return err
}
ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
defer cancel()
resp, trace, err := client.Complete(ctx, key, inference.Chat{
    MaxTokens: 256,
    Messages: []inference.Message{{Role: "user", Content: question}},
})
// 仅记录关联编号和模型。不得输出请求、响应对象或密钥。
log.Printf("primary_id=%s alternate_id=%s model=%s",
    trace.PrimaryID, trace.AlternateID, trace.RequestedModel)
if err != nil {
    return err
}
defer resp.Body.Close()
if resp.StatusCode != http.StatusOK {
    return fmt.Errorf("gateway HTTP %d", resp.StatusCode)
}
_, err = io.Copy(output, resp.Body)
return err
```

Stream 设为 true 可读取 SSE。示例仅转发字节，业务方应按协议检查结束标记。读取结束前保持上下文有效。每次 HTTP 请求最多 125 秒，示例使用 90 秒整体时限覆盖两次尝试及读取。

## 切换与核账

只有主路由在派发前返回 HTTP 503、正整数 Retry-After、唯一 X-Request-ID 和匹配该编号的网关标准 supplier_circuit_open JSON 错误时，才向同一入口提交一次备用请求。代理改变错误格式时保留原响应。连接异常、上游错误、预算拒绝、身份失败、流式中断和备用路由故障均不发起下一次调用。不要在外层叠加自动重试。

主请求可能已消耗准入额度或留下内容审计。主路由熔断拒绝不会预留模型预算。备用请求独立走网关授权、策略、限流、熔断和预算校验。按备用模型的实际价格及用量核账。SDK 返回的 RequestedModel 表示最后尝试的模型，不能作为成功或计费证据。将两个请求编号关联到业务流水，服务端不会自动关联两条请求。出现未知结果时按账本核查，禁止盲目重发。
