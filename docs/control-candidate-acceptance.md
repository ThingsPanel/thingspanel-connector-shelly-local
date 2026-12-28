# P045 控制升级候选（未发布）

Base: 正式已审批 1.0.1 `e6aac8b4d46e82d8143cecf37a305630733cabab`，现有仓库复用，未创建新插件仓库；此次在隔离工作树及草稿 PR #4 验证，正式镜像、版本、市场条目不变。

## 范围和依据
- TP-819-v2 《开发任务书.md》《任务清单.json》P045：`charger/shelly` 免费开关插座；`meter/shelly-1pm`、`meter/shelly-pro-3em` 免费采集；`charger/shelly-topac` 收费候选暂不处理。EM、EM1、PM1、3EM、i3/i4 输入、Add-On 温度等仅计量/输入型组件不开放写入；不实现车辆充电器、卷帘、配置变更、计数清零、广播/全通道、任意 RPC、定时器或 toggle。
- [Gen1 官方 HTTP API](https://shelly-api-docs.shelly.cloud/gen1/#shelly1-1pm-relay-0)：明确 `/relay/<channel>?turn=on|off`、`ison` 响应；真实状态独立 `/status`。候选 Gen1 型号名单为 SHSW-1、SHSW-PM、SHSW-25、SHPLG-S；卷帘模式拒绝。
- [Gen2 官方 Switch API](https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/Switch/)：只调用 `Switch.Set`，命令参数固定 ID 与 bool; ACK `was_on` 是旧状态，必须独立 `/rpc/Shelly.GetStatus` 确认该组件当前 `output`；SHA-256 HTTP Digest 认证要求见 [Authentication](https://shelly-api-docs.shelly.cloud/gen2/General/Authentication/)。仅任务范围内已知 Plus/Pro/Plug/Mini 开关型号明确列表，不开放 Gen4。
- 认证、出口 CIDR、固定 IP、本机授权局域网、绑定 MAC 和通道重新确认、请求超时、重定向禁止、写入不自动重试。若设备支持 HTTPS，应使用真实验证证书。HTTP 仅用于隔离可信授权网络。仅用户明确授权并确认负载安全才允许勾选每个绑定组件的 `control_enabled`，默认关闭；凭据沿原服务接入配置，不可在命令、模板或公开清单中携带。

## ThingsPanel 控制路径
1. 官方安装器 v1.4.10 `a2c8b50b8caea78b704056494ee2a0445151c03b` 实际后端 v1.4.9；community 后端正式源码 `333504939eac3723af937ed5e5171f3ecc3a0dc1`。`internal/service/command_data.go`、`internal/brokercontrol/plugin_owner.go`、`internal/adapter/mqttadapter/adapter.go`、`internal/uplink/response.go` 确认 MQTT method/params, per-device subscription and result 0/1 response. 使用官方 Kit `service-go` / pinned SDK 1.1.0 (`fa39f24ea7bdcbe781029ec515713e7804250134`) 认证获取服务绑定清单，实际平台 device_number 与发现 MAC 哈希分开。
2. 不实现 SDK `POST /api/v1/device/command`：精确 SDK `fa39f24` 本地无设备测试证明缺少或无效 Authorization 仍会进入 handler 并返回 HTTP 200。保持当前 HTTP command 501（不提供该能力）。
3. 只对明确启用且激活、租户与凭据匹配的绑定设备 MQTT 连接订阅 `plugin/shelly-local/devices/command/<actual_device_number>/+`；不是全局监听。命令格式只接受 `{"method":"set_power","params":{"value":true}}` 或 false（布尔）。每条下发前重新用 SDK runtime token 拉取服务授权绑定记录，确认 ID、实际号码、tenant、token、设备配置/opt-in 唯一且一致。丢弃 retained、非法、重复消息。无命令排队或自动重放；同源控制互斥，取消与解绑、配置更新、鉴权失效关联。若无法确认动作或读回则不回成功；有可用连接时负 ACK `{"result":1,"errcode":"control_unconfirmed"}`，成功仅 `devices/command/response/<messageID>` `{"result":0}`。
4. 回执和遥测不同：不以命令内容、ACK 旧状态冒充测量值；正常采集轮询在控制后重新读取设备状态并报告真实观测时间和 `output`。参数错误、未知控制、设备身份更换、不安全模式、不在授权的 CIDR/型号范围均 fail closed。

## 执行记录
- `GOPROXY=off go test -race -v ./...`、`GOPROXY=off go vet ./...`、`GOPROXY=off go build ./...`：本机模拟测试 PASS。
- `TestControlCandidateIndependentReadback`：6 个 Gen1/2/3 合成示例、开/关、通道、独立状态读回。
- `TestControlCandidateFailureNoReplay`：HTTP 503、缺/错类型 ACK、错误字段、超时、读回不符、ACK 不符、设备身份变化、未开启认证、缺状态、重复 ACK，失败不重试。
- `TestControlCandidateScopeAndOptIn`：收费 TopAC、EM/PM 计量、不匹配 MAC、超型号通道、未明确授权拒绝。
- `TestStrictSwitchCommand`：非法键、数字/字符串代替布尔、重复键、越权设备 ID、其他方法均拒绝。
- `TestScopedControlMQTTAndFreshAuthorization`：实际 loopback Mosquitto（合成 ACL）+ HTTP 模拟 ThingsPanel 授权服务 + Shelly Gen1 合成设备：实际设备编号、跨设备主题、遗留 retained、重复、无效参数、8 类实时授权变化、失败读回、重连、解绑；不执行真实设备命令。

## 实际原版平台验收记录（技术候选）
- [CI 52275722839 attempt 2](https://github.com/ThingsPanel/thingspanel-connector-shelly-local/actions/runs/52275722839) SUCCESS，精确 `f6f9047e88b85fe69841ba49e3b1a21fb5129bf6`；原版 TP 1.4.10 Linux AMD64，原官方签名目录与 Agent checksum 验证，候选用隔离测试目录、明确 CIDR、UID/GID 65534、最小权限。验收本机镜像 config SHA256 `0a4ce5ae088a2eeb2733e5c8752789138e419ca8e0ebfb0a629fee3c95ea06ac`，验收 artifact SHA256 `f28e7981c6ce4fb0ca33a0b819e433bff65b00e949a45f2a7664917c2e27e2ef`。该镜像为 CI 本机测试，不是 GHCR 发布镜像。
- 7 个现有 profile 真实租户发现、绑定、当前数据、历史、在线和解绑 PASS。Gen1 PM 关/开及 Gen2 Switch 关/开均通过真实平台原生命令 API、持久化设备回执、独立合成设备状态变化及新鲜平台当前/历史；其他 binding opt-out、跨租户、撤销 per-device opt-in 均被拒，合成设备写入数不变。没有直接伪造 MQTT ACK；合成设备 API 仅使用授权隔离 HTTP，未做实际设备 HTTPS 或物理负载测试。早期失败与修复见 `ci/v1410/README.md`，不抹去历史。

**验收状态：技术候选代码/模拟/实际 stock TP 1.4.10 合成控制闭环通过。** 1.0.2 包装候选的确切镜像及平台、双架构签名目录、真机、资源中心正式发版分别核验；正式上架前还须明确设备可控、仅监测型号和封面可用渠道。不能将候选标为正式发布或宣称全型号可控。
