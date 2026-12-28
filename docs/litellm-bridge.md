# 本机 LiteLLM 适配服务

默认关闭。仅支持 [静态模型登记](mainland-providers.md)，每项必须填写 account_ref、deployment_id、response_mode，不能同时启用 --approved-providers。清单摘要用于检测版本差异，不能代替审批。由运维将已审核文件只读挂载至两个进程。

## 部署

在 Linux 上使用 Python 3.12。先核验候选包摘要，设置 RELEASE 为解压目录。由管理员准备依赖，再以专用非 root 服务用户运行两个进程。将运行目录所有权交给该用户并禁止其他用户进入。同一 UID 的进程共享信任边界。

```sh
python3.12 -m venv /opt/aigw-sdk
/opt/aigw-sdk/bin/python -m pip install --only-binary=:all: -r "$RELEASE/ops/litellm-lab-requirements.txt"
/opt/aigw-sdk/bin/python -m pip check
install -d -m 700 -o aigw /run/aigw
```

仅向适配服务按需注入 AIGW_ALIYUN_API_KEY、AIGW_VOLCENGINE_API_KEY、AIGW_ZHIPU_API_KEY。使用干净环境，禁用调试日志，出站仅放行已审核供应商。以服务用户执行

```sh
/opt/aigw-sdk/bin/python -I "$RELEASE/ops/litellm_bridge.py" /run/aigw/sdk.sock /etc/aigw/providers.json
```

在网关原启动参数中配置 `--providers /etc/aigw/providers.json --litellm-socket /run/aigw/sdk.sock`。保留原身份验证与策略配置。两个进程必须读取完全相同的文件，换行差异也会导致拒绝。

## 验收和回滚

1. 用受限测试账户分别验证允许的 JSON 和 SSE，逐笔对账。停止适配服务后确认拒绝请求且网关无供应商直连。核实日志没有凭据及请求正文。
2. 清单变更前停止接收新流量，等待在途请求结束，停止两个服务。确认无监听进程后才可清理遗留套接字。更新清单后先启动适配服务，再启动网关并重做验收。
3. 回滚时恢复前一组已审核的程序、依赖和清单。若恢复原生路径，需重新批准网关出站及凭据配置，移除套接字参数。逐笔核对未决用量，避免重复发送。

包内含脚本与依赖清单。实验室仅使用模拟上游，生产启用前仍需完成供应链与许可审查、真实供应商兼容性和负载测试。
