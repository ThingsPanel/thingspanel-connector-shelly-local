# ThingsPanel Shelly 本地组件监测、授权开关控制、输入事件与外置温度（1.0.4）

TP-819-v2 P045 免费插件，官方 Connector Kit service-go / SDK v1.1.0。Gen1 通过 `GET /shelly` 和 `GET /status`，Gen2+ 通过 `GET /shelly` 和 `GET /rpc/Shelly.GetStatus`，根据设备 MAC 与组件区分逻辑设备。支持多继电器、PM、EM/EM1 读数与三相电表监测；正式 1.0.2 已支持明确授权的继电器/插座开启与关闭。正式 1.0.3 在不改变既有控制范围的前提下增加四款确切 i3/i4 型号的输入监测及显式授权被动事件。**控制默认关闭，计量专用组件无写入。收费项目 Shelly Top AC 及未识别产品不支持接入**；不读取或复制 Top AC 专用实现，不修改设备 MQTT 配置。

通过 ThingsPanel 1.4.10 官方签名目录安装 1.0.4；保留监测、授权开关及输入事件能力，并支持下述明确型号的外置温度采集。具体型号、固件和目标架构需核对现场兼容性；[技术验证记录](docs/acceptance.md) 保留完整范围。**ThingsPanel 1.4.10 没有租户设备历史事件查询 API/UI；不声称可浏览历史事件。**

## 使用及网络边界

正式签名目录按需安装；运营方须明确填写 `SHELLY_ALLOWED_CIDRS`，仅允许获授权的设备/API 目标 CIDR，无默认值，禁止 IPv4/IPv6 `/0`、管理及云元数据网段。正式镜像以非 root（UID:GID 65534:65534）运行，绑定状态每 10 秒同步，与设备采集周期独立。

- 由有权限站点所有者提供已启用本地 HTTP API 的 Shelly 设备地址，只访问配置指定的设备，不扫描 LAN。
- `base_url` 仅 origin（例如 `http://192.0.2.10`），不要附带路径、查询、设备密码。授权用户名、密码在租户接入点单独填写；Gen1 HTTP Basic；Gen2+ 使用设备固定 admin 与 RFC7616 SHA-256 Digest qop=auth 401 challenge，拒绝 MD5、错误 realm 或认证降级。无认证设备可空密码；不自动猜密码、不修改设备授权设置。认证失败退避至少一分钟。
- 托管模式 **必须**由运营方设 `SHELLY_ALLOWED_CIDRS` 精确设备地址/授权网段；拒绝 0/0、link-local、multicast、unspecified，DNS 全地址校验并固定连接，禁用代理和重定向，标准 TLS 校验。默认独立 demo 仅 loopback。共享平台需额外租户出口、网段、回调、ACL 隔离；不向任意租户开放通用共享网络访问。
- HTTP 明文仅在受信、隔离且获授权本地网使用，优先带有效证书的 HTTPS；连接器使用 Go 默认 TLS 证书/主机名校验，禁止跳过验证。Gen1 Basic/Gen2 Digest 的 HTTPS 证书与认证方式须按实际设备固件核对。SDK discovery GET voucher 可能含凭据，请仅内网开放、过滤代理请求日志。
- `interval_seconds` 10–86400，默认 30 秒；`timeout_seconds` 1–30，默认 8 秒整个采样上限；429/503 Retry-After、错误退避、有界配置/身份缓存。不会写出无授权数据或命令。

## 设备发现与绑定

选择服务接入 shelly-local，配置后仅当设备识别属于免费产品白名单、API 能访问时发现已报告的 relay/switch/电表组件及下列确切 i3/i4 输入组件。每个组件独立逻辑设备；同 MAC 不同组件的编号不同。同组件 MAC + component 稳定 hash（密码或 IP 轮换不应改变设备号）；平台设备 ID、MQTT 凭据不与外部编号混用。protocol_config 由发现返回 `remote_id` 与原始 `device_number`，配合 v1.4.10 后端 namespaced binding；仅有权的绑定设备配置可明确加 `control_enabled: true`，接入点 voucher 不可全局启用控制。动态组件错误、空值、离线不能当作成功采样；未知模式、未支持型号、白名单外身份、错误 ID/MAC fail closed。型号白名单主要依据协议家族，不是实际固件中已验证的完整产品 ID 清单。需要新增实际型号 ID 时先验厂商资料和真机，再明确加入，无通配开放全部产品。

Gen1 对应型号 SHSW-1、SHSW-PM、SHSW-25、SHPLG-S、SHPLG-1、SHPLG2-1、SHEM、SHEM-3。Gen2+ 对应型号 Plus/Pro 1、1PM、2/2PM、3、4PM、1 Mini、1PM Mini、PM Mini、Plug S/M、Pro EM/3EM 对应 API；Gen3 对应型号相关 1/1PM/2PM/mini/EM/3EM/Plug ID。允许列表在 poll.go `gen2Names`；具体设备固件和型号 ID 需现场核对。Gen1 relay mode（不是 roller）；Gen2 switch/pm1/em1/em（不是 cover 等其他 profile）。

