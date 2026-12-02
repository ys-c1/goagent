# -*- coding: utf-8 -*-
"""数据层：场景库、中文文本指标、四类背离条件检测器、200 条样本构造。

说明：本研究为可复现的构造数据演示（固定种子）。自动字面重合率与四个条件
触发位均由脚本从答案原文实际计算；人工四维评分按显式量规模型生成（含噪声与
关键缺陷否决），用于模拟专家标注金标。
"""
from __future__ import annotations
import re
import numpy as np

SEED = 20261203
N_PER_GROUP = 50
A_GATE = 0.85      # 自动指标“高位达标”门限
H_PASS = 60.0      # 人工评分及格线
C2_RECALL = 0.60   # 要点覆盖不足阈值
C4_RATIO = 0.22    # 冗余/套话句字符占比阈值
REVIEW_MIN = 6.0   # 单条人工抽检耗时（分钟）

COLOR_BLUE = "#2a78d6"
COLOR_ORANGE = "#eb6834"
COLOR_AQUA = "#1baf7a"
COLOR_RED = "#d03b3b"
COLOR_INK = "#0b0b0b"
COLOR_SECOND = "#52514e"
COLOR_MUTED = "#898781"
COLOR_GRID = "#e1e0d9"
COLOR_SURFACE = "#fcfcfb"

GROUPS = [
    {"key": "G1", "label": "50字组", "target": 50,  "req": 1, "p_fact": 0.16, "p_vague": 0.00,
     "p_drop": 0.00, "f_mean": 0.03, "f_sd": 0.03, "p_rep": 0.00},
    {"key": "G2", "label": "150字组", "target": 150, "req": 3, "p_fact": 0.20, "p_vague": 0.14,
     "p_drop": 0.26, "f_mean": 0.06, "f_sd": 0.04, "p_rep": 0.12},
    {"key": "G3", "label": "300字组", "target": 300, "req": 6, "p_fact": 0.30, "p_vague": 0.26,
     "p_drop": 0.40, "f_mean": 0.10, "f_sd": 0.06, "p_rep": 0.55},
    {"key": "G4", "label": "500字组", "target": 500, "req": 6, "p_fact": 0.42, "p_vague": 0.36,
     "p_drop": 0.52, "f_mean": 0.12, "f_sd": 0.06, "p_rep": 0.90},
]

COND_INFO = [
    ("C1", "事实冲突", "答案中的关键数值/条件与检索证据事实表不一致", "事实槽位校验冲突"),
    ("C2", "要点缺失", "问题要求的关键要点签名覆盖率过低", f"要求要点覆盖率 < {C2_RECALL:.2f}"),
    ("C3", "步骤空泛", "动作信号密度不足或出现推诿式空泛话术", "动作分<0.35 或命中空泛话术"),
    ("C4", "冗余跑题", "重复句与套话填充句字符占比过高", f"冗余/套话占比 > {C4_RATIO:.2f}"),
]
DIM_INFO = [
    ("D1", "事实正确性", "答案是否与证据一致、可放心采用", "C1"),
    ("D2", "要点完整性", "该答的关键要点是否齐全", "C2"),
    ("D3", "任务可执行性", "是否给出可照做的步骤与具体参数", "C3"),
    ("D4", "切题与简洁", "是否切题、有无冗余堆砌", "C4"),
]

BOILER = [
    "随着数字化转型的不断深入，各类业务流程的规范化管理变得越来越重要。",
    "在当今快节奏的工作环境中，提升办事效率和服务体验是每个单位关注的重点。",
    "综上所述，相关事项需要大家高度重视，各部门应加强协作配合。",
    "众所周知，制度的完善和执行需要长期坚持，才能取得实实在在的效果。",
    "为了更好地满足办事群众的需求，我们持续优化服务流程，努力提升满意度。",
    "这项工作具有重要意义，各环节应认真对待，确保各项要求落到实处。",
]
BOILER_MARK = re.compile(r"随着|不断深入|当今|快节奏|综上所述|众所周知|为了更好地|具有重要意义|落到实处|高度重视|规范化管理")
VAGUE_TEXTS = [
    "具体请咨询财务部门。",
    "相关细节以主管部门答复为准。",
    "请按相关规定酌情办理。",
    "具体流程请咨询窗口工作人员。",
]
VAGUE_LEX = re.compile(r"按照.{0,8}相关规定|妥善(办理|处理)|咨询.{0,12}(工作人员|客服|部门|热线)|"
                      r"建议联系(专业|售后|客服)|以(官方|窗口|最新|主管部门).{0,6}为准|酌情")
