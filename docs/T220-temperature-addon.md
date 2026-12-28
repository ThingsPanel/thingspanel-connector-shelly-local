# T220：Shelly Plus Add-on 外置温度（未发布私有增量候选）

TP-819-v2 原任务 `tempsensor/shelly` 免费，复用 P045，不创建独立插件仓库，也不提交设备模板 GitHub PR。正式 P045 1.0.3 main `966af439ef2a2d60f464b0505a347266948eee9d` 已发布，包含原监测、授权继电器和 T030 输入事件；此增量不混入正式版本，也不改变原控制/事件能力。复用前期候选 `c2d54b987f55e32c28352e0dcaf037b1a0a45689` ，只解决相同文件上的认证分支和合成服务端口合并，以及新的显式温度/输入事件互斥。在专用租户接入点配置温度模式：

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

本地仅合成 HTTP/Digest fixture：三宿主、外置范围、有效负温/零、空值及错误、鉴权/型号/身份/单位/85°C、发现绑定、温度与原 relay/input 互斥；全仓旧监测、原生命令授权本地回归和被动事件本地回归。无真实设备、无写入、无新 stock 1.4.10 CI、无新镜像、签名或市场提交。已有 1.0.1 原窄候选的 Plus1PM 平台历史验收不是本次新基线验收。发布必须单独评审、新版本有效元数据、真实 stock 1.4.10 全链路验证全部三宿主+原 11监测/4 命令/事件回归，并验收精确最终镜像和正式默认签名目录。

T220 现有私有 native model/中文内容/300×140 封面不等于设备模板包；共同 stock 原生 provider/portable service-binding 缺口未解，必须经正常租户原生导出、独立租户导入重复幂等、实际 source_template_id 和授权封面 URL 后再提交资源中心。此模板不发布到 GitHub。
