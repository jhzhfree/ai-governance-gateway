# 实例状态采集

按[发布指南](rollout.md)准备计划与实例目录，在仓库根目录运行以下命令。

```sh
python3 scripts/fleet_status.py /srv/releases plan.json /srv/fleet-public --watch
```

提前创建独立快照目录。每个应用、Agent、路由组合运行一个采集器。实例清单由运维维护，计划限 128 个节点。采集器只需读取计划、证书、指令和确认文件，无需 IAM_ADMIN_TOKEN。不要把控制器的配置目录挂到 IAM。

将快照目录只读挂载到 Agent IAM，配置 IAM_FLEET_DIR。文件以 0600 权限写入，需配置对应的文件身份。每轮结束后等待五秒，超过二十秒的样本不计入同步数。状态仅供运维核查，不作为授权依据。

运行 python3 -B scripts/test_fleet_status.py 测试异常状态。双实例验证沿用发布指南中的 scripts/test_rollout.py。