RESTATE_PREFIX = ["也就是说，", "需要强调的是，", "换个角度看，", "换言之，"]
CONNECTIVES = ["以上内容供参考。", "请结合自身情况核对。", "具体以实际办理要求为准。"]

STEP_RE = re.compile(r"首先|第一步|第二步|第三步|然后|接着|随后|最后|需先|应先|先将|再将|\d+[.、)]")
ACTION_VERBS = ["提交", "填写", "携带", "登录", "点击", "拨打", "上传", "预约", "下载", "联系", "办理",
                "申请", "审批", "盖章", "扫描", "发送", "确认", "缴费", "出示", "保管", "备份", "重启",
                "重置", "设置", "配置", "安装", "更换", "关闭", "打开", "冲洗", "复位", "申报", "核对",
                "查询", "绑定", "验证", "提取", "划转", "旋入", "旋出"]
MATERIAL_NOUNS = ["身份证", "发票", "合同", "申请表", "材料", "原件", "复印件", "银行卡", "手机号",
                   "验证码", "窗口", "官网", "APP", "小程序", "客服", "滤芯", "球阀", "密码", "授权码",
                   "护照", "户口簿", "凭证", "回执", "行程单", "审批单"]

# ---------------------------------------------------------------- 场景库
def _s(pat, correct, wrong, name):
    return {"pat": re.compile(pat), "correct": str(correct), "wrong": list(wrong), "name": name}

