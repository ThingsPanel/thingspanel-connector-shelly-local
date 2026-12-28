# TP-819-v2 T030 Shelly input-state & passive event (historical candidate record; released in 1.0.3)

T030 免费、复用现有 shelly-local 仓及 PR #1；正式 P045 1.0.3 已批准，签名默认目录 [原版平台验收](https://github.com/ThingsPanel/thingspanel-installer/actions/runs/52336128481) 通过。以下保留原候选的技术范围及历史记录；1.0.4 温度增量继续保留并复验这些输入事件能力。已发布 P045 v1.0.2 继电器/插座控制和原采集不受本增量改动。支持精确 i3 SHIX3-1 三通道；Plus i4 SNSN-0024X、Plus i4 DC SNSN-0D24X、i4 Gen3 S3SN-0024X 四通道。i4 DC Gen3 虽出现在厂商通用 Input 文档，但精确型号/设备 ID 前缀未核实，HOLD，不猜测接入。输入设备无自身继电器，不调用任何控制、Input.Trigger、SetConfig、factory reset、云 API 或自动修改 MQTT/Webhook 配置。

## 输入状态及事件范围
- i3：逻辑状态 0/1，同时读取设备自身 uint16 event_cnt（字段存在且有效才报告 input_event_count），支持 S/L/SS/SSS/SL/LS 当前 event 码的尽力观察；正常轮询 ≥10s，厂家事件码仅存 5s，因此无法保证每次按键都收到。初次、重连、上游采集失败后恢复、计数回退/重启先基线；相同计数不重复；相同事件类别不同递增计数是不同观察。跳号仅在有效当前码仍存在时报告最后一条并标示 unobserved_before，绝不根据 last_sequence、缺失码或变化的输入状态重构漏掉的事件。缺失/过期事件码仍可读计数但不造事件。需要设备已启用认证、合法账号、实际 status MAC 和 uptime，未经验证仅普通状态监测。实时 Gen1 上游 MQTT（设备所有者预配独立可信 broker 与精确主题 ACL）是另一条待实际验收的增强路线，本候选不声称 i3 无损实时事件。
- Gen2/3：对四个确切通道以正常 HTTP(S) SHA-256 digest 读取固定 Input.GetConfig?id=N（不允许任意 query/method）。有效启用 switch 返回 input_state 0/1 与 input_enabled=true、input_mode_button=false；有效启用 button 的 null 是无状态，返回模式/启用元数据和在线状态，不产生 input_state=0；禁用且 null 返回 input_enabled=false（设备可达，不等于物理离线）、无状态值；错通道、未知配置或不一致类型拒绝。历史/当前旧 input_state 可能保留为原先有效的旧样本，显示侧应结合当前模式/启用标志及时间戳，不将其解释为现在值。

## 原生事件接入
单资产绑定 protocol_config 保留真实 remote_id/外部发现号，物主明确授权后增加 input_events_enabled=true（默认关闭，不来自服务凭据）。只接受已启用、激活、租户/设备/凭据实际绑定、近时认证列表与真实支持型号的输入通道；输入即使误设 control_enabled=true 也无任何继电器控制资格；同 MAC+通道重复绑定不发送事件。保持现有每设备 MQTT 令牌隔离。

i3 本地状态尽力观察使用上述去重/基线。Gen2/3 按 OEM 原生 /rpc 入站 WebSocket（HTTP origin 对应 ws，HTTPS 对应正常证书校验 wss；无代理、无跳转，同 CIDR/DNS 全地址检查）。要求明确启用认证、正常合法凭据、采样周期≤60s 且采集到新鲜已启用 button 模式，每端点至多一个 WS（限16并发），仅发只读 Shelly.GetStatus 的 SHA-256 challenge/response（旧数值 nonce 及新字符串 nonce，均校验返回实际 src/dst/请求 id、MAC、四通道、同步 UTC 时钟）。不允许无挑战、弱认证、未知来源或错设备。不接受认证前通知；只收实际 NotifyEvent 下确切 source/dest/component/input id 的 btn_down/up、single/double/triple/long_push。设备声明的 source timestamp 和实时 UTC 需相符，保守跳过认证后第一个未完整秒，拒绝旧/未来或错误时间、错误身份、任意类型。以实际设备+通道+事件类型+源时间戳规范化哈希去重，跨重连同元组 ID 保持稳定，不能把两个源时间完全相同的事件武断判为两次；不同时间相同类型分开观察。输入配置改变、授权撤销、网络丢失/超时、设备状态失效取消或暂停，重新认证和新鲜读回后恢复；不回放积压。官方限制 80 通知/分钟，接入方额外限制 80 帧/事件每滚动分钟（超则关闭退避），厂家或链路漏掉的事件无法恢复。事件是设备报告，不能证明确为机械按键动作（其他合法客户端可能触发设备事件），本插件从不主动触发输入。

