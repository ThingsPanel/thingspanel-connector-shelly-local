# T220：Shelly Plus Add-on 外置温度（1.0.4）

TP-819-v2 原任务 `tempsensor/shelly` 免费，复用 P045，不创建独立插件仓库，也不提交设备模板 GitHub PR。P045 1.0.4 正式签名目录 v110/catalog 1.6.6 已公开，默认目录安装通过原版平台合成验收。原1.0.3监测、授权继电器和 T030 输入事件能力不变；1.0.3 本身不支持外置温度。资源中心版本以实际审批为准。复用前期候选 `c2d54b987f55e32c28352e0dcaf037b1a0a45689` ，只解决相同文件上的认证分支和合成服务端口合并，以及新的显式温度/输入事件互斥。在专用租户接入点配置温度模式：

```json
{"base_url":"http://192.0.2.10","username":"admin","temperature_addon":true,"interval_seconds":30,"timeout_seconds":8}
```

真实操作由已授权站点所有者填入已配置的 Digest 密码；此只是不可直接使用的示例，不含凭据。要求 `SHELLY_ALLOWED_CIDRS` 精确网段；优先有效证书 HTTPS，HTTP 仅受信隔离 LAN。已授权、配置好的探头才可采集；不会变更厂商配置/密码/探头，不扫描、不写开关、不配置 webhook。设备协议配置不可混入 `control_enabled:true` 或 `input_events_enabled:true`。默认 `temperature_addon:false`，旧接入点与设备 ID 不变。

## 真实支持范围

- [Shelly Sensor Add-On](https://shelly-api-docs.shelly.cloud/gen2/Addons/ShellySensorAddon/) 外置组件槽 100–199，DS18B20/DHT22 温度；其他添加器、湿度、内部板温、探头地址管理不在此次范围。
- 宿主限 Gen2 EU 的 [Plus 1](https://kb.shelly.cloud/knowledge-base/shelly-plus-1) SNSW-001X16EU、[Plus 1PM](https://kb.shelly.cloud/knowledge-base/shelly-plus-1pm) SNSW-001P16EU、[Plus 2PM](https://kb.shelly.cloud/knowledge-base/shelly-plus-2pm) SNSW-002P16EU；厂商还列其他宿主，不能据此推断本次真实兼容，仍未验收。
- [Temperature](https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/Temperature/) 独立 `id`, `tC`, `tF`, `errors`，按实际聚合 `Shelly.GetStatus` 中外置组件读取。通过 `GET /shelly` 核实型号/代际/ID/MAC/启用鉴权与 realm，真实 SHA-256 Digest 401 challenge 后读出带对应 MAC 的受保护聚合状态；未认证不采。
- `temperature_c` 摄氏 °C、`temperature_f` 华氏 °F；两者必须是真实数值、有限且换算误差 ≤0.25°F；负数和零可用，缺失、null、读错、ID 错误或不一致、不合理范围不上传。不推导缺失值。设备报告值可能已含设备设置的偏移，不宣称校准后真实环境值。按 [DS18B20 公开数据手册](https://www.analog.com/media/en/technical-documentation/data-sheets/DS18B20.pdf#page=6) 复位寄存器 +85°C 与实际值不可区分，保守抑制所有 85°C，包括真实温度；范围限 [-55,125]，不是安全监测/报警或真机绝对精度保证。
- `MAC/temperature:n` 为逻辑槽位身份，换探头/重新映射须物主核实，不能视同探头序列。宿主可另用原监测和按型号明确授权的原继电器控制模式；独立探头模式无写入或输入事件。OEM 温度 webhook `temperature.change`、`temperature.measurement` 属另行配置和授权的通知，正常周期实测无需 webhook，本候选不声称提供该路径或配置命令，也不伪造事件。

## 验收与发布缺项

已通过本地全仓 Go race/vet/build、三确切 Gen2 EU 宿主合成 HTTP/Digest fixture、温度与原 relay/input 授权隔离回归。实际 [官方原版 ThingsPanel 1.4.10 Linux AMD64 源码候选验收](https://github.com/ThingsPanel/thingspanel-connector-shelly-local/actions/runs/52346922834) 在精确 `766880f08cfe893dc4c604c88c978742efcd68c9`、attempt1、job161904323891 成功。实际 sanitized artifact18072836506 压缩摘要 `sha256:3bd543208d7cd27e624880716ca250e6555286be849b094773cd598b674cacc7`、acceptance SHA256 `4cf6293551331891eafbdd8b6273f646083a8449b0bb87a3db212bf0e75e4eb2`；机器核实 26 个固定门 × 3 宿主。该次使用隔离测试信任与临时镜像 `sha256:9a3d4c7b9a395c35a0895ed9329117b76d7f05a97195ea61bca756495ac9fedd`（非公开1.0.4镜像；1.0.3版本标记）。

- 三宿主各六个外置槽位真实租户发现、批量/分页/详情、独立身份绑定，共18绑定；各两个有效负温/零值现值、历史、在线，共6有效；另12空/读错/85°C/单位/组件ID错误无遥测且不冒充在线。每宿主实际独立轮询、未登记访问不达上游、已登记错误Digest挑战及拒绝、默认模式排除外置、跨租户拒绝、解绑和零上游变更尝试均通过。
- 探头的三条误发的原生命令均实际以关联 durable 终态 `failed/device_ack_timeout` 结束，独立上游变更尝试与写入均0。不是立即权限拒绝、不是已执行控制、没有伪造设备成功回执。
- 原 11 类监测全链路（含解绑）、4 原生开/关命令和拒绝门、T030 输入状态、事件实际持久化/去重/撤销及零输入写入等回归通过；历史事件浏览 API/UI仍未提供。先前两次用例失败保留（未登记 access 前置、错误设备选择器分页类型），未作为此次成功证据。
- 精确 1.0.4 双架构候选镜像已实际拉取核对，Linux AMD64 与 ARM64 的 ELF/P045 first-party/third-party 许可文件均验证；[精确候选镜像原版平台验收](https://github.com/ThingsPanel/thingspanel-connector-shelly-local/actions/runs/52350905343) 及最终 [公开正式签名默认目录原版验收](https://github.com/ThingsPanel/thingspanel-installer/actions/runs/52363203727) 均成功。后者使用未修改 stock v1.4.10 默认签名信任和公开 on-demand 安装归档，实际启用1.0.4；三宿主各26项固定门、原11监测/4命令及T030事件全回归、三误发探头命令关联实际终态 `failed/device_ack_timeout` 且独立上游变更尝试为0。此状态并非明确权限拒绝或执行成功。没有实际探头、真机控制或 ARM64 实际平台验收，不宣称实机认证。

T220 现有私有 native model/中文内容/300×140 封面不等于设备模板包；共同 stock 原生 provider/portable service-binding 缺口未解，必须经正常租户原生导出、独立租户导入重复幂等、实际 source_template_id 和授权封面 URL 后再提交资源中心。此模板不发布到 GitHub。
