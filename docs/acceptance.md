# P045 技术验收

当前正式版本 1.0.4；官方默认签名目录 plugin-connectors-v1.0.10 的原版平台验收 [CI 52363203727](https://github.com/ThingsPanel/thingspanel-installer/actions/runs/52363203727) 已通过（资源中心批准 1.0.4）。以下为同一正式镜像的附加模型专项及历史记录。

## Pro 4PM 专项验收（2026-12-31）

- 厂商明确 [Pro 4PM](https://shelly-api-docs.shelly.cloud/gen2/Devices/Gen2/ShellyPro4PM/) 为四个独立开关通道、四个计量通道；[设备标识及状态](https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/Shelly/) 中 Gen2 产品型号 SPSW-004PE16EU；[Switch](https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/Switch/) 的 Set 返回操作前状态，成功必须独立读取操作后的目标状态。无任意 RPC、计量写入、全通道控制或 Top AC 范围扩展。
- 原生产镜像 `sha256:c183a7bce6885a3298250aac09ad3d2a15a944e2fbe9d2fb68cf15d59d17e215`，AMD64 config `sha256:516108c882f4bd2e2ddb176871836a5ec2fcdd673220ed078327686ead6295ef`；实际 CI [52859518461](https://github.com/ThingsPanel/thingspanel-connector-shelly-local/actions/runs/52859518461) attempt1 SUCCESS，测试专用提交 `391ab4630d7eb11036d9c1053c9a3c5c113d2d8d`，未修改实际插件运行代码。原版 ThingsPanel 1.4.10/CE 1.4.9、官方未修改 Agent、隔离测试签名目录及真实安装 enabled（不是再次验证默认公开签名目录）。
- 12 个绑定全部经过真实租户发现、绑定、当前/历史值、在线与解绑；原 Gen1 PM、Gen2 Plus1PM 及 Pro 4PM 合成设备第 4 通道（switch:3）共 6 条真实平台原生命令 off/on 成功，并验证独立上游回读、fresh 当前/历史值。Pro 4PM 4 个通道各自独立状态/写计数，同一接入点同一合成设备第 1 通道（switch:0）未授权命令拒绝，通道 0–2 保持不变，绑定编号独立；第 1 通道的新鲜平台当前/历史数据与未改变状态一致。跨租户、撤权命令拒绝且无额外上游写入。保留 T030 输入/事件、T220 三款温度宿主 18 绑定及无上游写入回归。
- 实际验收 artifact 18286092198；ZIP SHA256 `554e65f23e75f76789c07cbdf285c76c09ac05cf4806febe8827059c1ffdfd4c`，acceptance.txt SHA256 `8bd1c04ffbf30fa4294e9f6400ddfbab20cc67bcf176b1da582777ba6d637e25`。这是 Linux AMD64 原版平台及合成厂商 API 专项，不是实物、电气安全或所有固件认证；实际四通道接线、固件和非关键负载授权须核对，控制始终默认关闭。

## 历史：1.0.3 技术候选阶段

| 阶段 | 状态 |
|---|---|
| 代码、配置、说明、候选安装 | 完成 |
| 离线模拟 | PASS，合成样本并非设备回包 |
| ThingsPanel 官方 v1.4.10 Linux AMD64 合成全生命周期及原生事件 | PASS：90de02ff / CI 52319221521 attempt1 |
| 1.0.3 最终镜像配置/签名目录 | 未构建、未验 |
| 实际 Shelly 设备和固件 | 待验 |
| 资源中心 | 正式仍为 1.0.2；1.0.3 未发布 |

历史初始监测测试（已由后续测试覆盖）：Go test 7 项（其中 10 种合成布局 subtests，并对每个支持的 model allowlist 字符串模拟相应家族布局，不等同于真机/确切产品固件验证）：Gen1 Basic 与真实 SHA256 Digest challenge 校验，错误算法/realm/qop 拒绝，TOPAC 未调用其 status，Gen1/Gen2 继电器及多通道，EM1 data 配对、3EM 按相方向计量、Wmin→kWh/Wh→kWh、真实零保留、null/error/MAC mismatch；设备身份绑定/解绑、generation、credential isolation、错误恢复、429 Retry-After；真实 SDK HTTP、mock management SDK POST Bearer identity，以及实际 loopback mosquitto wire MQTT QoS1 telemetry/status。go test -race、go vet、go build、amd64/arm64 二进制交叉编译。实际日志见 test-results.txt。

真实 v1.4.10 门槛：官方原版 Agent 签名目录、实际 install enabled、真实租户 API 每个模拟布局 device discovery/bind/current/history/online/unbind 校验。不能把 SDK mock、合成样本、health 或平台 API 安装成功冒充完整验收。

详见 [T030 合成验收和 stock 设备事件历史 API/UI 缺口](T030-input-readonly.md)。持久化通过不等于可浏览事件历史；真机未验。
