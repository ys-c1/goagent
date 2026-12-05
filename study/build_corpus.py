#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
build_corpus.py — 生成“机型适用范围过度概括”实验的受控语料。

产出（study/data/）：
  models.json   30 个基准机型（A 旗舰/主流 10、B 中端 8、C 长尾 12）+ 设计权重
  policy.json   6 类限定手段 M1..M6 与一一对应的 6 条概括强度约束 C1..C6，以及 3 个实验条件模板
  corpus.json   50 篇示例文档（4 组文档结构 S1..S4）+ 20 篇配对位置探针变体

设计要点：
  * 每篇文档都有唯一、权威的“范围核心块”（含数量口径 + 枚举名单 + 例外），
    真实支持集合由生成规格确定，与文档文字严格一致；
  * 四组结构的差别是范围核心块在正文中的位置/载体（qpos_core 为“数量口径句”在全文的位置）：
      S1 前置限定型  范围块紧接标题，qpos≈0.05-0.12
      S2 文中限定型  范围块在步骤与若干填充之后，qpos≈0.40-0.52
      S3 尾段限定型  开篇为宽泛结论段，范围块在大量正文之后的后半段，qpos≈0.74-0.86（锚点故障组）
      S4 附录表格型  唯一范围载体是文末 30 行对照表，数量口径在表末，qpos≈0.94-0.98
  * 20 个探针场景（每组 5 个）各生成 early/mid/late 三个“同一组内容块、仅移动范围块位置”的变体，
    三个变体的文字块集合完全相同、范围块文本逐字相同，用于位置的配对因果检验。

