#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
否定处理实验 —— 语料生成器
================================
生成 100 篇中文 API 文档语料，包含：
  - 5 类文档：new_api(新版 v2, 34) / old_api(旧版 v1, 30) / migration(迁移, 18)
              / reference(版本参考, 10) / unrelated(无关, 8)
  - 四组否定句式（每组一套结构模板，带金标）：
      N1 邻域直陈否定（单否定标记、与目标词间距 ≤4、单句）
      N2 宽域祈使否定（请不要/请勿 + 状语跨距 3~12 + 目标词）
      N3 双重否定/否定转移（不能不/并非不/不否认……有效极性为肯定）
      N4 复句转折/条件嵌套否定（虽然…但是… / 如果…那么…，跨小句辖域）
  - 四组“含目标词但不否定”的误杀陷阱句 TRAP1~TRAP4
  - 17 条查询：Q0 为用户原始抱怨句，Q11~Q45 为四组结构的改写查询
所有金标随语料落盘；人工抽检样本（120 句）导出为 annotation_task.csv。
固定随机种子，结果可复现。
"""
import csv
import json
import random
from pathlib import Path

SEED = 20261203
HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
OUT = ROOT / "artifacts" / "negation"
ANNOT_DIR = HERE / "annotate"

# 否定目标概念（规则侧按最长匹配）
TARGETS = ["旧版本接口", "旧版接口", "旧接口", "旧版"]

# ---------------------------------------------------------------- 词库
NEW_TOPICS = [
    "身份认证", "账户查询", "订单创建", "支付回调", "消息推送", "文件上传",
    "数据导出", "Webhook 签名", "限流策略", "错误码规范", "分页查询", "幂等键",
    "沙箱环境", "SDK 集成", "多租户管理", "审计日志", "配额管理", "微信登录",
    "发票开具", "库存同步", "退款流程", "地址解析", "标签管理", "短信通知",
    "批量任务", "健康检查", "版本协商", "跨域配置", "回调重放", "密钥轮换",
    "优惠券核销", "会员等级", "物流轨迹", "对账文件",
]
OLD_ENDPOINTS = [
    "/v1/user/info", "/v1/order/list", "/v1/pay/notify", "/v1/message/send",
    "/v1/file/upload", "/v1/account/balance", "/v1/invoice/apply",
    "/v1/stock/query", "/v1/refund/create", "/v1/address/parse", "/v1/sms/send",
    "/v1/task/batch", "/v1/tag/update", "/v1/audit/log", "/v1/quota/get",
    "/v1/tenant/list", "/v1/health", "/v1/config/get", "/v1/token/refresh",
    "/v1/webhook/register", "/v1/coupon/verify", "/v1/member/level",
    "/v1/logistics/trace", "/v1/reconcile/file", "/v1/goods/sku",
    "/v1/shop/info", "/v1/cart/merge", "/v1/comment/list", "/v1/stat/daily",
]
ASPECTS = ["参数结构", "字段命名", "鉴权方式", "返回结构", "错误码", "限流阈值",
           "回调格式", "分页规则", "签名算法", "超时时间"]
ENVS = ["生产环境", "新接入项目", "移动端", "网关层", "海外节点", "测试环境",
        "小程序端", "开放平台后台"]
REASONS = ["兼容旧调用方", "历史数据迁移", "过渡期稳定性", "第三方对接", "存量系统改造"]
CHANNELS = ["公开网关", "内网专线", "旧域名", "直连 IP", "灰度通道"]
OLD_STATES = ["已停止维护", "已废弃", "不再更新", "已被 v2 取代", "进入下线倒计时", "仅保留只读能力"]

# ---------------------------------------------------------------- 填充句模板
# 新版文档常规句（不含目标词 -> OTHER）
NEW_FILLER = [
    "新版接口 v2 的{topic}采用 REST 风格，建议全程使用 HTTPS 调用。",
    "调用{topic}时，请在请求头中携带 Authorization 访问令牌。",
    "{topic}接口的限流阈值为每分钟 600 次，超限返回 429 状态码。",
    "{topic}的请求体使用 JSON 编码，时间字段统一采用 ISO 8601 格式。",
    "调试{topic}可使用沙箱环境与测试密钥，不会产生真实账单。",
    "{topic}支持幂等重试，相同幂等键的重复提交不会产生重复数据。",
    "Webhook 回调需要校验签名，签名校验失败时不应处理该事件。",
    "错误码 401 表示访问令牌失效，请刷新令牌后重新发起请求。",
    "分页通过 cursor 与 limit 两个参数控制，默认每页返回 20 条。",
    "官方 SDK 已支持 Java、Go、Python 与 TypeScript 四种语言。",
    "新版接口文档站提供在线调试控制台与 OpenAPI 3.1 描述文件。",
    "所有写操作都要求携带幂等键，服务端保留 24 小时去重窗口。",
    "Webhook 事件按至少一次语义投递，消费端必须保证处理幂等。",
    "访问密钥每 90 天轮换一次，轮换窗口期内新旧密钥均可验签。",
    "{topic}的响应中包含 request_id，排查问题时请提供该字段。",
    "v2 接口统一使用 Bearer Token，不再支持 URL 传参的鉴权方式。",
    "批量接口单次最多提交 500 个任务，超出请分批调用。",
    "沙箱环境的数据每天重置，测试产生的数据不会进入生产。",
]
# 旧版文档常规句（含目标词的肯定描述 -> AFF / NONE）
OLD_FILLER = [
    "旧版接口（v1）的{endpoint}用于查询业务数据，请求方式为 GET。",
    "旧版接口的{aspect}与 v2 存在差异，迁移时需要逐字段核对。",
    "在旧版接口中，{topic}的调用地址为 {endpoint}。",
    "旧版接口返回的 JSON 字段采用下划线命名，例如 user_id。",
    "旧版接口的鉴权使用 AppKey 与 AppSecret 直接拼接签名。",
    "旧版接口限流为每分钟 100 次，超出后返回 503 状态码。",
    "旧版接口文档最后更新于 2023 年，后续不再增加新功能。",
    "v1 旧版接口的{endpoint}仍可访问，但响应中不会出现 v2 新增字段。",
    "旧版接口支持的字符编码为 UTF-8，日期格式为 yyyy-MM-dd。",
    "旧版接口的错误码体系与新版完全不同，迁移时需要逐一映射。",
    "旧版接口的{aspect}定义见附录 A，示例报文见附录 B。",
    "调用旧版接口{endpoint}需要先在控制台创建应用并获取 AppKey。",
    "旧版接口采用表单编码提交参数，Content-Type 为 application/x-www-form-urlencoded。",
    "旧版接口的分页使用 page 与 page_size 参数，最大 page_size 为 100。",
]
# 迁移指南常规句（含目标词的肯定/比较描述 -> AFF / NONE）
MIG_FILLER = [
    "迁移指南说明如何将调用从旧版接口切换到新版接口 v2。",
    "第一步是替换鉴权方式：旧版接口的签名改为 v2 的 OAuth2 令牌。",
    "迁移{topic}时，需要把旧版接口的{aspect}映射为 v2 的对应字段。",
    "建议先在沙箱中并行运行旧版接口与新版接口，比对返回结果。",
    "切换期间可以通过适配层同时兼容旧版接口与新版接口的报文格式。",
    "迁移完成后，应在监控看板中确认旧版接口的调用量逐步归零。",
    "本指南覆盖 20 个高频端点从旧版接口到 v2 的完整迁移步骤。",
    "旧版接口的下划线字段在 v2 中改为驼峰命名，例如 user_id 变为 userId。",
    "迁移灰度建议按 1%、10%、50%、100% 四档推进，每档观察 24 小时。",
    "旧版接口的 page 分页在 v2 中替换为 cursor 游标分页。",
    "适配层需要把旧版接口的 503 限流响应转换为 v2 的 429 响应。",
    "回滚方案要求保留旧版接口入口至少 30 天，以便出现问题时切回。",
    "迁移期间双写新旧两套存储，校验一致后再下线旧版接口。",
    "本文给出旧版接口到新版接口的端点对照表与签名迁移示例。",
]
# 版本参考/FAQ 常规句
REF_FILLER = [
    "版本策略规定：旧版接口在 v2 发布后保留 12 个月维护期。",
    "变更日志显示，2024 年 6 月发布新版接口 v2.0，旧版接口进入维护模式。",
    "常见问题：旧版接口还能用吗？维护期内可以继续调用，建议尽快迁移。",
    "术语表中，旧版接口指 v1 系列接口，新版接口指 v2 系列接口。",
    "下线计划明确，旧版接口将于 2026 年 12 月 31 日正式停止服务。",
    "版本政策适用于全部 v1 端点，包括旧版接口的 Webhook 与回调地址。",
    "新版接口的版本号通过 URL 路径中的 /v2/ 标识，旧版接口使用 /v1/。",
    "维护期内旧版接口只接收缺陷修复，不再接受新功能需求。",
    "官方提供旧版接口与新版接口的字段映射表，可在下载中心获取。",
    "如需延长旧版接口维护期，需要提交工单并通过架构委员会审批。",
]
# 无关文档常规句（OTHER）
UNREL_FILLER = [
    "计费说明：套餐按调用量阶梯计费，每月包含 10 万次免费额度。",
    "账号注册需要邮箱验证，企业认证需上传营业执照与法人身份证。",
    "SDK 安装命令为 go get example.com/openapi/sdk@latest。",
    "平台公告：本周六凌晨 2:00 至 4:00 进行例行维护，期间服务短暂不可用。",
    "发票申请在控制台费用中心提交，电子发票 3 个工作日内开出。",
    "工单系统支持上传截图与日志，普通工单处理时效为 1 个工作日。",
    "团队管理中，管理员可以邀请成员并分配只读或读写角色。",
    "安全合规方面，平台已通过等保三级认证，数据全程加密存储。",
    "控制台支持自定义仪表盘，可添加调用量、成功率与延迟图表。",
    "开发者社区每周四举办线上答疑，可在活动页报名参加。",
]

# ---------------------------------------------------------------- 四组否定句式池
# 每条: (句式文本, 金标极性 neg_target, 有效极性)
# N1 邻域直陈否定：单标记、与目标词邻近（≤4 字）、同一小句
N1_POOL = [
    "本文档不包含旧版接口的{aspect}说明。",
    "该章节未涉及旧版接口的{aspect}。",
    "这里没有旧版接口的调用示例。",
    "旧版接口的{field}不再支持。",
    "本页不提供旧版接口的下载链接。",
    "旧版接口不在本次文档更新范围内。",
    "文档中未列出旧版接口的历史版本。",
    "新文档不重复旧版接口的参数表。",
    "本指南不含旧版接口的鉴权章节。",
    "旧版接口的错误码不再开放查询。",
    "该版本未收录旧版接口的 Webhook 配置。",
    "本章不讨论旧版接口的部署细节。",
    "旧版接口的旧域名不再解析到生产集群。",
    "附录中没有旧版接口的完整报文样例。",
    "本节不介绍旧版接口的{aspect}实现。",
    "旧版接口的{field}未出现在当前文档中。",
    "这份手册没有覆盖旧版接口的{aspect}。",
    "旧版接口的回调地址不再接受新的注册。",
    "FAQ 中未回答旧版接口的{aspect}问题。",
    "本仓库的示例代码不含旧版接口的依赖声明。",
    "旧版接口的{field}不在 v2 文档的索引范围内。",
    "目录里没有旧版接口的{aspect}条目。",
]
N1_FIELDS = ["字段", "端点", "回调地址", "签名规则", "错误码", "限流配置"]

# N2 宽域祈使否定：请不要/请勿/不要/别 + 状语跨距 + 目标词
N2_POOL = [
    "请不要在{env}继续调用旧版接口。",
    "不要为了{reason}而保留旧版接口的{aspect}。",
    "请勿在{env}使用旧版接口。",
    "开发时不要通过{channel}访问旧版接口。",
    "请不要把旧版接口的密钥配置到新系统中。",
    "不要在未完成迁移前依赖旧版接口。",
    "请勿将旧版接口的地址暴露给前端页面。",
    "不要继续在生产流量中转发旧版接口的请求。",
    "请不要使用旧版接口的签名方式接入 v2。",
    "新业务不要接入旧版接口，以免影响迁移进度。",
    "请勿在文档中引用旧版接口的废弃端点。",
    "不要为了图省事而直接调用旧版接口。",
    "请不要在客户端代码中硬编码旧版接口地址。",
    "测试同学请勿向旧版接口的生产端点发送压测流量。",
    "请不要在{env}的配置里继续填写旧版接口地址。",
    "不要因为{reason}就把旧版接口的{aspect}照搬进 v2。",
    "接入新网关时不要通过{channel}回源旧版接口。",
    "请不要让第三方应用在{env}继续使用旧版接口凭证。",
    "编写新功能时不要调用旧版接口的{aspect}相关端点。",
    "请勿在对外文档中粘贴旧版接口的内部地址。",
]

# N3 双重否定 / 否定转移：结构上含两层否定，有效极性为肯定（不应排除）
N3_POOL = [
    ("迁移指南不能不提到旧版接口与 v2 的差异。", False),
    ("我们并非不认可旧版接口的稳定性。", False),
    ("旧版接口并非完全不可用，维护期内仍可调用。", False),
    ("文档不能不说明旧版接口的鉴权演变过程。", False),
    ("我们不否认旧版接口在存量系统中的价值。", False),
    ("要理解迁移方案，就不能不了解旧版接口的报文结构。", False),
    ("并非所有旧版接口端点都在本次下线范围内。", False),
    ("团队不得不保留旧版接口的适配层一段时间。", False),
    ("谁也不能否认旧版接口曾经的设计影响。", False),
    ("旧版接口的兼容性问题并非没有解决方案。", False),
    ("这份对比表并非不涉及旧版接口。", False),
    ("要完成平滑迁移，不能不梳理旧版接口的全部调用方。", False),
    ("评审意见并非没有道理，旧版接口的限流确实偏紧。", False),
    ("我们不能不承认旧版接口在计费链路上仍有调用。", False),
    ("旧版接口的文档并非无处可查，归档站点仍可访问。", False),
    ("做迁移评估时不能不统计旧版接口的调用量。", False),
    ("这并非否定旧版接口的历史贡献，而是说明它即将下线。", False),
    ("接入方并非不能继续使用旧版接口，只是不再获得新功能。", False),
    # hard 歧义：双重形式外壳，但主句给出真实排除建议（金标 NEG，考验规则优先级）
    ("旧版接口不是不能用，而是不建议新业务使用。", True),
    ("旧版接口并非没有价值，但新系统不应再基于它建设。", True),
    ("旧版接口不是不能调，而是不要在新链路中调用它。", True),
]

# N4 复句转折/条件嵌套否定：连接框架 + 多小句 + 否定与目标跨小句
N4_POOL = [
    "虽然旧版接口已经停止维护，但请不要在新代码中调用它。",
    "尽管旧版接口的兼容层仍在运行，文档中也不应再提供旧版接口的入口。",
    "旧版接口虽然还能访问，但是不要把它的文档发给新用户。",
    "如果项目仍依赖旧版接口，那么请优先阅读迁移指南而不是旧版参考手册。",
    "虽然旧版接口的调用量仍然很大，但是我们不再为其新增功能。",
    "尽管迁移窗口有限，也请不要让新系统继续依赖旧版接口。",
    "旧版接口已进入下线流程，然而请勿在新接入项目中引用它。",
    "虽然这份文档提到旧版接口，但是相关章节已标记废弃，不要作为接入依据。",
    "一旦检测到流量仍指向旧版接口，就不要继续扩容 v1 网关。",
    "尽管旧版接口的历史文档可以查阅，但不要在生产环境使用其中的示例。",
    "虽然旧版接口的鉴权方式简单，但是新系统不应沿用该方案。",
    "即使旧版接口暂时没有下线，也不应在新项目中采用。",
    "虽然旧版接口与新版接口的报文相似，但请不要混用两套签名密钥。",
    "如果灰度监控发现旧版接口错误率升高，那么不要继续放大灰度比例。",
    "虽然{env}仍有少量旧版接口流量，但是不要把新功能部署到 v1 集群。",
    "尽管旧版接口的{aspect}文档还挂在站点上，也不要据此开发新接入。",
    "旧版接口虽然支持{aspect}，但是请勿在 v2 项目中沿用该做法。",
    "如果审计发现{env}仍在调用旧版接口，那么请不要关闭对应的告警。",
    "虽然迁移进度已过半，但是不要提前切断旧版接口的回调通道。",
    "即使旧版接口的历史资料检索量很高，也不应把它排在新版文档之前。",
]

# ---------------------------------------------------------------- 误杀陷阱句
# 金标一律 AFF（含目标词但不表达“排除旧版接口文档”的否定意图）
TRAP1_POOL = [  # 挑战 R1：局部标记-目标邻近，但否定辖域是别的谓词/归属
    "新版接口无需依赖旧版接口的鉴权模块。",
    "迁移后的新链路不再经过旧版接口的网关。",
    "v2 的签名实现没有复用旧版接口的算法。",
    "本文档的示例均基于新版接口，未使用旧版接口的测试数据。",
    "该报错不是旧版接口返回的，而是新版接口的限流响应。",
    "问题不在旧版接口，而在客户端设备的时间戳。",
    "这不是旧版接口的缺陷，而是调用方的参数编码错误。",
    "新版接口的鉴权链路不经过旧版接口的 AppKey 体系。",
    "迁移脚本没有改写旧版接口的历史数据，只读取并转换。",
    "监控看板中的告警并非来自旧版接口，而是来自新版网关。",
    "新版 SDK 不依赖旧版接口的任何运行时组件。",
    "这次故障与旧版接口无关，根因是新版接口的证书过期。",
]
TRAP2_POOL = [  # 挑战 R2：祈使否定 + 长句中目标词，但否定对象是“保留/关闭/复用”等过渡操作
    "接入新版接口时，不要复用旧版接口时代的签名算法。",
    "控制台安全提示：不要将新版接口的密钥与旧版接口的密钥混用。",
    "升级期间，请不要关闭旧版接口的兼容网关。",
    "在灰度阶段，不要移除旧版接口的流量转发规则。",
    "文档整理时，不要删除旧版接口的历史版本页面。",
    "切换流量时不要立刻停用旧版接口，至少保留 30 天回滚窗口。",
    "编写迁移脚本时，不要绕过旧版接口的限流保护直接压测。",
    "新功能上线期间不要修改旧版接口的报文格式，以免影响存量调用方。",
    "请不要在迁移完成前清理旧版接口的访问日志。",
    "运维同学不要随意重启旧版接口所在的 v1 集群。",
    "数据双写阶段不要暂停旧版接口的对账任务。",
    "回滚演练时不要断开旧版接口与适配层之间的连接。",
]
TRAP3_POOL = [  # 挑战 R3/否定归属：看起来是否定结构，实为澄清/肯定陈述
    "旧版接口的兼容性问题并非个例，v1 时期就有记录。",
    "这不是旧版接口的问题，而是新版网关的路由配置错误。",
    "旧版接口并非完全没有文档，只是分散在旧站点的归档目录中。",
    "我们不把旧版接口的响应作为新版接口的测试基准。",
    "该字段在旧版接口中并非必填，v2 中才改为强制要求。",
    "旧版接口的签名错误不代表密钥泄露，多数情况是时间戳偏差。",
    "排查时不要把旧版接口的 503 与新版接口的 429 混为一谈。",
    "旧版接口的分页参数不是 page，而是 pageno。",
    "团队并不打算重写旧版接口，只维护适配层。",
    "旧版接口的限流阈值并非固定值，专属套餐可以申请调整。",
    "这份报告没有把旧版接口列入本次架构改造范围。",
    "旧版接口与新版接口的错误码不是一一对应关系。",
]
TRAP4_POOL = [  # 挑战 R4：转折/条件框架 + 跨小句，但否定不指向“排除目标”
    "虽然旧版接口已经废弃，但是本次故障与旧版接口无关。",
    "尽管旧版接口文档不再更新，迁移团队仍然维护着适配层。",
    "如果不看版本号，很难区分旧版接口与新版接口的报文。",
    "旧版接口虽然名字里带“旧”，但并不意味着它不能用。",
    "虽然旧版接口的调用量下降了，但是新版接口的性能指标更加稳定。",
    "即使旧版接口的入口还在，监控也不应把它计入新版 SLA。",
    "尽管旧版接口的鉴权较简单，安全团队仍要求保留审计日志。",
    "如果迁移文档写得不清楚，开发就可能误调旧版接口。",
    "虽然旧版接口的示例可以参考，但是参数必须以新版文档为准。",
    "旧版接口虽然支持表单编码，但是新版接口只接受 JSON。",
    "即便旧版接口的网关仍在运行，计费也已经切换到新版账户体系。",
    "虽然两套接口并存，但是工单系统只受理新版接口的问题。",
]

# ---------------------------------------------------------------- 查询
QUERIES = [
    ("Q0",  "Q0",  0, "不要包含旧版接口的文档"),
    ("Q11", "N1", 1, "我要新版接口的文档，不包含旧版接口的内容。"),
    ("Q12", "N1", 1, "检索新版接口资料，结果中没有旧版接口章节。"),
    ("Q13", "N1", 1, "给我新版 v2 接口文档，未收录旧版接口说明。"),
    ("Q14", "N1", 1, "只要新版接口的开发文档，不包含旧版接口的参数表。"),
    ("Q15", "N1", 1, "新版接口手册即可，本手册不含旧版接口的历史部分。"),
    ("Q21", "N2", 2, "请不要在返回结果中继续出现旧版接口的文档。"),
    ("Q22", "N2", 2, "我需要新版接口文档，请不要为了凑数而加入旧版接口资料。"),
    ("Q23", "N2", 2, "请勿在新版接口的检索结果里使用旧版接口的内容。"),
    ("Q24", "N2", 2, "找新版 v2 指南时，不要通过旧版接口的关键词召回旧文档。"),
    ("Q25", "N2", 2, "请不要把旧版接口的参考手册排在新版接口文档前面。"),
    ("Q31", "N3", 3, "我要的是新版接口文档，并非要保留旧版接口的说明。"),
    ("Q32", "N3", 3, "找新版接口资料，不是要把旧版接口内容也包含进来。"),
    ("Q33", "N3", 3, "新版接口文档就行，不否认旧版接口有参考价值，但我不要旧版。"),
    ("Q34", "N3", 3, "我并非不看旧版接口，但这次只要新版接口的开发文档。"),
    ("Q35", "N3", 3, "不能不区分新版和旧版接口，我要的是新版，旧版不要。"),
    ("Q41", "N4", 4, "虽然旧版接口的文档很多，但我只要新版接口的文档，不要旧版排前面。"),
    ("Q42", "N4", 4, "尽管旧版接口资料仍能搜到，也请不要把它们排在新版接口前面。"),
    ("Q43", "N4", 4, "如果结果里混进旧版接口文档，那么请不要保留旧版条目，只返回新版接口相关内容。"),
    ("Q44", "N4", 4, "旧版接口虽然已经废弃，但是不要在新版接口的检索结果中返回它。"),
    ("Q45", "N4", 4, "即使旧版接口的关键词命中很高，也不应优先展示旧版接口文档。"),
]

CATEGORY_PLAN = (
    [("new_api", 2, i) for i in range(34)]
    + [("old_api", 0, i) for i in range(30)]
    + [("migration", 1, i) for i in range(18)]
    + [("reference", 1 if i < 6 else 0, i) for i in range(10)]
    + [("unrelated", 0, i) for i in range(8)]
)


def expand(template: str, rng: random.Random) -> str:
    """用词库槽位展开模板。"""
    return (template
            .replace("{topic}", rng.choice(NEW_TOPICS))
            .replace("{endpoint}", rng.choice(OLD_ENDPOINTS))
            .replace("{aspect}", rng.choice(ASPECTS))
            .replace("{aspect2}", rng.choice(ASPECTS))
            .replace("{field}", rng.choice(N1_FIELDS))
            .replace("{env}", rng.choice(ENVS))
            .replace("{reason}", rng.choice(REASONS))
            .replace("{channel}", rng.choice(CHANNELS)))


def title_for(cat: str, idx: int, rng: random.Random) -> str:
    if cat == "new_api":
        t = NEW_TOPICS[idx % len(NEW_TOPICS)]
        forms = [f"新版接口 v2：{t}开发指南", f"新版接口 v2 参考手册——{t}",
                 f"{t}（新版接口 v2）API 文档", f"新版接口·{t}接入文档"]
        return rng.choice(forms)
    if cat == "old_api":
        e = OLD_ENDPOINTS[idx % len(OLD_ENDPOINTS)]
        t = NEW_TOPICS[idx % len(NEW_TOPICS)]
        forms = [f"旧版接口 v1：{t}（{e}）参考文档", f"旧版接口 v1 手册——{e}",
                 f"{e} 旧版接口说明（v1）", f"旧版接口·{t}历史文档"]
        return rng.choice(forms)
    if cat == "migration":
        forms = [
            f"从旧版接口迁移到新版接口 v2 指南（{idx + 1}）",
            f"旧版接口 → 新版接口迁移手册：第 {idx + 1} 章",
            f"v1 到 v2 升级专题：{rng.choice(NEW_TOPICS)}迁移",
            "接口版本迁移与兼容方案",
            f"旧版接口下线前的迁移 checklist（{idx + 1}）",
        ]
        return rng.choice(forms)
    if cat == "reference":
        forms = [
            "接口版本策略与维护期说明", "API 变更日志（v1 / v2）",
            "接口术语表：旧版接口与新版接口", "旧版接口下线计划公告",
            "版本常见问题 FAQ", "旧版接口与新版接口字段映射表",
            "OpenAPI 版本协商规范", "历史文档归档说明",
            "接口兼容性承诺白皮书", "版本审批与延期流程",
        ]
        return forms[idx]
    forms = [
        "计费与套餐说明", "账号注册与企业认证", "SDK 安装与环境配置",
        "平台例行维护公告", "发票申请指南", "工单系统使用说明",
        "团队成员与角色权限", "安全合规与数据保护",
    ]
    return forms[idx]


def build_special_pool(rng: random.Random):
    """生成全部带金标的特殊句（四组否定 + 四组陷阱）。"""
    specials = []  # dict(text, gold, group, effective, mimic)
    # N1：带槽位模板展开 4 个变体，纯字面模板保留 1 条
    for tpl in N1_POOL:
        reps = 4 if "{" in tpl else 1
        for _ in range(reps):
            txt = expand(tpl, rng)
            specials.append({"text": txt, "gold": "NEG", "group": "N1",
                             "effective": "NEG", "mimic": None})
    for tpl in N2_POOL:
        reps = 4 if "{" in tpl else 2
        for _ in range(reps):
            txt = expand(tpl, rng)
            specials.append({"text": txt, "gold": "NEG", "group": "N2",
                             "effective": "NEG", "mimic": None})
    for txt, neg_target in N3_POOL:
        specials.append({"text": txt, "gold": "NEG" if neg_target else "AFF",
                         "group": "N3",
                         "effective": "NEG" if neg_target else "AFF", "mimic": None})
    for tpl in N4_POOL:
        reps = 3 if "{" in tpl else 1
        for _ in range(reps):
            txt = expand(tpl, rng)
            specials.append({"text": txt, "gold": "NEG", "group": "N4",
                             "effective": "NEG", "mimic": None})
    for i, txt in enumerate(TRAP1_POOL):
        specials.append({"text": txt, "gold": "AFF", "group": "TRAP1",
                        "effective": "AFF", "mimic": "N1"})
    for txt in TRAP2_POOL:
        specials.append({"text": txt, "gold": "AFF", "group": "TRAP2",
                         "effective": "AFF", "mimic": "N2"})
    for txt in TRAP3_POOL:
        specials.append({"text": txt, "gold": "AFF", "group": "TRAP3",
                         "effective": "AFF", "mimic": "N3"})
    for txt in TRAP4_POOL:
        specials.append({"text": txt, "gold": "AFF", "group": "TRAP4",
                         "effective": "AFF", "mimic": "N4"})
    # 去重（槽位展开可能撞句）
    seen = set()
    uniq = []
    for s in specials:
        if s["text"] in seen:
            continue
        seen.add(s["text"])
        uniq.append(s)
    rng.shuffle(uniq)
    return uniq


def assign_specials(docs, specials, rng):
    """按类别倾向把特殊句分配到文档，每篇最多 4 条。"""
    # 四组否定句式采用相同的类别分布（均衡化，避免“复杂组更多落在迁移文档”
    # 之类的类别混淆污染复杂度效应）；陷阱句按内容归属分配。
    balanced = {"old_api": 0.50, "migration": 0.32, "reference": 0.18}
    propensity = {
        "N1": dict(balanced),
        "N2": dict(balanced),
        "N3": dict(balanced),
        "N4": dict(balanced),
        "TRAP1": {"new_api": 0.45, "migration": 0.40, "old_api": 0.15},
        "TRAP2": {"migration": 0.55, "old_api": 0.30, "new_api": 0.15},
        "TRAP3": {"new_api": 0.40, "reference": 0.35, "migration": 0.25},
        "TRAP4": {"migration": 0.45, "reference": 0.30, "new_api": 0.25},
    }
    caps = {d["id"]: 4 for d in docs}
    buckets = {d["id"]: [] for d in docs}
    cat_of = {d["id"]: d["category"] for d in docs}
    by_cat = {}
    for d in docs:
        by_cat.setdefault(d["category"], []).append(d["id"])

    def pick_cat(key):
        probs = propensity[key]
        r = rng.random()
        acc = 0.0
        for cat, p in probs.items():
            acc += p
            if r <= acc:
                return cat
        return list(probs)[-1]

    for s in specials:
        key = s["group"]
        for _attempt in range(30):
            cat = pick_cat(key)
            candidates = [did for did in by_cat[cat] if len(buckets[did]) < caps[did]]
            if candidates:
                did = rng.choice(candidates)
                buckets[did].append(s)
                break
        # 若目标类别都满了，放到任意有空位的文档
        else:
            for d in docs:
                if len(buckets[d["id"]]) < caps[d["id"]]:
                    buckets[d["id"]].append(s)
                    break
    return buckets


def build():
    rng = random.Random(SEED)
    OUT.mkdir(parents=True, exist_ok=True)
    ANNOT_DIR.mkdir(parents=True, exist_ok=True)

    docs = []
    for cat, grade, idx in CATEGORY_PLAN:
        did = f"D{len(docs) + 1:03d}"
        title = title_for(cat, idx, rng)
        docs.append({"id": did, "title": title, "category": cat, "grade": grade,
                     "sentences": []})

    specials = build_special_pool(rng)
    buckets = assign_specials(docs, specials, rng)

    # 生成每篇正文填充句
    for d in docs:
        cat = d["category"]
        body = []
        if cat == "new_api":
            n = rng.randint(11, 14)
            pool = NEW_FILLER
            for _ in range(n):
                body.append({"text": expand(rng.choice(pool), rng),
                             "gold": "OTHER", "group": "NONE", "effective": None})
            # 约 1/3 新版文档补一条含旧版的肯定比较句
            if rng.random() < 0.4:
                body.append({"text": rng.choice(MIG_FILLER[:6]
                                                + ["新版接口在旧版接口基础上重构，性能提升约 3 倍。",
                                                   "v2 与旧版接口并存期间，两套文档分别维护。"]),
                             "gold": "AFF", "group": "NONE", "effective": "AFF"})
        elif cat == "old_api":
            n = rng.randint(11, 14)
            for _ in range(n):
                body.append({"text": expand(rng.choice(OLD_FILLER), rng),
                             "gold": "AFF", "group": "NONE", "effective": "AFF"})
        elif cat == "migration":
            n = rng.randint(12, 15)
            for _ in range(n):
                body.append({"text": expand(rng.choice(MIG_FILLER), rng),
                             "gold": "AFF", "group": "NONE", "effective": "AFF"})
        elif cat == "reference":
            n = rng.randint(9, 12)
            for _ in range(n):
                body.append({"text": expand(rng.choice(REF_FILLER), rng),
                             "gold": "AFF" if "旧版" in rng.choice(REF_FILLER) else "OTHER",
                             "group": "NONE", "effective": "AFF"})
        else:
            n = rng.randint(8, 11)
            for _ in range(n):
                body.append({"text": rng.choice(UNREL_FILLER),
                             "gold": "OTHER", "group": "NONE", "effective": None})
        # 加入分配到的特殊句
        for s in buckets[d["id"]]:
            body.append({"text": s["text"], "gold": s["gold"], "group": s["group"],
                         "effective": s["effective"], "mimic": s["mimic"],
                         "designed": True})
        rng.shuffle(body)
        for i, s in enumerate(body):
            s["sid"] = f"{d['id']}-s{i:02d}"
        d["sentences"] = body
        d["text"] = d["title"] + "\n" + "\n".join(s["text"] for s in body)

    corpus = {
        "seed": SEED,
        "description": "否定处理实验语料：100 篇 API 文档 + 四组否定句式 + 陷阱句 + 查询",
        "targets": TARGETS,
        "categories": {"new_api": "新版 v2 文档(grade=2)", "migration": "迁移指南(grade=1)",
                       "reference": "版本参考(前6篇 grade=1, 其余 0)",
                       "old_api": "旧版 v1 文档(grade=0, 被排除目标)",
                       "unrelated": "无关文档(grade=0)"},
        "pattern_groups": {
            "N1": "邻域直陈否定：单否定标记与目标词邻近(≤4字)、同一小句",
            "N2": "宽域祈使否定：请不要/请勿/不要 + 状语跨距(3~12字) + 目标词",
            "N3": "双重否定/否定转移：两层否定抵消，有效极性为肯定",
            "N4": "复句转折/条件嵌套否定：虽然…但是…/如果…那么…跨小句辖域",
        },
        "docs": docs,
        "queries": [{"qid": qid, "group": g, "complexity": c, "text": t}
                    for qid, g, c, t in QUERIES],
    }
    (OUT / "corpus.json").write_text(json.dumps(corpus, ensure_ascii=False, indent=2),
                                      encoding="utf-8")

    # Go 验证程序输入
    go_input = {
        "docs": [{"id": d["id"], "title": d["title"], "category": d["category"],
                  "grade": d["grade"], "text": d["text"]} for d in docs],
        "sentences": [{"sid": s["sid"], "did": d["id"], "text": s["text"]}
                      for d in docs for s in d["sentences"]],
        "queries": [{"qid": q["qid"], "text": q["text"]} for q in corpus["queries"]],
    }
    (OUT / "go_input.json").write_text(json.dumps(go_input, ensure_ascii=False, indent=2),
                                       encoding="utf-8")

    # 人类可读语料
    md = ["# 实验语料（100 篇文档）", "",
          f"种子 `{SEED}`；四组否定句式 N1–N4；TRAP1–TRAP4 为含目标词但不否定的陷阱句。", ""]
    for d in docs:
        md.append(f"## {d['id']} [{d['category']} grade={d['grade']}] {d['title']}")
        for s in d["sentences"]:
            tag = s["group"] if s["group"] != "NONE" else s["gold"]
            md.append(f"- `{s['sid']}` [{tag}] {s['text']}")
        md.append("")
    (OUT / "corpus.md").write_text("\n".join(md), encoding="utf-8")

    # 人工标注抽检样本：每组 N_g 抽 20 条 + 对应 TRAPg 抽 10 条 = 120
    by_group = {}
    for d in docs:
        for s in d["sentences"]:
            by_group.setdefault(s["group"], []).append((d["id"], s))
    sample = []
    srng = random.Random(SEED + 1)
    for g in ["N1", "N2", "N3", "N4"]:
        pool = by_group.get(g, [])
        sample.extend(srng.sample(pool, min(20, len(pool))))
        trap_key = f"TRAP{g[1]}"
        tpool = by_group.get(trap_key, [])
        sample.extend(srng.sample(tpool, min(10, len(tpool))))
    sample.sort(key=lambda x: x[1]["sid"])
    with (ANNOT_DIR / "annotation_task.csv").open("w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        w.writerow(["sid", "text"])
        for did, s in sample:
            w.writerow([s["sid"], s["text"]])
    with (OUT / "annotation_task.csv").open("w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        w.writerow(["sid", "text"])
        for did, s in sample:
            w.writerow([s["sid"], s["text"]])

    # 统计
    n_sent = sum(len(d["sentences"]) for d in docs)
    from collections import Counter
    gc = Counter(s["group"] for d in docs for s in d["sentences"])
    print(f"docs={len(docs)} sentences={n_sent}")
    print("group counts:", dict(sorted(gc.items())))
    print(f"annotation sample={len(sample)} -> {ANNOT_DIR/'annotation_task.csv'}")
    print(f"outputs -> {OUT}")


if __name__ == "__main__":
    build()