原版 CE v1.4.9 实际源码 internal/app/broker_ingress_e2e_test.go 200–242 验证原生直接设备 devices/event/<message_id> QoS1、不 retain、{source_event_id,method,params} 持久化去重；本候选严格按同样 payload（method 为 input_single_push 等固定允许类型, params 含 channel/观察或源时间戳，Gen1另有 counter/event_code/unobserved_before）。相同源 ID 可被平台去重，不承诺 exactly-once。无法确认 publish ACK 时不自动重传。设备事件和遥测独立。实际 stock 原生持久化与 tenant model definitions 已分别通过下述合成平台验收；没有租户设备事件历史 API/UI。

## 原始依据
- https://shelly-api-docs.shelly.cloud/gen1/#shelly-i3-input-events
- https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/Input/
- https://shelly-api-docs.shelly.cloud/gen2/General/Authentication/
- https://shelly-api-docs.shelly.cloud/gen2/General/RPCChannels/
- https://shelly-api-docs.shelly.cloud/gen2/General/Notifications/
- https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/Sys/
- https://shelly-api-docs.shelly.cloud/gen2/Devices/Gen2/ShellyPlusI4/
- https://www.shelly.com/products/shelly-i4-gen3

## 本地证据
实际 loopback HTTP、独立合成 WebSocket challenge/response（新/旧 nonce）和真实 Mosquitto ACL 原生事件 QoS1 发布。覆盖四款型号全部通道，启用/禁用 null 不造值、坏认证、错通道、Gen1 计数去重/间断/恢复/重复、Gen2 实际同类型不同时间两个事件、相同元组重传、错来源/目的/通道/旧时间过滤、真实断连正常冷却后重新认证、撤销后无事件、无物理写入。保持已有 relay 正/反向回读与七 profile 测试。真实 ThingsPanel 1.4.10 合成平台事件持久化见下一节；模板资源中心发布、真机尚未验收，禁止宣称正式支持。

## Stock 1.4.10 实际合成事件验收及平台历史缺口
原版 CE 1.4.9 源码明确提供 POST/GET /api/v1/device/model/events（CreateDeviceModelGeneralV2、按租户列表）；GET /api/v1/events 是系统 SSE 长连接，并非设备事件历史。GetEventDatasListByPage 在 internal/dal/event_datas.go 有实现，但在该精确源中仅内部 DAL 和测试调用，没有公开租户读取路由。故不能宣称 stock UI/API 可浏览设备事件历史。后端移交：基于现有 DAL 增加明确 device_id + tenant 授权校验的分页历史接口，按 event identify/时间筛选、去重源 ID/实际时间明确区分，前端设备详情事件列表使用此接口并验证跨租户拒绝、重复去重、pagination/时间过滤。不能将系统 SSE 误作持久历史 API 或扩展无授权范围。

隔离 Linux CI 候选新增独立非生产 fixture 内环回按键模拟入口（仅 MOCK_INPUT_LAB=1，非本体控制路由、无外部端口；绝不在真实设备调用）。创建真实物模型事件定义，真实 i3 counter + 5s 活跃码和已认证 Gen2 WS 独立通知，启动默认关闭/启用后的两次真实观察、相同 source 时间元组重传、错误通道、物理输入禁用、跨租户读/改拒绝及正常授权撤销；断言零真实设备写。确认实际 native event_datas 与 broker_ingress_receipts 已处理且源 ID 唯一，并用原生可靠处理器 UUIDv5 公式关联每个业务行和 receipt、payload 参数完全一致。此持久化检查仅在一次性 GitHub CI 的独立容器 PostgreSQL，由明确授权的 BEGIN READ ONLY、固定从真实 API 取得的测试租户 ID（原版新租户 8 hex）与设备 UUID 条件完成，无 DB 写、注册或手工 ACK；只输出固定验收分类，不导出原始事件数据或凭据。既有七 profile 与原生 scoped relay 验收仍为硬门槛。实际 [CI 52319221521 attempt1](https://github.com/ThingsPanel/thingspanel-connector-shelly-local/actions/runs/52319221521) exact source `90de02ff89e580c6648ce3404c20971133951643` SUCCESS，artifact 18060187774、acceptance SHA256 `f1a8a9016bf2013573ddfb29679147584c5467cd2cf16fb15d845dd2a7773867`。11 类实际监测生命周期、四个原继电器命令和负例、新事件定义、两代各两个真实合成设备事件持久回执、独立 live code、重复抑制、默认关闭/错通道/禁用/跨租户/撤销否定、输入零写入全部通过。实际运行正式 10 秒同步环境，非正式版本镜像或签名发布、非真机测试；仍须最终 1.0.3 镜像精确平台验收、真实设备与资源中心模板交付。
