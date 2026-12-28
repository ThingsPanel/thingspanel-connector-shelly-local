# P045 验收（当前 1.0.3 技术候选）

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