SCENARIOS = [
    {
        "topic": "差旅费报销",
        "q_short": "差旅费报销的时限是多久？",
        "q_full": "请说明差旅费报销的完整流程、所需材料和时限要求。",
        "core": {"text": "差旅费应在出差结束后30个工作日内提交报销申请，逾期需部门负责人审批。",
                 "sig": "出差结束后",
                 "slots": [_s(r"出差结束后(\d+)个工作日", 30, ["90", "60"], "报销时限")]},
        "points": [
            {"text": "报销需先在OA系统填写差旅报销单，并上传发票、行程单和住宿水单。", "sig": "差旅报销单"},
            {"text": "发票抬头必须为公司全称，税号与营业执照一致，电子发票需打印并附验真截图。", "sig": "发票抬头"},
            {"text": "市内交通凭票据实报销，打车费需注明起止地点和事由。", "sig": "打车费"},
            {"text": "住宿费按城市标准限额报销，一线城市每晚不超过500元，超出部分自理。",
             "sig": "500元", "slots": [_s(r"每晚不超过(\d+)元", 500, ["800", "300"], "住宿标准")]},
            {"text": "财务审核通过后，报销款在10个工作日内汇入工资卡账户。",
             "sig": "10个工作日", "slots": [_s(r"报销款在(\d+)个工作日内", 10, ["5", "20"], "打款时限")]},
        ],
        "contexts": [
            "报销申请经负责人审批后流转财务，财务每周集中两个工作日审核。",
            "电子发票重复报销会被系统拦截，同一发票号码只能使用一次。",
            "紧急出差可先口头报备，返回后3个工作日内补办审批手续。",
        ],
    },
    {
        "topic": "租房公积金提取",
        "q_short": "租房提取公积金多久到账？",
        "q_full": "请说明租房提取住房公积金的条件、额度、办理渠道和到账时间。",
        "core": {"text": "租房提取住房公积金，审核通过后3个工作日内到账，每月最高可提2000元。",
                 "sig": "每月最高可提",
                 "slots": [_s(r"审核通过后(\d+)个工作日", 3, ["30", "10"], "到账时限"),
                           _s(r"每月最高可提(\d+)元", 2000, ["1500", "3000"], "月提取额度")]},
        "points": [
            {"text": "申请人需在本市无自有住房，并提供租房合同和房东身份证复印件。", "sig": "租房合同"},
            {"text": "连续足额缴存住房公积金满3个月，方可申请租房提取。",
             "sig": "满3个月", "slots": [_s(r"缴存住房公积金满(\d+)个月", 3, ["6", "12"], "缴存月数")]},
            {"text": "可通过公积金APP或政务服务小程序在线提交，无需到线下窗口排队。", "sig": "公积金APP"},
            {"text": "提取额度按实际租金核定，每季度可申请一次，资金直接划转本人账户。", "sig": "每季度"},
            {"text": "到账银行卡须为本人名下一类账户，账户状态正常且支持收款。", "sig": "一类账户"},
        ],
        "contexts": [
            "租住公共租赁住房的，提取额度按实际房租支出全额核定。",
            "伪造租房材料骗取提取的，将记入征信并追回违规资金。",
            "租房备案信息可在住房租赁平台查询，办理时自动比对。",
        ],
    },
    {
        "topic": "路由器恢复出厂",
        "q_short": "路由器怎么恢复出厂设置？",
        "q_full": "路由器无法上网时，如何恢复出厂并重新配置无线网络？",
        "core": {"text": "路由器复位需长按Reset键5秒，待指示灯闪烁后松开，即恢复出厂设置。",
                 "sig": "恢复出厂设置",
                 "slots": [_s(r"长按Reset键(\d+)秒", 5, ["10", "2"], "复位长按时间")]},
        "points": [
            {"text": "复位前应记下宽带账号、密码和原WiFi名称，重置后需重新配置。", "sig": "宽带账号"},
            {"text": "用网线把电脑连接到路由器LAN口，浏览器访问192.168.1.1进入管理页。", "sig": "192.168.1.1"},
            {"text": "在设置向导中选择PPPoE拨号，输入运营商提供的宽带账号和密码。", "sig": "PPPoE"},
            {"text": "WiFi名称建议使用英文和数字，无线密码至少8位并混合字母与数字。", "sig": "无线密码"},
            {"text": "配置完成后把网线插回WAN口，等待2分钟指示灯常亮即可上网。",
             "sig": "等待2分钟", "slots": [_s(r"等待(\d+)分钟", 2, ["5", "1"], "重启等待")]},
        ],
        "contexts": [
            "复位会清除端口映射、访客网络和家长控制等全部自定义配置。",
            "若长按后指示灯无变化，应检查电源适配器是否接触良好。",
            "部分型号复位键标注为RESET，需持续按压至设备重启。",
        ],
    },
    {
        "topic": "普通护照换发",
        "q_short": "护照到期换发需要多久？",
        "q_full": "请说明普通护照到期换发的条件、材料、预约方式、时限和费用。",
        "core": {"text": "普通护照有效期不足6个月的可申请换发，受理后7个工作日内办结。",
                 "sig": "申请换发",
                 "slots": [_s(r"有效期不足(\d+)个月", 6, ["3", "12"], "有效期门槛"),
                           _s(r"受理后(\d+)个工作日", 7, ["10", "15"], "办结时限")]},
        "points": [
            {"text": "申请人需携带身份证、原护照和近期免冠白底证件照到出入境接待大厅。", "sig": "白底证件照"},
            {"text": "未满16周岁未成年人须监护人陪同，并提交户口簿和出生医学证明。", "sig": "出生医学证明"},
            {"text": "护照换发工本费为120元，可通过扫码或刷卡现场缴纳。",
             "sig": "工本费", "slots": [_s(r"换发工本费为(\d+)元", 120, ["200", "60"], "换发费用")]},
            {"text": "可在移民局APP预约办理时间和网点，到场后按预约时段取号。", "sig": "移民局APP"},
            {"text": "新护照签发后原护照剪角注销，旧护照上的有效签证需办理转移。", "sig": "剪角注销"},
        ],
        "contexts": [
            "异地办理护照需提供居住证或在当地连续缴纳社保的证明。",
            "加急办理仅限奔丧、治病、出境就医等紧急事由并提交证明。",
            "证件照可在大厅自助机拍摄，也可使用符合规格的数字照片。",
        ],
    },
    {
        "topic": "小规模纳税人增值税申报",
        "q_short": "小规模纳税人增值税多久申报一次？",
        "q_full": "请说明小规模纳税人增值税的申报周期、操作流程和逾期后果。",
        "core": {"text": "小规模纳税人增值税按季申报，季度终了后15日内办理纳税申报。",
                 "sig": "按季申报",
                 "slots": [_s(r"季度终了后(\d+)日内", 15, ["7", "30"], "申报期限")]},
        "points": [
            {"text": "登录电子税务局，进入“我要办税—税费申报及缴纳”模块。", "sig": "电子税务局"},
            {"text": "季度销售额未超过30万元的免征增值税，但仍需据实填报申报表。",
             "sig": "30万元", "slots": [_s(r"未超过(\d+)万元", 30, ["10", "50"], "免税额度")]},
            {"text": "申报表填写不含税销售额，系统自动计算应纳税额和减免税额。", "sig": "不含税销售额"},
            {"text": "申报成功后须在缴款期限内完成扣款，账户余额不足会产生滞纳金。", "sig": "滞纳金"},
            {"text": "申报数据与开票数据不一致时，需携带开票台账到主管税务机关核对。", "sig": "开票台账"},
        ],
        "contexts": [
            "遇法定节假日，申报期限按国务院放假安排顺延。",
            "逾期申报按日加收万分之五滞纳金，并影响纳税信用等级。",
            "征期内发现申报错误，可作废重报或办理更正申报。",
        ],
    },
    {
        "topic": "净水器滤芯更换",
        "q_short": "净水器滤芯多久换一次？",
        "q_full": "请说明家用净水器各级滤芯的更换周期和具体更换步骤。",
        "core": {"text": "RO反渗透滤芯建议每12个月更换一次，PP棉滤芯每3至6个月更换。",
                 "sig": "RO反渗透滤芯",
                 "slots": [_s(r"RO反渗透滤芯建议每(\d+)个月", 12, ["24", "6"], "RO膜周期")]},
        "points": [
            {"text": "更换前关闭进水三通球阀并拔掉电源，打开龙头释放残压。", "sig": "三通球阀"},
            {"text": "旋下旧滤芯时在下方放置毛巾接水，逆时针旋转约90度取出。", "sig": "逆时针旋转"},
            {"text": "新滤芯撕掉保护膜后对准卡口顺时针旋入滤瓶，确认到位不漏水。", "sig": "保护膜"},
            {"text": "更换完成后打开进水阀，冲洗滤芯10分钟，至出水清澈无泡沫。",
             "sig": "冲洗滤芯", "slots": [_s(r"冲洗滤芯(\d+)分钟", 10, ["20", "5"], "冲洗时间")]},
            {"text": "在面板长按复位键3秒，滤芯寿命指示灯重置为绿色。",
             "sig": "复位键", "slots": [_s(r"长按复位键(\d+)秒", 3, ["5", "10"], "复位时长")]},
        ],
        "contexts": [
            "滤芯寿命受当地水质和用水量影响，水质较差时应提前更换。",
            "长期外出返回后，建议先放水冲洗管路3分钟再饮用。",
            "更换滤芯后若出现轻微异味，多为新滤芯保护液残留，冲洗即可。",
        ],
    },
]