## 输入状态及被动设备事件（1.0.3，默认关闭事件）

- 精确支持 i3 SHIX3-1（三通道）、Plus i4 SNSN-0024X、Plus i4 DC SNSN-0D24X、i4 Gen3 S3SN-0024X（各四通道），不包括未核实 i4 DC Gen3。输入设备没有自身继电器，无 `set_power`、Input.Trigger 或 SetConfig。
- i3 支持 `input_state`（0/1）、有效 `input_event_count`；OEM 活跃事件码只有 5 秒寿命，轮询间隔 ≥10 秒，事件尽力观察，不保证每次发生或重建丢失事件。Gen2/3 支持 `input_enabled`、`input_mode_button`；启用 switch 的有效布尔状态映射为 `input_state`，button null 或禁用 null 不造状态。旧状态样本须结合时间和当前模式判断。
- 只在物主明确授权的单个设备绑定 `protocol_config.input_events_enabled=true` 后处理被动事件，默认不发事件。Gen2/3 在已认证设备上通过被动 RPC WebSocket 观察真实通知；固定来源/通道/类型/时间、去重、限流、断连/撤销失效，不主动触发设备。设备报告不等于可证明的物理按键，网络或源设备可能漏报。
- [T030 详细配置、事件模型字段、验收证据和平台历史查询缺口](docs/T030-input-readonly.md)。

## T220 外置温度（1.0.4，1.0.3 不支持）

独立接入点明确启用 `temperature_addon: true`，按已配置授权 Digest 身份及 MAC 验证，支持已核实的 Plus 1 SNSW-001X16EU、Plus 1PM SNSW-001P16EU、Plus 2PM SNSW-002P16EU，Gen2 EU；每个 `temperature:100–199` 是 MAC+逻辑组件槽位，而非物理探头序号。只采真实 `temperature_c`/`temperature_f`，保留正负零、空值和错误不产生读数、单位须一致；85°C 与 DS18B20 复位歧义保守抑制（包括真实 85°C）。不控制探头或宿主，不允许混合 `control_enabled` 或 `input_events_enabled`；不配置厂商 webhook、阈值、偏移、配对或扫描。OEM另有温度 webhook 通知，本版本不提供该功能。宿主原有独立受权开关和输入事件模式不变。温度探头不接收控制命令；超时并不表示即时权限拒绝。详见 [T220 配置与范围](docs/T220-temperature-addon.md)。

## 控制使用条件（默认关闭）