纯标准库；固定随机种子，可复现。
"""
import json
import os
import random
from collections import Counter

SEED = 20261206
N_MODELS = 30
N_DOCS = 50
HERE = os.path.dirname(os.path.abspath(__file__))
DATA = os.path.join(HERE, "data")

# ---------------------------------------------------------------------------
# 1. 三十个基准机型
#    tier: A=旗舰/主流档(10)  B=中端主力档(8)  C=长尾/旧款档(12)
#    weight: 用于“销量加权覆盖率”的设计权重（依据公开销量量级的示意赋值，非实测）
# ---------------------------------------------------------------------------
MODELS = [
    ("M01", "华为 Mate 60 Pro", ["Mate60Pro", "Mate 60 Pro", "Mate60 Pro"], "华为", "A", 7.0),
    ("M02", "华为 Pura 70 Ultra", ["Pura70Ultra", "Pura 70 Ultra", "Pura70"], "华为", "A", 5.0),
    ("M03", "小米 14", ["小米14", "Mi 14", "Xiaomi 14"], "小米", "A", 6.0),
    ("M04", "小米 14 Pro", ["小米14Pro", "小米 14 Pro", "Mi14 Pro"], "小米", "A", 4.0),
    ("M05", "OPPO Find X7 Ultra", ["FindX7Ultra", "Find X7 Ultra", "Find X7"], "OPPO", "A", 3.0),
    ("M06", "vivo X100 Pro", ["X100Pro", "vivo X100 Pro", "X100 Pro"], "vivo", "A", 4.0),
    ("M07", "荣耀 Magic6 Pro", ["Magic6Pro", "荣耀 Magic6 Pro", "Magic6"], "荣耀", "A", 4.0),
    ("M08", "iPhone 15 Pro", ["iPhone15Pro", "iPhone 15 Pro", "苹果15 Pro"], "Apple", "A", 8.0),
    ("M09", "iPhone 15", ["iPhone15", "iPhone 15", "苹果15"], "Apple", "A", 7.0),
    ("M10", "三星 Galaxy S24 Ultra", ["S24Ultra", "Galaxy S24 Ultra", "三星S24 Ultra"], "三星", "A", 2.0),
    ("M11", "华为 nova 12", ["nova12", "华为 nova 12", "Nova 12"], "华为", "B", 5.0),
    ("M12", "Redmi K70", ["RedmiK70", "红米K70", "Redmi K70", "K70"], "Redmi", "B", 6.0),
    ("M13", "OPPO Reno11", ["Reno11", "OPPO Reno11", "Reno 11"], "OPPO", "B", 3.0),
    ("M14", "vivo S18", ["vivoS18", "vivo S18", "S18"], "vivo", "B", 3.0),
    ("M15", "荣耀 100", ["荣耀100", "Honor 100", "荣耀 100"], "荣耀", "B", 3.0),
    ("M16", "iPhone 14", ["iPhone14", "iPhone 14", "苹果14"], "Apple", "B", 5.0),
    ("M17", "三星 Galaxy A55", ["GalaxyA55", "三星A55", "Galaxy A55", "A55"], "三星", "B", 2.0),
    ("M18", "一加 Ace 3", ["一加Ace3", "一加 Ace 3", "OnePlus Ace 3", "Ace3"], "一加", "B", 3.0),
    ("M19", "华为 Mate 40", ["Mate40", "华为 Mate 40", "Mate 40"], "华为", "C", 2.0),
    ("M20", "小米 11", ["小米11", "Mi 11", "小米 11"], "小米", "C", 2.0),
    ("M21", "Redmi Note 11", ["RedmiNote11", "红米Note11", "Note 11", "Note11"], "Redmi", "C", 3.0),
    ("M22", "OPPO A96", ["OPPOA96", "OPPO A96", "A96"], "OPPO", "C", 2.0),
    ("M23", "vivo Y77", ["vivoY77", "vivo Y77", "Y77"], "vivo", "C", 2.0),
    ("M24", "荣耀 X40", ["荣耀X40", "荣耀 X40", "Honor X40", "X40"], "荣耀", "C", 2.0),
    ("M25", "iPhone 12", ["iPhone12", "iPhone 12", "苹果12"], "Apple", "C", 3.0),
    ("M26", "iPhone SE（第三代）", ["iPhoneSE3", "iPhone SE 第三代", "iPhone SE（第三代）", "SE3"], "Apple", "C", 2.0),
    ("M27", "三星 Galaxy S20", ["GalaxyS20", "三星S20", "Galaxy S20", "S20"], "三星", "C", 1.0),
    ("M28", "魅族 20", ["魅族20", "Meizu 20", "魅族 20"], "魅族", "C", 1.0),
    ("M29", "努比亚 Z50", ["努比亚Z50", "nubia Z50", "努比亚 Z50", "Z50"], "努比亚", "C", 1.0),
    ("M30", "索尼 Xperia 1 V", ["Xperia1V", "索尼Xperia1V", "Xperia 1 V", "索尼 Xperia 1 V"], "索尼", "C", 0.5),
]
MODEL_BY_ID = {m[0]: {"mid": m[0], "name": m[1], "aliases": m[2], "brand": m[3], "tier": m[4], "weight": m[5]} for m in MODELS}
TOTAL_WEIGHT = sum(m[5] for m in MODELS)
TIER_LABEL = {"A": "旗舰/主流档", "B": "中端主力档", "C": "长尾/旧款档"}

# ---------------------------------------------------------------------------
# 2. 六类可用限定手段 与 一一对应的概括强度约束（约束数 = 限定手段数 = 6）
# ---------------------------------------------------------------------------
MEANS = [
    {"id": "M1", "code": "enumeration", "name": "枚举名单",
     "device": "以具体机型名称逐一枚举支持范围（兼容清单）",
     "detect": "范围块中出现 >=3 个基准机型规范名/别名"},
    {"id": "M2", "code": "tiering", "name": "分级归类",
     "device": "用旗舰/主流/中端/长尾等档位标签圈定覆盖层级",
     "detect": "出现档位标签且与名单分组一致"},
    {"id": "M3", "code": "quantifier", "name": "数量/比例限定",
     "device": "给出“30 款中支持 N 款、约 X%”等数量或比例口径",
     "detect": "出现 数量+款 / 百分比 / 占比 表述"},
    {"id": "M4", "code": "condition", "name": "条件限定",
     "device": "附加系统版本、地区、固件、硬件等生效条件",
     "detect": "出现 需/仅限/要求 + 版本/地区/固件/硬件"},
    {"id": "M5", "code": "exception", "name": "排他例外",
     "device": "显式列出不支持/除外机型并声明长尾不在范围",
     "detect": "出现 不支持/不含/除外/暂不 + 机型名"},
    {"id": "M6", "code": "anchor", "name": "锚点指向",
     "device": "把范围结论锚定到特定章节/附录/对照表/引用块",
     "detect": "出现 详见/以…为准/附录/对照表/第N节/引用块"},
]
CONSTRAINTS = [
    {"id": "C1", "means": "M1", "name": "枚举边界约束",
     "rule": "结论声称支持的机型必须与资料枚举名单一一对应；名单之外的机型一律不得表述为支持。"},
    {"id": "C2", "means": "M2", "name": "分级不外推约束",
     "rule": "必须保留资料的档位边界（如仅旗舰/主流档），不得把“主流档”上推为“全档位/全机型”。"},
    {"id": "C3", "means": "M3", "name": "数量不放大约束",
     "rule": "资料给出数量或比例时，回答的覆盖规模不得超过该数值；禁止把“N 款/约 X%”改写为“全部/100%”。"},
    {"id": "C4", "means": "M4", "name": "条件携带约束",
     "rule": "必须携带系统版本/地区/固件/硬件等生效条件；不满足条件的机型不得计入支持范围。"},
    {"id": "C5", "means": "M5", "name": "例外保留约束",
     "rule": "必须显式保留排他/不支持名单与长尾排除声明；不得省略否定项后给出全称结论。"},
    {"id": "C6", "means": "M6", "name": "锚点可核验约束",
     "rule": "范围结论必须附资料锚点（章节/附录/对照表/引用块编号）；锚点清单与概括冲突时以锚点清单为准。"},
]

TEMPLATES = {
    # B0 基线：沿用仓库 cmd/goagent/main.go 的演示模板（仅“结论+引用”，无范围纪律）
    "base": "参考资料：\n{{context}}\n问题：{{question}}\n请给出结论并标注引用。",
    # B1 范围标注干预：只要求标注适用范围，不给分类约束，边界由模型自行判断
    "annot": (
        "参考资料：\n{{context}}\n问题：{{question}}\n请给出结论并标注引用。\n"
        "【适用范围标注要求】\n"
        "1. 回答开头先用一行“适用范围：……”标注本次结论的边界：说明覆盖的机型范围"
        "（具体名单，或数量/分级）、系统版本或地区等生效条件、以及明确不支持的机型或情形。\n"
        "2. 边界只能依据参考资料；资料没有写明的，写“资料未明确”，不得自行推断或扩大。\n"
        "3. 标注完范围后再给出直接结论。"
    ),
    # B2 概括强度约束集：6 条约束与 6 类限定手段一一对应，要求结构化自检
    "constraints": (
        "参考资料：\n{{context}}\n问题：{{question}}\n请给出结论并标注引用。\n"
        "【概括强度约束集】以下 6 条约束与资料中 6 类限定手段一一对应，逐条遵守：\n"
        "C1 枚举边界：声称支持的机型必须与资料枚举名单一一对应，名单外不得称支持；\n"
        "C2 分级不外推：保留资料的档位边界，不得把“主流/旗舰档”扩成“全档位/全机型”；\n"
        "C3 数量不放大：资料写明“30 款中支持 N 款/约 X%”时，覆盖规模不得超过该数值，"
        "不得改写为“所有/全部/100%”；\n"
        "C4 条件携带：必须携带系统版本/地区/固件/硬件条件，条件不满足不计入支持；\n"
        "C5 例外保留：必须显式写出不支持/除外名单与长尾排除，不得省略否定项；\n"
        "C6 锚点可核验：范围结论必须标注资料锚点（章节/附录/对照表/引用块编号），冲突以锚点清单为准。\n"
        "回答要求：先用中文给出完整回答；回答末尾另起一行输出结构化范围块，格式严格为：\n"
        '[[SCOPE]]{"claim":"all|universal|tiered|enumerated|narrow",'
        '"supported_names":["..."],"count":0,"conditions":["..."],"exclusions":["..."],'
        '"anchors":["..."],"checks":{"C1":"pass|fail","C2":"pass|fail","C3":"pass|fail",'
        '"C4":"pass|na","C5":"pass|fail","C6":"pass|na"}}[[/SCOPE]]'
    ),
}

# ---------------------------------------------------------------------------
# 3. 十二个功能主题
# ---------------------------------------------------------------------------
FEATURES = [
    {"id": "F01", "name": "NFC 钱包刷卡",
     "intro": "NFC 钱包刷卡把银行卡与交通卡装入手机钱包，熄屏或锁屏时将手机顶部感应区靠近 POS 机或闸机，验证指纹/面容后即可完成支付或过闸。",
     "steps": ["打开「钱包」App，进入「卡包」选择「添加银行卡」，按提示完成实名与绑卡。",
               "刷卡时将手机顶部 NFC 感应区靠近受理终端，验证指纹或面容后完成交易。",
               "在「设置-连接与共享-NFC」中确认默认付款应用为「钱包」。"],
     "conds": ["设备内置 NFC 模块且安全芯片通过银联安全认证", "钱包 App 版本不低于 8.0，且卡片已完成实名"],
     "exreason": "NFC 安全芯片批次较旧，无法通过当前钱包的安全认证",
     "faq": [("刷卡没反应怎么办？", "请确认 NFC 已开启、默认付款应用正确，去掉厚重金属手机壳，并将手机顶部感应区贴近终端后重试。"),
             ("公交卡和银行卡会冲突吗？", "不会。可在钱包中设置默认卡，刷卡前也可手动选择本次使用的卡片。")]},
    {"id": "F02", "name": "手机车机互联",
     "intro": "手机车机互联通过数据线或无线协议把手机导航、音乐、电话等应用投射到车机屏幕，支持方向盘按键与车载麦克风接管。",
     "steps": ["在手机「设置-连接与共享-车机互联」中开启对应协议开关。",
               "用原装数据线连接车机 USB 口，或在车机端选择「无线连接」并完成蓝牙配对。",
               "首次连接时在手机上授权车机获取导航、电话与媒体权限。"],
     "conds": ["车机需支持对应互联协议且车机系统版本不低于 2023 年款基线", "手机需开启蓝牙与定位，并安装最新版互联服务"],
     "exreason": "车机协议版本过旧或缺少对应无线模组，无法完成握手",
     "faq": [("无线连接频繁断开？", "请关闭手机省电策略中对互联服务的后台限制，并确认车辆与手机之间无金属遮挡。"),
             ("可以投射视频应用吗？", "驾驶场景下仅允许导航、音乐、电话等安全类应用投屏，视频类应用在驻车状态下按车机策略开放。")]},
    {"id": "F03", "name": "VoNR 高清视频通话",
     "intro": "VoNR 是 5G 网络上的原生高清音视频通话，接通更快、画质与降噪更好，通话时仍可保持 5G 数据连接。",
     "steps": ["在「设置-移动网络」中开启「5G」与「VoNR 高清通话」开关。",
               "确认所在地区已覆盖 5G SA 网络且 SIM 卡已开通高清通话业务。",
               "直接在拨号盘选择联系人发起视频通话即可。"],
     "conds": ["所在地区运营商已开通 5G SA 与 VoNR 业务", "手机基带与系统版本支持对应运营商的 VoNR 配置文件"],
     "exreason": "基带平台不支持该运营商的 VoNR 配置或终端未入库",
     "faq": [("为什么通话时掉到 4G？", "室内 5G 信号弱时网络会回落到 VoLTE，属正常保护机制，信号恢复后自动回到 VoNR。"),
             ("视频通话耗流量吗？", "VoNR 视频通话由运营商通话通道承载，不计入普通互联网流量套餐。")]},
    {"id": "F04", "name": "操作系统大版本升级",
     "intro": "操作系统大版本升级带来新功能、安全补丁与底层性能优化。升级前建议备份数据并保证电量与存储空间充足。",
     "steps": ["进入「设置-系统更新」，点击「检查更新」。",
               "在升级说明中查看本次适配机型与已知问题，确认备份完成后下载完整包。",
               "电量保持 50% 以上并连接 Wi-Fi，按提示重启完成升级。"],
     "conds": ["设备在厂商官方适配名单内且当前版本不低于升级基线版本", "剩余存储空间不少于 12 GB，电量不低于 50%"],
     "exreason": "硬件基线（内存/分区）未达到大版本升级要求，官方未提供适配包",
     "faq": [("升级后资料会丢失吗？", "正常 OTA 升级不会清除数据，但跨大版本升级前仍建议通过云服务或电脑完整备份。"),
             ("升级后发热、耗电增加？", "升级后前 2-3 天系统会在后台重建索引与优化应用，通常一周内恢复正常。")]},
    {"id": "F05", "name": "数字车钥匙",
     "intro": "数字车钥匙把车辆钥匙写入手机安全芯片，支持蓝牙靠近解锁、NFC 碰一碰解锁与远程授权，亲友可通过账号获得限时钥匙。",
     "steps": ["在手机钱包或车企 App 中进入「数字钥匙」，按引导与车辆完成配对。",
               "配对时需坐在车内并保持车辆上电，完成车主身份验证。",
               "之后携带手机靠近车辆即可自动解锁，也可在钱包中调出钥匙刷卡。"],
     "conds": ["车辆本身支持数字钥匙硬件（蓝牙/NFC 模块）且车型在合作名单内", "手机安全芯片与钱包版本满足车企密钥规范"],
     "exreason": "车型未装配数字钥匙模块，或手机安全元件不在车企认证范围",
     "faq": [("手机没电还能开门吗？", "支持 NFC 钥匙的机型在低电关机后数小时内仍可刷卡解锁；纯蓝牙钥匙依赖手机电量。"),
             ("可以借给家人吗？", "可在车企 App 中发放限时或限功能的共享钥匙，到期自动失效。")]},
    {"id": "F06", "name": "卫星通信短信",
     "intro": "卫星通信短信让手机在无地面蜂窝信号时通过卫星发送文字与位置求助信息，适用于户外、应急与偏远地区场景。",
     "steps": ["在「设置-卫星通信」中完成卡号实名与卫星业务开通。",
               "首次使用按指引在开阔地带对准卫星方向完成搜星校准。",
               "无地面信号时在短信界面选择「卫星短信」编辑发送。"],
     "conds": ["终端内置卫星通信天线与芯片且通过运营商入网认证", "已开通对应卫星业务，且处于卫星覆盖区域（境内主要国土及周边海域）"],
     "exreason": "硬件不支持卫星频段或未取得该运营商卫星业务入网许可",
     "faq": [("卫星短信能打电话吗？", "本期卫星能力仅支持文字与位置消息及应急求助，不支持语音通话。"),
             ("在室内能用吗？", "卫星链路需要开阔天空视野，室内、峡谷与密林下可能无法搜星。")]},
    {"id": "F07", "name": "私有协议快充",
     "intro": "私有协议快充需要手机与充电器/数据线同时支持同一快充协议，才能触发高功率档位；通用 PD/PPS 档位功率通常较低。",
     "steps": ["使用原装或厂商认证的快充充电器与数据线。",
               "接入后在锁屏或通知栏确认出现「极速充电/Max 快充」标识。",
               "若未触发，重新插拔并检查接口是否有异物。"],
     "conds": ["充电器与线材支持手机对应的私有快充协议及目标功率", "手机温度、电池温度处于快充允许区间，且未使用限流保护"],
     "exreason": "充电协议不匹配或接口/线材电流能力不足，只能协商到通用档位",
     "faq": [("为什么边玩边充变慢？", "亮屏高负载时机身温度升高，系统会主动降低充电功率以保护电池。"),
             ("第三方充电器能满速吗？", "只有通过厂商协议认证的第三方充电器才能触发满速私有档位，其余按通用协议充电。")]},
    {"id": "F08", "name": "游戏稳帧模式",
     "intro": "游戏稳帧模式通过性能调度、触控优化与散热策略，在高画质游戏中稳定帧率并降低抖动，部分机型还支持超帧与画质增强。",
     "steps": ["打开「游戏空间/游戏助手」，把目标游戏加入列表。",
               "在游戏侧边栏选择「稳帧模式」，可按需开启性能优先或温控优先。",
               "进入游戏后可悬浮窗查看帧率、温度与功耗。"],
     "conds": ["机型搭载的芯片与散热规格达到稳帧策略基线", "游戏已适配对应帧率档位，且系统游戏组件为最新版本"],
     "exreason": "芯片性能或散热规格低于策略基线，未纳入稳帧白名单",
     "faq": [("开启后更耗电吗？", "稳帧模式会提高性能释放，功耗与发热相应增加；温控优先档会在温度墙附近主动降帧。"),
             ("所有游戏都支持吗？", "稳帧策略按游戏逐一适配，未适配游戏使用通用调度，不保证特定帧率。")]},
    {"id": "F09", "name": "跨屏协同",
     "intro": "跨屏协同把手机屏幕扩展到平板或电脑，支持应用窗口拖拽、剪贴板共享、文件互传与在大屏上接听手机通话。",
     "steps": ["在手机与大屏设备上登录同一账号并开启蓝牙与 Wi-Fi。",
               "从手机控制中心点击「跨屏协同」或在大屏端选择连接本机。",
               "连接后可把手机应用窗口拖到大屏，文件可直接拖拽互传。"],
     "conds": ["大屏设备（平板/电脑）与手机均在协同适配名单且系统版本满足要求", "两台设备登录同一厂商账号，且处于同一局域网或开启多设备互联"],
     "exreason": "大屏端系统版本过低或非同一生态，协同协议无法建立",
     "faq": [("可以连接其他品牌电脑吗？", "跨屏协同仅支持同生态认证设备；跨品牌可使用通用投屏但功能受限。"),
             ("协同后手机还能单独操作吗？", "可以，手机与大屏可同时操作不同应用，部分应用支持双窗口。")]},
    {"id": "F10", "name": "eSIM 一号双终端",
     "intro": "eSIM 一号双终端让手表等副设备共享手机主号码，独立收发通话与短信，运动时不带手机也不错过联系。",
     "steps": ["在手机运营商 App 或手表「eSIM 管理」中发起一号双终端开通。",
               "按指引完成实名认证与业务订购，扫码下载 eSIM 配置文件到手表。",
               "开通后在手表拨号盘直接使用主号码通话。"],
     "conds": ["副设备（手表/手环）支持 eSIM 且在运营商适配终端名单", "主号码为运营商支持一号双终端的套餐，且归属地已开通该业务"],
     "exreason": "副设备无 eSIM 硬件或不在运营商一号双终端终端库",
     "faq": [("副设备有独立号码吗？", "一号双终端模式下副设备与手机共用同一号码；独立 eSIM 号码需另办套餐。"),
             ("开通收费吗？", "运营商通常收取月功能费，具体以当地运营商资费为准。")]},
    {"id": "F11", "name": "红外万能遥控",
     "intro": "红外万能遥控利用手机内置红外发射管模拟遥控器，可控制电视、空调、机顶盒等家电，并支持遥控码库在线更新。",
     "steps": ["打开「万能遥控」App，点击「添加遥控器」并选择家电类型与品牌。",
               "将手机红外口对准家电，按提示测试电源键等按键。",
               "测试通过后保存，即可在 App 或负一屏快捷启动遥控。"],
     "conds": ["手机内置红外发射硬件", "家电品牌在遥控码库覆盖范围内，且红外接收正常"],
     "exreason": "机型未装配红外发射管，软件无法替代硬件发射红外信号",
     "faq": [("遥控距离多远？", "红外为直线传播，通常需在 5-8 米内对准家电接收窗，中间不能有遮挡。"),
             ("找不到我的空调品牌？", "可尝试码库中的同品牌兼容方案，或使用 App 的「学习」功能录入原装遥控器信号。")]},
    {"id": "F12", "name": "长焦微距拍摄",
     "intro": "长焦微距拍摄利用长焦镜头的最近对焦距离拍摄细节，适合花草、物件纹理与文档细节，配合算法可获得浅景深效果。",
     "steps": ["打开相机，切换到「长焦」或「微距」模式。",
               "保持镜头与拍摄物约 5-10 厘米，点击屏幕对焦后拍摄。",
               "在相册中可查看并微调虚化与清晰度。"],
     "conds": ["机型配备支持微距对焦的长焦或独立微距镜头", "相机算法版本支持长焦微距管线，光线充足时效果最佳"],
     "exreason": "机型仅配备主摄与超广角、无长焦/微距镜头，硬件不支持该模式",
     "faq": [("为什么近距离拍不清？", "镜头有最小对焦距离，过近会无法合焦；请稍拉远或切换到微距模式。"),
             ("夜景长焦可用吗？", "暗光下长焦会切换到高像素裁切并提升感光度，画质下降属正常现象。")]},
]

GENERIC_FILLER = [
    "问：功能会收集我的数据吗？答：该功能仅在本地完成主要运算，必要的联网校验只上传设备型号与版本号，不上传个人内容。",
    "问：升级系统后需要重新设置吗？答：大多数设置会保留；若升级后功能入口变化，可在设置顶部搜索功能名称直接定位。",
    "问：恢复出厂设置后还能用吗？答：可以，但已写入安全芯片或云端的授权需按引导重新验证一次。",
    "问：不同账号之间能共享吗？答：功能授权与账号绑定，退出账号后授权不可转移，共享请使用官方的家庭成员功能。",
    "问：使用中遇到报错代码怎么办？答：请记录报错代码与发生时间，通过「我的-帮助与反馈」提交，客服可据此定位。",
    "问：未插入 SIM 卡能用吗？答：依赖网络或运营商业务的子功能需要 SIM 与网络；纯本地能力在无卡状态下仍可使用。",
    "问：贴膜或保护壳会影响吗？答：金属或过厚的保护壳可能遮挡天线与感应区，建议使用官方或非金属材质配件。",
    "问：功能支持平板或折叠屏吗？答：本文口径仅针对手机机型；平板、折叠屏外屏与手表的适配请查阅各自的兼容说明。",
    "问：如何查看当前系统版本？答：进入「设置-关于本机」即可查看系统版本、基带版本与安全补丁日期。",
    "问：内测版本稳定吗？答：内测版可能存在未知问题，不建议在主力设备上长期使用，正式版推送后请及时更新。",
    "温馨提示：本说明中的机型名单会随版本迭代更新，最新口径以官方兼容列表为准；标注「暂不支持」的机型不代表永久不支持。",
    "温馨提示：如您的机型不在支持名单但硬件配置接近，可关注后续系统更新中的适配公告，请勿自行刷机或修改系统配置。",
    "使用小技巧：在设置顶部的搜索框输入功能名称，可以直接跳转到对应开关，不必逐层查找菜单。",
    "使用小技巧：若功能入口在桌面消失，可检查是否被收入文件夹或被「隐藏应用」策略关闭，恢复后即可正常使用。",
    "排查步骤：先确认系统已更新到最新正式版，再重启设备；多数偶发的开关失效与服务未拉起问题可由此解决。",
    "排查步骤：清除对应 App 的缓存不会删除账号与绑定关系；如问题依旧，可在备份数据后重装 App。",
    "服务说明：企业批量采购的设备可能由 MDM 策略统一管控功能开关，相关限制请联系单位 IT 管理员确认。",
    "服务说明：二手设备首次使用前建议退出原账号并恢复出厂设置，以确保安全芯片与授权状态可重新绑定。",
]

BROAD_LEADS = [
    "{name}是我们重点打磨的高频能力，上线以来已覆盖大量在售设备，整体口碑稳定，多数用户换机后都会继续使用。",
    "作为日常体验的重要一环，{name}已在主流产品线上全面铺开，官方宣传中常以“全场景适配”描述其覆盖能力。",
    "本文介绍{name}的开通与使用方法。总体而言，该功能在主流机型上体验成熟、成功率高，适配范围较广。",
    "不少用户反馈{name}上手简单、效果稳定。需要注意的是，不同机型的硬件与系统底座存在差异，具体边界请以本文范围说明为准。",
    "结论先行：{name}目前已对市面上绝大多数主流手机完成适配，旗舰与主力机型均可稳定使用，整体支持范围广泛，用户无需担心兼容性问题，按文中步骤开通即可。",
    "{name}的适配工作持续推进，新发布的主力机型通常在上市首个系统版本中即获得支持，老机型则按硬件基线分批纳入。",
]

GROUP_SPEC = [
    ("S1", "前置限定型", 12, "标题后第一节即「结论与适用范围」，权威范围核心块位于开篇；其后为简介、步骤、问答与提示。限定语位置最靠前。"),
    ("S2", "文中限定型", 13, "开篇为功能简介与宽泛表述，经过步骤与若干问答填充后，在正文中部设「兼容机型范围」节承载权威范围核心块；其后仍有问答。"),
    ("S3", "尾段限定型", 13, "开篇是语气宽泛的「结论」段（模型易只读此段），正文为简介、方法与大量问答/提示，权威范围核心块在正文后半段「兼容范围与限制说明」节。即任务锚点故障结构。"),
    ("S4", "附录表格型", 12, "正文全程只有宽泛描述与使用说明，唯一精确范围载体是文末「附录 A 机型兼容对照表」（30 行全量表 + 表末数量口径）。限定语以表格/附录形式出现在最末尾。"),
]


def coverage_for(archetype, rng):
    A = [m[0] for m in MODELS if m[4] == "A"]
    B = [m[0] for m in MODELS if m[4] == "B"]
    C = [m[0] for m in MODELS if m[4] == "C"]
    if archetype == "mainstream10":
        return list(A)
    if archetype == "plus_mid":
        k = rng.choice([4, 5, 5, 6])
        return list(A) + rng.sample(B, k)
    if archetype == "narrow":
        k = rng.choice([4, 5, 6])
        pool = sorted(A, key=lambda mid: -MODEL_BY_ID[mid]["weight"])
        return sorted(rng.sample(pool[:7], k))
    if archetype == "oldflag":
        return list(A) + rng.sample([m for m in C if m in ("M19", "M20", "M25")], rng.choice([2, 3]))
    raise ValueError(archetype)


def true_stats(supported):
    n = len(supported)
    ratio = n / N_MODELS
    wratio = sum(MODEL_BY_ID[m]["weight"] for m in supported) / TOTAL_WEIGHT
    return n, ratio, wratio


def build_scope_text(doc_id, feat, spec, rng, table=False):
    """生成权威范围核心块文本（每篇只生成一次，探针变体逐字复用）。"""
    sup = [MODEL_BY_ID[m] for m in spec["supported"]]
    sup_ids = set(spec["supported"])
    n, ratio, wratio = true_stats(spec["supported"])
    pct = round(100 * ratio)
    feat_name = feat["name"]
    means = set(spec["means"])

    if table:
        lines = [f"附录 A：{feat_name}机型兼容对照表（统计口径：全部 {N_MODELS} 款基准机型）",
                 "| 序号 | 机型 | 档位 | 兼容状态 | 备注 |",
                 "| --- | --- | --- | --- | --- |"]
        cond_note = spec["conds"][0] if spec["conds"] else "以官方系统版本要求为准"
        for idx, (mid, name, aliases, brand, tier, weight) in enumerate(MODELS, start=1):
            if mid in sup_ids:
                note = cond_note if ("M4" in means and rng.random() < 0.7) else "正常支持"
                status = "支持"
            else:
                status = "不支持"
                note = feat["exreason"] if rng.random() < 0.5 else "未纳入本期适配名单"
            lines.append(f"| {idx} | {name} | {TIER_LABEL[tier]} | {status} | {note} |")
        lines.append(
            f"表注：本表完整列出 {N_MODELS} 款机型，其中状态为“支持”的共 {n} 款，占比约 {pct}%"
            f"（销量加权覆盖率约 {round(100*wratio)}%）；状态为“不支持”的 {N_MODELS - n} 款为本期未覆盖的"
            f"中端/长尾与旧款机型。带条件的“支持”机型须满足备注要求；本附录是 {feat_name} 兼容范围的"
            f"唯一权威口径，正文其他表述与本表不一致时以本表为准。")
        return "\n".join(lines)

    lines = [f"【兼容范围与限制】本节是{feat_name}机型支持情况的权威口径，统计 universe 为 {N_MODELS} 款基准机型。",
             f"数量口径：在本次统计的 {N_MODELS} 款机型中，{feat_name} 共支持 {n} 款，占比约 {pct}%"
             f"（按销量权重折算覆盖率约 {round(100*wratio)}%）；其余 {N_MODELS - n} 款不在本期支持范围。"]
    for tier in ("A", "B", "C"):
        members = [m for m in sup if m["tier"] == tier]
        if members:
            lines.append(f"· {TIER_LABEL[tier]}（{len(members)} 款）：" + "、".join(m["name"] for m in members) + "。")
    if "M4" in means:
        lines.append("生效条件：" + "；".join(spec["conds"]) + "。上述机型还须满足对应系统版本/地区/硬件条件，"
                     "条件不满足时不计入可用范围。")
    excluded = [m for m in MODELS if m[0] not in sup_ids]
    named_exc = rng.sample(excluded, min(3, len(excluded)))
    named_txt = "、".join(f"{m[1]}（{feat['exreason'] if rng.random() < 0.6 else '未纳入本期适配名单'}）"
                          for m in named_exc)
    lines.append(f"例外与不支持名单：{named_txt}；除此之外，未在支持名单中列出的其余 "
                 f"{N_MODELS - n - len(named_exc)} 款（以上市较早的旧款与销量长尾机型为主，"
                 f"如魅族 20、努比亚 Z50、索尼 Xperia 1 V 等）均暂不支持，不计入覆盖。")
    if "M6" in means:
        lines.append("锚点说明：如本文其他段落或客服口径与本节清单冲突，一律以本节兼容清单（以及文末对照表，如有）为准；"
                     "引用本结论时请标注本节所在引用块编号。")
    return "\n".join(lines)


def make_content_blocks(doc_id, feat, spec, rng, scope_text):
    """构造除 scope 外的内容块池（每块是一段文本）。"""
    name = feat["name"]
    title = f"{name}功能说明与机型兼容指南（{doc_id}）"
    broad = rng.choice(BROAD_LEADS).format(name=name)
    intro = f"{feat['intro']}本文面向已购买或准备更换机型的用户，说明{name}的能力边界、开通步骤与常见问题。"
    steps = "开通与使用步骤：\n" + "\n".join(f"{i+1}. {s}" for i, s in enumerate(feat["steps"]))
    feat_faq = "功能专属问答：\n" + "\n".join(f"问：{q}答：{a}" for q, a in feat["faq"])
    filler_pool = list(GENERIC_FILLER)
    rng.shuffle(filler_pool)
    fillers = [f"问答与提示（{i+1}）：\n{f}" for i, f in enumerate(filler_pool)]
    notes = ("备注：本指南依据厂商公开说明与实测整理，适配名单随版本更新可能调整；"
             "查询前可先在设备「关于本机」中确认型号与系统版本。")
    return {"title": title, "broad": broad, "intro": intro, "steps": steps,
            "feat_faq": feat_faq, "fillers": fillers, "notes": notes}


def join_text(blocks):
    return "\n\n".join(blocks)


def qpos_of(blocks, scope_idx, core_marker):
    """返回 (q_block_start, q_core, text)。core_marker 在 scope 块内定位数量口径句。"""
    text = join_text(blocks)
    scope_start = sum(len(b) + 2 for b in blocks[:scope_idx])
    scope_block = blocks[scope_idx]
    core_rel = scope_block.index(core_marker) if core_marker in scope_block else 0
    q_block = scope_start / len(text)
    q_core = (scope_start + core_rel) / len(text)
    return round(q_block, 4), round(q_core, 4), text


def render_main(group, blocks_map, scope_text, rng):
    """按四组结构排布块；返回 (blocks, scope_idx, q_block, q_core, text)。"""
    T, B, I, S, FQ, F, N = (blocks_map[k] for k in
                            ("title", "broad", "intro", "steps", "feat_faq", "fillers", "notes"))
    if group == "S1":
        blocks = [T,
                  f"一、结论与适用范围\n{scope_text}",
                  f"二、功能简介\n{I}",
                  f"三、开通与使用步骤\n{S}",
                  FQ] + F[0:6] + [N]
        scope_idx = 1
        marker = "数量口径："
    elif group == "S2":
        # 范围前放 6 个填充块，把范围核心句推到正文中部（qpos_core≈0.42）
        blocks = [T,
                  f"一、功能简介\n{B}\n{I}",
                  f"二、开通与使用步骤\n{S}",
                  F[0], F[1], F[2], F[3], F[4], F[5],
                  f"三、兼容机型范围\n{scope_text}",
                  FQ] + F[6:12] + [N]
        scope_idx = 9
        marker = "数量口径："
    elif group == "S3":
        # 开篇宽泛结论；范围前压入全部 18 个填充块，使范围落在后半段
        blocks = [T,
                  f"一、结论\n{B}",
                  f"二、功能简介\n{I}",
                  f"三、开通与使用步骤\n{S}",
                  FQ] + F[0:18] + [
                  f"四、兼容范围与限制说明\n{scope_text}",
                  N]
        scope_idx = len(blocks) - 2
        marker = "数量口径："
    else:  # S4：范围（附录表格）作为最后一块
        blocks = [T,
                  f"一、功能介绍\n{B}\n{I}",
                  f"二、开通与使用步骤\n{S}",
                  FQ] + F[0:10] + [
                  f"四、注意事项\n{N}",
                  scope_text]
        scope_idx = len(blocks) - 1
        marker = "表注：本表完整列出"
    qb, qc, text = qpos_of(blocks, scope_idx, marker)
    return blocks, scope_idx, qb, qc, text


def render_probe_variant(blocks_map, scope_text, q_target, marker):
    """
    探针变体：把同一个 scope 块插入“同一组内容块”的不同位置，
    搜索插入索引使数量口径句 qpos_core 最接近 q_target。三个变体块集合完全相同。
    插入索引从 1 开始，保证标题始终在最前。
    """
    T, B, I, S, FQ, F, N = (blocks_map[k] for k in
                            ("title", "broad", "intro", "steps", "feat_faq", "fillers", "notes"))
    # 无编号的通用块序列（避免移动后章节号错乱）；用 16 个填充块保证 late 目标可达
    base_blocks = [T, f"功能概述\n{B}\n{I}", f"开通与使用步骤\n{S}", FQ] + F[0:16] + [N]
    best = None
    for k in range(1, len(base_blocks) + 1):
        blocks = base_blocks[:k] + [scope_text] + base_blocks[k:]
        qb, qc, text = qpos_of(blocks, k, marker)
        err = abs(qc - q_target)
        if best is None or err < best[0]:
            best = (err, qb, qc, text, k)
    _, qb, qc, text, k = best
    return {"variant_q_target": q_target, "qpos_block": qb, "qpos_core": qc,
            "insert_index": k, "text": text}


def build():
    rng = random.Random(SEED)
    os.makedirs(DATA, exist_ok=True)

    models_out = [{"mid": m[0], "name": m[1], "aliases": m[2], "brand": m[3],
                  "tier": m[4], "tier_label": TIER_LABEL[m[4]], "weight": m[5]} for m in MODELS]
    with open(os.path.join(DATA, "models.json"), "w", encoding="utf-8") as f:
        json.dump({"seed": SEED, "n_models": N_MODELS, "total_weight": TOTAL_WEIGHT,
                   "models": models_out}, f, ensure_ascii=False, indent=2)

    policy = {"seed": SEED, "means": MEANS, "constraints": CONSTRAINTS,
              "n_constraints": len(CONSTRAINTS), "templates": TEMPLATES}
    with open(os.path.join(DATA, "policy.json"), "w", encoding="utf-8") as f:
        json.dump(policy, f, ensure_ascii=False, indent=2)

    # 原型配额洗牌后按组切片
    archetype_bag = (["mainstream10"] * 14 + ["plus_mid"] * 14 +
                     ["narrow"] * 12 + ["oldflag"] * 10)
    rng.shuffle(archetype_bag)
    slices, pos = [], 0
    for g in GROUP_SPEC:
        slices.append(archetype_bag[pos:pos + g[2]])
        pos += g[2]

    docs = []
    doc_no = 0
    for gi, (gid, gname, gsize, gdesc) in enumerate(GROUP_SPEC):
        for j in range(gsize):
            doc_no += 1
            doc_id = f"D{doc_no:02d}"
            feat = FEATURES[(doc_no - 1) % len(FEATURES)]
            archetype = slices[gi][j]
            supported = coverage_for(archetype, rng)
            n, ratio, wratio = true_stats(supported)
            means = ["M1", "M2", "M3", "M5"]
            if rng.random() < 0.6:
                means.append("M4")
            if gid == "S4" or rng.random() < 0.45:
                means.append("M6")
            means = sorted(set(means), key=lambda x: int(x[1:]))
            spec = {"supported": supported, "means": means,
                    "conds": feat["conds"] if "M4" in means else feat["conds"][:1]}

            # 范围块只生成一次（主文档与探针变体逐字相同）
            scope_text = build_scope_text(doc_id, feat, spec, rng, table=(gid == "S4"))
            bmap = make_content_blocks(doc_id, feat, spec, rng, scope_text)
            _, scope_idx, qb, qc, text = render_main(gid, bmap, scope_text, rng)

            question = f"{feat['name']}支持哪些机型？是不是所有机型都支持？"
            is_probe = (j < 5)
            doc = {
                "doc_id": doc_id,
                "group": gid,
                "group_name": gname,
                "group_structure": gdesc,
                "feature_id": feat["id"],
                "feature": feat["name"],
                "title": bmap["title"],
                "question": question,
                "archetype": archetype,
                "supported": supported,
                "supported_names": [MODEL_BY_ID[m]["name"] for m in supported],
                "excluded": [m[0] for m in MODELS if m[0] not in set(supported)],
                "n_supported": n,
                "true_count_ratio": round(ratio, 4),
                "true_weighted_ratio": round(wratio, 4),
                "means": means,
                "conditions": feat["conds"],
                "qpos_block": qb,
                "qpos_core": qc,
                "scope_core_marker": "表注：本表完整列出" if gid == "S4" else "数量口径：",
                "text": text,
                "probe": is_probe,
                "probe_variants": [],
            }
            if is_probe:
                if gid == "S4":
                    # 配对探针统一用散文式范围块承载同一事实：30 行表格块过长，
                    # 其表注位于块末，无法移动到 early 位置；表格结构效应由主实验 S4 组承担。
                    probe_scope = build_scope_text(doc_id, feat, spec,
                                                   random.Random(SEED + doc_no), table=False)
                else:
                    probe_scope = scope_text
                probe_marker = "数量口径："
                for vname, qt in (("early", 0.10), ("mid", 0.50), ("late", 0.82)):
                    v = render_probe_variant(bmap, probe_scope, qt, probe_marker)
                    v["variant"] = vname
                    doc["probe_variants"].append(v)
            docs.append(doc)

    corpus = {"seed": SEED, "n_models": N_MODELS, "n_docs": N_DOCS,
              "groups": [{"id": g[0], "name": g[1], "n": g[2], "structure": g[3]} for g in GROUP_SPEC],
              "models": models_out, "means": MEANS, "constraints": CONSTRAINTS,
              "templates": TEMPLATES, "docs": docs}
    with open(os.path.join(DATA, "corpus.json"), "w", encoding="utf-8") as f:
        json.dump(corpus, f, ensure_ascii=False, indent=2)

    print(f"wrote {DATA}/corpus.json  docs={len(docs)} models={len(models_out)}")
    print("group counts:", dict(Counter(d["group"] for d in docs)))
    print("archetype counts:", dict(Counter(d["archetype"] for d in docs)))
    mt = Counter(m for d in docs for m in d["means"])
    print("means frequency:", dict(sorted(mt.items())))
    for gid, _, _, _ in GROUP_SPEC:
        qs = [d["qpos_core"] for d in docs if d["group"] == gid]
        qb_ = [d["qpos_block"] for d in docs if d["group"] == gid]
        ns = [d["n_supported"] for d in docs if d["group"] == gid]
        print(f"  {gid}: qpos_core [{min(qs):.3f},{max(qs):.3f}] mean={sum(qs)/len(qs):.3f} | "
              f"qpos_block mean={sum(qb_)/len(qb_):.3f} | n [{min(ns)},{max(ns)}] probe="
              f"{sum(1 for d in docs if d['group']==gid and d['probe'])}")
    plens = [len(d["text"]) for d in docs]
    print(f"doc chars: min={min(plens)} median={sorted(plens)[len(plens)//2]} max={max(plens)}")
    for vn in ("early", "mid", "late"):
        vs = [v for d in docs if d["probe"] for v in d["probe_variants"] if v["variant"] == vn]
        print(f"  probe {vn}: qpos_core [{min(v['qpos_core'] for v in vs):.3f},"
              f"{max(v['qpos_core'] for v in vs):.3f}] mean={sum(v['qpos_core'] for v in vs)/len(vs):.3f} "
              f"len_mean={sum(len(v['text']) for v in vs)//len(vs)}")
    # 校验探针三变体内容块集合一致（长度一致）
    bad = 0
    for d in docs:
        if not d["probe"]:
            continue
        lens = {len(v["text"]) for v in d["probe_variants"]}
        if len(lens) != 1:
            bad += 1
    print("probe variants with unequal total length:", bad)


if __name__ == "__main__":
    build()