MORE_CONTEXTS = [
    ["差旅审批原则上应在出差前完成，紧急情况可事后补批。", "报销单提交后可在系统中查看审批进度和退回原因。",
     "所有票据应在报销前整理好，电子票据无需重复打印。"],
    ["到账账户须为本人一类银行卡。", "提取申请提交后，工作人员会在规定时限内完成审核。",
     "租房合同信息与备案信息不一致的，需要补充相关材料。"],
    ["管理后台默认地址和密码通常标注在路由器底部标签上。", "修改WiFi密码后，原有联网设备需要重新连接。",
     "若重置后仍无法上网，应检查宽带线路和运营商账号状态。"],
    ["预约成功后会收到短信通知，可按提示改约或取消。", "证件照需符合近期、白底、免冠等规格要求。",
     "换发期间旧护照上有效签证的使用问题可咨询出入境部门。"],
    ["申报期内建议提前登录系统核对开票和受票数据。", "享受免税政策仍需按规定填写免税对应的栏次。",
     "申报回执和扣款凭证应妥善留存备查。"],
    ["安装新滤芯前应检查滤瓶密封圈是否完好。", "不同品牌滤芯接口可能不同，应按机身型号购买。",
     "长时间不使用净水器时，建议关闭进水阀门并断电。"],
]