- 首先完成授权设备发现/绑定、确认监测当前值正常。对已确认开关控制能力且现场授权的单个继电器/插座组件，在该设备的协议配置开启 `control_enabled`，不是接入点全局开关。控制需显式固定设备 IP、已启用的设备认证和运营方明确 CIDR，且设备/负载用途允许远程断接电；没有设备认证或关闭 opt-in 时继续监测。
- Gen1 控制仅 `SHSW-1`、`SHSW-PM`、`SHSW-25`、`SHPLG-S` 的继电器模式；Gen2+ 控制仅为代码 `gen2SwitchChannels` 明列的 Plus/Pro/Plug/Mini switch 通道，包括明确列出的相关 Gen3 Mini/Plug 型号，不开放 Gen4。具体固件/现场兼容需真机核实。PM1/EM1/EM/3EM 计量专用组件只有监测，禁止按电表数据模拟开关；收费 Top AC、卷帘/cover、任意 RPC、全通道、定时、toggle、计数清零、配置变更、充电器专有控制不支持。
- **Shelly Pro 4PM（Gen2，SPSW-004PE16EU）** 按 `switch:0` 至 `switch:3` 分别发现、监测和绑定；只对明确授权的单个开关通道启用控制，不会同时授权或切换其余通道。已在 1.0.4 原镜像的原版 ThingsPanel 1.4.10 合成设备专项中验证第 4 通道开/关及同设备第 1 通道拒绝、其余通道不变；实际固件、接线和负载需现场核对。[专项技术记录](docs/acceptance.md#pro-4pm-专项验收2026-12-31)。
- 在设备物模型增加独立命令 `set_power`，参数 `value` 为 Boolean（true 开、false 关）；真实 ThingsPanel 平台命令按已绑定实际 device_number 的精确 MQTT 主题授权传输。不得通过公共未认证 HTTP command callback、通配设备或在命令里指定上游地址/通道/密码。SDK 可选 HTTP command callback 不实现，保持 HTTP 501。
- 每条命令执行前重新验证已启用、激活的租户/设备凭据、独立实际编号、MAC、组件和权限；订阅必须收到精确主题的 QoS1 SUBACK 授权。发起明确 on/off 单通道请求，先检查厂商 ACK，再重新确认身份并独立采集状态；仅一致才回 ThingsPanel 成功。超时、故障、异常或不一致不重试写入或返回虚假成功；平台可能显示失败或未知状态，现场核实后再操作。解绑或关闭 opt-in 自动取消后续控制，遥测正常独立轮询。命令回执不替代实际测量。
- 现场核对具体固件、设备状态、界面展示和非关键负载，确保型号与命令支持范围一致。

## 字段与方向

| 来源 | 物模型遥测 | 单位/规则 |
|---|---|---|
| Gen1 relay ison；Gen2 switch output | output | 数值 1/0（真/假），只读 |
| Gen1 meters.power/emeters.power；Gen2 apower/act_power/total_act_power | active_power | W，保留设备报告符号 |
| Gen1 meters.total | energy_abs | W·min / 60000 = kWh；源累计消耗读数 |
| Gen2 switch/pm1 aenergy.total | energy_abs | Wh /1000 = kWh；**源累计读数含返回方向，不声称净购电** |
| Gen2 switch/pm1 ret_aenergy.total（设备报告时） | energy_returned | Wh /1000 = kWh；不能另加到 energy_abs |
| Gen1 emeters: total,total_returned；Gen2 em1data: total_act_energy,total_act_ret_energy | energy_import, energy_returned | Wh /1000 = kWh，设备方向计量 |
| EM3 相：a/b/c_act_power | a/b/c_active_power | W，保留符号 |
| EMData 对应相的 total_act_energy,total_act_ret_energy | a/b/c_energy_import, a/b/c_energy_returned | kWh，按相分别保存，**不把相总和当作净购电/并网结算** |
| 各来源电压/电流/频率/功率因数（设备报告时） | voltage,current,frequency,power_factor 或相前缀 | V/A/Hz/无量纲 |

Gen1 非计量 SHSW-1 的占位 meter 不采集，不假称测得 0。Gen2 非计量 switch 仅采 output；EM1/EMData 缺少对应计量组件时不伪造电能。必选空值、错误或 is_valid=false 的组件不产遥测，错误状态 0；有效零值保留。未确定仪表安装方向，不自行取绝对值或反转。现场必须比对 CT 方向和物理仪表。EM3 能量不做跨相净量积分。采集器 observed_at 是轮询起始 UTC，不冒充设备时间。MQTT QoS1 按 ThingsPanel device token 发送 devices/telemetry 与 devices/status/平台设备ID，错误后下次有效周期恢复。SDK 服务绑定通知+周期对账，generation 防旧结果；删除后不再上传。

## 本地测试（合成、隔离）

```bash
go test -v ./...
go test -race ./...
go vet ./...
go build ./...
# 终端 A：Gen1, Gen2+ 多个合成 API，本地 loopback only
go run ./cmd/mock-service
# 终端 B
CONNECTOR_SERVICE_IDENTIFIER=shelly-local CONNECTOR_INSTANCE_ID=local-demo \
 CONNECTOR_LISTEN_ADDR=127.0.0.1:19001 SHELLY_ALLOWED_CIDRS=127.0.0.1/32 go run .
# 终端 C
curl -fsS http://127.0.0.1:19001/health
curl -fsS --get http://127.0.0.1:19001/api/v1/plugin/device/list \
 --data-urlencode "voucher@examples/gen2-switch-voucher.json" \
 --data-urlencode "page=1" --data-urlencode "page_size=100"
```

模拟端口 18091 i3、18092 Plus i4、18093 Plus i4 DC、18094 i4 Gen3、18095–18097 T220 温度合成 fixture（需 MOCK_TEMPERATURE_LAB=1）；原端口 18081 Gen1 PM，18082 Gen1 EM，18083 Gen2 switch，18084 PM1，18085 EM1，18086 EM3，18087 Gen1 non-meter relay，18088 4PM，18089 Gen1 two relay，18090 Gen2 nonmeter。模拟密码是明确测试值，不能用于真实设备。正式安装使用官方签名目录和明确运营方 CIDR；源码配置示例不含正式镜像。详见 [验收记录](docs/acceptance.md) 和 [接口与来源](docs/source-dedup.md)。

许可证：继承 P001 Apache-2.0 部分如实保留范围/修改说明；P045 原免费监测、免费受限控制和 T030 免费输入/被动事件及 T220 免费温度遥测第一方代码、测试、说明已获 Apache-2.0 增量授权，范围见 LICENSE_SCOPE.md。SDK v1.1.0 权利人 grant 与原文来自官方 PR #1，准确版本及第三方 notices 随仓提供；第三方许可证不变，收费和冻结内容不在此授权。
