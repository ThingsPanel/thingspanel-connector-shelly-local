# ThingsPanel Shelly 本地组件采集插件

TP-819-v2 P045 免费只读基线。官方 Connector Kit service-go / SDK v1.1.0。Gen1 通过 `GET /shelly` 和 `GET /status`，Gen2+ 通过 `GET /shelly` 和 `GET /rpc/Shelly.GetStatus`，根据设备 MAC 与组件区分逻辑设备。支持多继电器、PM、EM/EM1 读数与三相电表数据，不进行设备控制或 MQTT 配置。**收费候选 Shelly Top AC 及未识别产品拒绝接入**；不读取或复制 Top AC 专用实现。

当前交付：源码、配置、说明、候选安装、离线测试完成；真实官方 v1.4.10、真机、正式发布另验。合成样本只证明接口布局和逻辑，不表示实际型号固件兼容或商用授权。

## 使用及网络边界

- 由有权限站点所有者提供已启用本地 HTTP API 的 Shelly 设备地址，只访问配置指定的设备，不扫描 LAN。
- `base_url` 仅 origin（例如 `http://192.0.2.10`），不要附带路径、查询、设备密码。授权用户名、密码在租户接入点单独填写；Gen1 HTTP Basic；Gen2+ 使用设备固定 admin 与 RFC7616 SHA-256 Digest qop=auth 401 challenge，拒绝 MD5、错误 realm 或认证降级。无认证设备可空密码；不自动猜密码、不修改设备授权设置。认证失败退避至少一分钟。
- 托管模式 **必须**由运营方设 `SHELLY_ALLOWED_CIDRS` 精确设备地址/授权网段；拒绝 0/0、link-local、multicast、unspecified，DNS 全地址校验并固定连接，禁用代理和重定向，标准 TLS 校验。默认独立 demo 仅 loopback。共享平台需额外租户出口、网段、回调、ACL 隔离；不向任意租户开放通用共享网络访问。
- HTTP 明文仅在隔离授权本地网使用，优先标准证书 HTTPS。SDK discovery GET voucher 可能含凭据，请仅内网开放、过滤代理请求日志。
- `interval_seconds` 10–86400，默认 30 秒；`timeout_seconds` 1–30，默认 8 秒整个采样上限；429/503 Retry-After、错误退避、有界配置/身份缓存。不会写出无授权数据或命令。

## 设备发现与绑定

选择服务接入 shelly-local，配置后仅当设备识别属于免费产品候选白名单、API 能访问时发现已报告的 relay/switch/电表组件。每个组件独立逻辑设备；同 MAC 不同组件的编号不同。同组件 MAC + component 稳定 hash（密码或 IP 轮换不应改变设备号）；平台设备 ID、MQTT 凭据不与外部编号混用。protocol_config 仅 `remote_id` 与原始 `device_number`，配合 v1.4.10 后端 namespaced binding。动态组件错误、空值、离线不能当作成功采样；未知模式、未支持型号、白名单外身份、错误 ID/MAC fail closed。型号白名单主要依据协议家族，不是实际固件中已验证的完整产品 ID 清单。需要新增实际型号 ID 时先验厂商资料和真机，再明确加入，无通配开放全部产品。

Gen1 候选 SHSW-1、SHSW-PM、SHSW-25、SHPLG-S、SHPLG-1、SHPLG2-1、SHEM、SHEM-3。Gen2+ 候选 Plus/Pro 1、1PM、2/2PM、3、4PM、1 Mini、1PM Mini、PM Mini、Plug S/M、Pro EM/3EM 对应 API；Gen3 候选相关 1/1PM/2PM/mini/EM/3EM/Plug ID。允许列表在 poll.go `gen2Names`；具体 firmware/model ID 仍待现场核实。Gen1 relay mode（不是 roller）；Gen2 switch/pm1/em1/em（不是 cover 等其他 profile）。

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

模拟端口 18081 Gen1 PM，18082 Gen1 EM，18083 Gen2 switch，18084 PM1，18085 EM1，18086 EM3，18087 Gen1 non-meter relay，18088 4PM，18089 Gen1 two relay，18090 Gen2 nonmeter。模拟密码是明确测试值，不能用于真实设备。真实平台安装需用官方签名 catalog、实际镜像 ID 与平台签发 runtime 身份和 broker 凭据；候选安装文件含不可发布占位值。详见 [验收记录](docs/acceptance.md) 和 [接口与来源](docs/source-dedup.md)。

许可证：继承 P001 Apache-2.0 部分如实保留范围/修改说明；P045 免费基础第一方代码已获 Apache-2.0 授权，范围见 LICENSE_SCOPE.md。SDK v1.1.0 权利人 grant 与原文来自官方 PR #1，准确版本及第三方 notices 随仓提供；第三方许可证不变，收费和冻结内容不在此授权。

## 1.0.1 stock-installer compatibility candidate
Test-only candidate based on accepted licensed source 0c0fdf118c87d514c6c1479ce4315d15384416e6; not a release. Nonroot runtime UID:GID 65534:65534 for stock v1.4.10 importer. Operator must explicitly configure SHELLY_ALLOWED_CIDRS with authorized destination CIDR(s) before installing; no default and universal /0 forbidden. Read-only data scope and license notices unchanged. Synthetic platform evidence and physical hardware acceptance remain distinct.