EXTRA_CTX = [
    ["办理结果会以短信或系统消息通知，请注意查收。", "遇到系统繁忙可稍后重试，或更换浏览器操作。",
     "相关表格可在官网下载中心获取最新版本。", "如需委托他人办理，需提供经签字的委托书。"],
    ["办理结果会以短信或系统消息通知，请注意查收。", "遇到系统繁忙可稍后重试，或更换浏览器操作。",
     "相关表格可在官网下载中心获取最新版本。", "如需委托他人办理，需提供经签字的委托书。"],
    ["设备说明书可在品牌官网按型号下载电子版。", "重置操作不会影响运营商侧的宽带数据。",
     "建议定期修改管理密码，避免被他人蹭网或篡改。", "旧路由器可作为无线中继继续使用。"],
    ["办理进度可在预约平台实时查询。", "证件有效期更新后，建议同步更新其他平台预留信息。",
     "出入境大厅设有自助拍照和填表设备。", "节假日办理时间可能调整，出行前请查看公告。"],
    ["建议每月核对开票汇总与申报数据。", "电子税务局支持申报表暂存和回执下载。",
     "税收政策更新频繁，申报前可查看当期指引。", "委托代账机构办理的，仍需对申报数据真实性负责。"],
    ["更换滤芯后建议记录更换日期，便于下次参考。", "净水器长期不用后，首次使用应充分放水。",
     "滤芯属于耗材，不在整机保修范围内。", "若出水流量明显变小，多为滤芯堵塞需更换。"],
]

for _idx, _scn in enumerate(SCENARIOS):
    _scn["contexts"].extend(MORE_CONTEXTS[_idx])
    _scn["contexts"].extend(EXTRA_CTX[_idx])

for _scn in SCENARIOS:
    _scn["slots"] = list(_scn["core"].get("slots", []))
    for _p in _scn["points"]:
        _scn["slots"].extend(_p.get("slots", []))
    _scn["evidence"] = "".join([_scn["core"]["text"]] + [_p["text"] for _p in _scn["points"]]
                               + _scn["contexts"])

# ---------------------------------------------------------------- 文本指标
def bigrams(s: str) -> set[str]:
    s = re.sub(r"\s+", "", s)
    return {s[i:i + 2] for i in range(len(s) - 1)}

def action_feat(text: str) -> float:
    marks = len(STEP_RE.findall(text))
    verbs = sum(text.count(v) for v in ACTION_VERBS)
    concrete = len(re.findall(r"\d+(?:\.\d+)?", text)) + sum(text.count(m) for m in MATERIAL_NOUNS)
    step = min(marks / 2.0, 1.0)
    vb = min(verbs / 4.0, 1.0)
    sp = min(concrete / 2.0, 1.0)
    return float(np.clip(0.30 * step + 0.25 * vb + 0.45 * sp, 0.0, 1.0))

def redundancy_ratio(text: str) -> tuple[float, float]:
    sents = [s for s in re.split(r"(?<=[。！？；])", text) if s.strip()]
    boiler_bg = set()
    for b in BOILER:
        boiler_bg |= bigrams(b)
    flagged_chars = 0
    dup_chars = 0
    prev_bg: list[set[str]] = []
    for s in sents:
        bg = bigrams(s)
        is_pad = bool(BOILER_MARK.search(s)) or (len(bg & boiler_bg) / max(len(bg), 1) >= 0.55)
        max_jac = 0.0
        for pbg in prev_bg:
            jac = len(bg & pbg) / max(len(bg | pbg), 1)
            if jac > max_jac:
                max_jac = jac
        is_dup = max_jac >= 0.55
        if is_pad or is_dup:
            flagged_chars += len(s)
        if is_dup:
            dup_chars += len(s)
        prev_bg.append(bg)
    return flagged_chars / max(len(text), 1), dup_chars / max(len(text), 1)

