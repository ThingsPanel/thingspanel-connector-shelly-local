# P045 来源与查重

TP-819-v2 02 免费基线：charger/shelly、meter/shelly-1pm、meter/shelly-pro-3em；收费候选 charger/shelly-topac 不开发、不复制、不发布。本地组件读接口是独立工作，避免同品牌再建多仓。

固定 evcc source commit 458a0261dd771587cf944ce4dc2971eade9f9942（任务清单三项无许可例外，固定 LICENSE MIT；仅参考接口/型号事实，未搬运控制程序）：
- [charger/shelly](https://github.com/evcc-io/evcc/blob/458a0261dd771587cf944ce4dc2971eade9f9942/templates/definition/charger/shelly.yaml)，SHA256 082a5a50c8127ab2e5150c1f83407dcd9a9a448aefc5bf6e3fb1554fb007c7b3。
- [meter/shelly-1pm](https://github.com/evcc-io/evcc/blob/458a0261dd771587cf944ce4dc2971eade9f9942/templates/definition/meter/shelly-1pm.yaml)，SHA256 9f1b1eeba8e110cf2971654c06ca49b035628704490308ea0794a1a5fc55ae4d。
- [meter/shelly-pro-3em](https://github.com/evcc-io/evcc/blob/458a0261dd771587cf944ce4dc2971eade9f9942/templates/definition/meter/shelly-pro-3em.yaml)，SHA256 44f7f9085afa480f3c24ed89feaae493d55f9b099e48b77850eb58e85cc3530a。

官方 Shelly docs（查阅 2026-12-28）：
- [Gen1 HTTP API](https://shelly-api-docs.shelly.cloud/gen1/)：/shelly、/status、Gen1 relay status、meters.total Watt-minute、EM emeters.total/total_returned Wh；各设备非计量占位区分。
- [Authentication](https://shelly-api-docs.shelly.cloud/gen2/General/Authentication/)：SHA-256 Digest RFC7616，GET /rpc/Shelly.GetStatus，401 nonce/realm 和 auth；禁止弱算法与自动控制。某些固件 ID/realm 存在不一致，无法匹配时不猜测、不改密码；参阅厂家 [Changelog](https://shelly-api-docs.shelly.cloud/gen2/changelog/)。
- [Shelly GetStatus/GetDeviceInfo](https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/Shelly/)，[Switch](https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/Switch/)，[PM1](https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/PM1/)：component IDs，active power W，aenergy 含 returned 方向，独立返回方向计量；模型布局依据官方字段。
- [EM1](https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/EM1/)，[EM1Data](https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/EM1Data/)，[EM](https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/EM/)，[EMData](https://shelly-api-docs.shelly.cloud/gen2/ComponentsAndServices/EMData/)，[Gen3 devices](https://shelly-api-docs.shelly.cloud/gen2/Devices/Gen3/)。单位、通道字段按资料，型号/固件 ID 待真机核对。

查重：实时 GitHub repo list 可见 260 个，repo 名称/描述检索 Shelly 未匹配；gh search prs shelly --owner ThingsPanel 得 []；本地独立 repo 0，Kit connectors/templates/artifacts 静态查重 0；公开资源中心 approved 增量 20 项匹配 0，当前主前端入口 JS shelly 0。市场增量不代表隐藏目录/私有仓完整可见，不宣称无法访问项目均未重复。

已有 MQTT 接入需要设备向 broker 发布/配置设备，不涵盖本地原生 HTTP 只读 discovery 与凭据；现有 HTTP POST adapter 非主动采集；P001 generic HTTP JSON polling 不支持 Gen2 Digest challenge，也不能将 Gen1/Gen2 不同结构组件、Wmin/Wh、EMData 同 ID 动态配对及方向语义合一。因此继承 P001 受限输运、服务生命周期而新增 Shelly 协议专用单仓。官方 Kit main 432df3714ec7e8718b458be5a1629ce65c58633a service-go，go.sum byte exact，SDK v1.1.0。P001 3ec596cec9895751b5aa761e08f36868b3ef9adf Apache-2.0 inherited，P033 ef4e0a32caa404ca984b684bcb3e046549b791e7 internal shared adaptation 已获所有者授权。SDK grant official PR1 b9d144ebf337200717dd606f10512f69ebc5607b, exact v1.1.0 fa39f24；PR open，旧 tag 与 module archive 不变；新 plugin 无另行开源声明。