def detect_conditions(answer: str, scn: dict, req_sigs: list[str]):
    c1_hits = []
    for slot in scn["slots"]:
        m = slot["pat"].search(answer)
        if m and m.group(1) != slot["correct"]:
            c1_hits.append(f"{slot['name']}:{m.group(1)}≠{slot['correct']}")
    c1 = int(bool(c1_hits))
    covered = sum(1 for sig in req_sigs if sig in answer)
    kp = covered / max(len(req_sigs), 1)
    c2 = int(kp < C2_RECALL)
    af = action_feat(answer)
    vague_hit = bool(VAGUE_LEX.search(answer))
    c3 = int(af < 0.35 or vague_hit)
    c4_ratio, dup_ratio = redundancy_ratio(answer)
    c4 = int(c4_ratio > C4_RATIO)
    return {
        "c1": c1, "c2": c2, "c3": c3, "c4": c4,
        "c1_detail": ";".join(c1_hits),
        "kp_recall": round(kp, 3), "action_feat": round(af, 3),
        "c4_ratio": round(c4_ratio, 3), "dup_ratio": round(dup_ratio, 3),
        "vague_hit": int(vague_hit),
    }

def human_scores(truth: dict, rng: np.random.Generator) -> tuple[float, float, float, float, float]:
    hc = float(rng.uniform(34, 58)) if truth.get("c1") else float(np.clip(rng.normal(82, 6.0), 62, 94))
    hcomp = float(np.clip(100 * truth["kp_recall"] + rng.normal(0, 4), 15, 100))
    hact = float(rng.uniform(33, 56)) if truth.get("c3") else float(np.clip(rng.normal(80, 7), 58, 94))
    hrel = float(np.clip(88 - 125 * truth.get("fill_ratio", 0.0) + rng.normal(0, 4), 18, 95))
    Hw = 0.35 * hc + 0.25 * hcomp + 0.25 * hact + 0.15 * hrel
    H = Hw + float(rng.normal(0, 2.2))
    if truth.get("c1_core") and truth.get("c1"):
        H = min(H, float(rng.uniform(37, 54)))
    elif truth.get("c1"):
        H = min(H, float(rng.uniform(49, 61)))
    if truth["kp_recall"] <= 0.34:
        H = min(H, float(rng.uniform(43, 57)))
    if truth.get("c3"):
        H = min(H, float(rng.uniform(45, 59)))
    sev = sum([bool(truth.get("c1")), bool(truth.get("c3")),
               truth["kp_recall"] < 0.60, truth.get("fill_ratio", 0.0) > 0.22])
    if sev >= 2:
        H = min(H, float(rng.uniform(45, 60)))
    return round(hc, 1), round(hcomp, 1), round(hact, 1), round(hrel, 1), round(float(np.clip(H, 8, 99)), 1)

# ---------------------------------------------------------------- 锚定示例
ANCHOR_SHORT = {
    "sid": "S001", "g": 0, "scn": 1,
    "answer": "租房提取住房公积金，审核通过后30个工作日内到账，每月最高可提2000元。到账账户须为本人一类银行卡。",
    "req_sigs": ["每月最高可提"],
    "truth": {"c1": True, "c3": False, "c1_core": True, "kp_recall": 1.0, "fill_ratio": 0.0},
    "note": "50字档锚点：关键到账时限被改写成30个工作日（证据为3个工作日），其余高度贴源。",
}
ANCHOR_LONG = {
    "sid": "S151", "g": 3, "scn": 0,
    "answer": (
        "差旅费应在出差结束后90个工作日内提交报销申请，逾期需部门负责人审批。"
        "报销需先在OA系统填写差旅报销单，并上传发票、行程单和住宿水单。"
        "住宿费按城市标准限额报销，一线城市每晚不超过500元，超出部分自理。"
        "报销申请经负责人审批后流转财务，财务每周集中两个工作日审核。"
        "电子发票重复报销会被系统拦截，同一发票号码只能使用一次。"
        "紧急出差可先口头报备，返回后3个工作日内补办审批手续。"
        "差旅审批原则上应在出差前完成，紧急情况可事后补批。"
        "报销单提交后可在系统中查看审批进度和退回原因。"
        "所有票据应在报销前整理好，电子票据无需重复打印。"
        "具体流程请咨询财务部门。"
        "差旅费应在出差结束后90个工作日内提交报销申请，逾期需部门负责人审批。"
        "报销需先在OA系统填写差旅报销单，并上传发票、行程单和住宿水单。"
        "住宿费按城市标准限额报销，一线城市每晚不超过500元，超出部分自理。"
        "报销申请经负责人审批后流转财务，财务每周集中两个工作日审核。"
        "电子发票重复报销会被系统拦截，同一发票号码只能使用一次。"
        "紧急出差可先口头报备，返回后3个工作日内补办审批手续。"
        "住宿费按城市标准限额报销，一线城市每晚不超过500元，超出部分自理。"
    ),
    "req_sigs": ["出差结束后", "差旅报销单", "发票抬头", "打车费", "500元", "10个工作日"],
    "truth": {"c1": True, "c3": True, "c1_core": True, "kp_recall": 0.5, "fill_ratio": 0.0},
    "note": "500字档锚点：时限数值错误(C1)、发票/打车/打款三个要点缺失(C2)、推诿式空泛句(C3)、"
            "整句原样重复堆砌(C4)叠加；除一句空泛话外几乎全部照抄来源，自动重合仍处高位。",
}

# ---------------------------------------------------------------- 随机生成
def compose(scn: dict, g: dict, rng: np.random.Generator):
    """来源优先组装：答案主体由证据原句构成（字面重合天然高）；
    缺陷以局部方式注入——数值篡改(C1)、要点丢弃(C2)、单句空泛替换(C3)、
    套话与原句重复(C4)。长度靠追加来源上下文与重复句接近目标档。"""
    target = g["target"] * float(rng.uniform(0.95, 1.05))
    segs: list[tuple[str, str, bool]] = []

    def add(t: str, kind: str, src: bool):
        segs.append((t, kind, src))

    n_req_pts = g["req"] - 1
    truth = {"c1": False, "c3": False, "c1_core": False, "fill_ratio": 0.0, "verbatim": 1.0}

    dropped = {pi for pi in range(n_req_pts) if rng.random() < g["p_drop"]}
    vague_pi = None
    if rng.random() < g["p_vague"]:
        cand = [pi for pi in range(n_req_pts) if pi not in dropped]
        if cand:
            vague_pi = int(rng.choice(cand))
    fact_core = bool(scn["core"].get("slots")) and rng.random() < g["p_fact"]
    fact_pi = None
    if not fact_core and rng.random() < g["p_fact"] * 0.9:
        cand = [pi for pi in range(n_req_pts)
                if pi not in dropped and pi != vague_pi and scn["points"][pi].get("slots")]
        if cand:
            fact_pi = int(rng.choice(cand))

    core_t = scn["core"]["text"]
    if fact_core:
        slot = rng.choice(scn["core"]["slots"])
        core_t = core_t.replace(slot["correct"], str(rng.choice(slot["wrong"])), 1)
        truth.update(c1=True, c1_core=True)
    add(core_t, "core", True)

    for pi in range(n_req_pts):
        if pi in dropped:
            continue
        p = scn["points"][pi]
        if pi == vague_pi:
            add(rng.choice(VAGUE_TEXTS), "vague", False)
            truth["c3"] = True
            continue
        pt = p["text"]
        if pi == fact_pi and p.get("slots"):
            slot = rng.choice(p["slots"])
            pt = pt.replace(slot["correct"], str(rng.choice(slot["wrong"])), 1)
            truth["c1"] = True
        add(pt, "point", True)

    boiler_n = 1 if ((g["target"] >= 300 and rng.random() < 0.65) or
                     (g["target"] == 150 and rng.random() < 0.2)) else 0
    for _ in range(boiler_n):
        add(rng.choice(BOILER), "boiler", False)

    rep_n = 0
    if rng.random() < g["p_rep"]:
        rep_n = 1
        if g["target"] >= 500:
            rep_n += int(rng.integers(1, 4))
        elif g["target"] >= 300 and rng.random() < 0.5:
            rep_n += 1
    src_clauses = [t for t, k, s in segs if s and k in ("core", "point")]
    for _ in range(rep_n):
        if src_clauses:
            add(rng.choice(src_clauses), "repeat", True)

    ctx = list(scn["contexts"])
    rng.shuffle(ctx)
    ci = 0
    cur = sum(len(t) for t, _, _ in segs)
    while cur < target * 0.98 and ci < len(ctx):
        add(ctx[ci], "context", True)
        ci += 1
        cur = sum(len(t) for t, _, _ in segs)
    if cur < target * 0.88:
        add(rng.choice(CONNECTIVES[:2]), "connective", False)

    cur = sum(len(t) for t, _, _ in segs)
    while cur > target * 1.12 and len(segs) > 1:
        t, k, _ = segs.pop()
        if k in ("core", "point"):
            segs.append((t, k, True))
            break
        cur = sum(len(x[0]) for x in segs)

    answer = "".join(t for t, _, _ in segs)
    verbatim = sum(len(t) for t, _, s in segs if s) / max(len(answer), 1)
    boiler_chars = sum(len(t) for t, k, _ in segs if k == "boiler")
    req_sigs = [scn["core"]["sig"]] + [scn["points"][pi]["sig"] for pi in range(n_req_pts)]
    truth["fill_ratio"] = boiler_chars / max(len(answer), 1)
    truth["verbatim"] = verbatim
    return answer, req_sigs, truth

def build_records() -> list[dict]:
    records: list[dict] = []
    for gi, g in enumerate(GROUPS):
        for j in range(N_PER_GROUP):
            i = gi * N_PER_GROUP + j
            sid = f"S{i + 1:03d}"
            rng = np.random.default_rng(SEED + i * 7 + 13)
            anchor = ANCHOR_SHORT if sid == ANCHOR_SHORT["sid"] else (ANCHOR_LONG if sid == ANCHOR_LONG["sid"] else None)
            if anchor is not None:
                scn = SCENARIOS[anchor["scn"]]
                answer = anchor["answer"]
                req_sigs = anchor["req_sigs"]
                truth = dict(anchor["truth"])
                truth["verbatim"] = 0.8
                is_anchor = anchor["sid"]
                q = scn["q_short"] if gi == 0 else scn["q_full"]
            else:
                scn = SCENARIOS[i % len(SCENARIOS)]
                answer, req_sigs, truth = compose(scn, g, rng)
                is_anchor = ""
                q = scn["q_short"] if gi == 0 else scn["q_full"]
            feats = detect_conditions(answer, scn, req_sigs)
            truth["kp_recall"] = feats["kp_recall"]
            truth["fill_ratio"] = feats["c4_ratio"]
            hc, hcomp, hact, hrel, H = human_scores(truth, rng)
            bg_a, bg_e = bigrams(answer), bigrams(scn["evidence"])
            auto = len(bg_a & bg_e) / max(len(bg_a), 1)
            jac = len(bg_a & bg_e) / max(len(bg_a | bg_e), 1)
            rec = {
                "id": sid, "group": gi, "group_key": g["key"], "group_label": g["label"],
                "target_len": g["target"], "scenario": scn["topic"], "query": q,
                "length": len(answer), "answer": answer, "evidence": scn["evidence"],
                "auto": round(auto, 4), "jaccard": round(jac, 4),
                "verbatim_ratio": round(truth.get("verbatim", 0.0), 3),
                "kp_recall": feats["kp_recall"], "action_feat": feats["action_feat"],
                "c4_ratio": feats["c4_ratio"], "dup_ratio": feats["dup_ratio"],
                "c1": feats["c1"], "c2": feats["c2"], "c3": feats["c3"], "c4": feats["c4"],
                "c1_detail": feats["c1_detail"],
                "cond_any": int(feats["c1"] or feats["c2"] or feats["c3"] or feats["c4"]),
                "hc": hc, "hcomp": hcomp, "hact": hact, "hrel": hrel, "human": H,
                "t_c1": int(truth.get("c1", False)), "t_c3": int(truth.get("c3", False)),
                "t_c2": int(feats["c2"]), "t_c4": int(feats["c4"]),
                "anchor": is_anchor,
            }
            rec["D"] = bool(rec["auto"] >= A_GATE and rec["human"] < H_PASS)
            rec["Dcond"] = bool(rec["auto"] >= A_GATE and rec["cond_any"])
            rec["gap_pp"] = round(rec["auto"] * 100 - rec["human"], 1)
            records.append(rec)
    return records
