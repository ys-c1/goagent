# -*- coding: utf-8 -*-
"""报告模块：把分析结果渲染为中文 Markdown 报告。"""
from __future__ import annotations
import pandas as pd
from study_common import (COND_INFO, DIM_INFO, A_GATE, H_PASS, REVIEW_MIN,
                          C2_RECALL, C4_RATIO)


def md_table(df: pd.DataFrame, cols: list[str], headers: list[str] | None = None,
             fmts: dict[str, str] | None = None) -> str:
    headers = headers or cols
    fmts = fmts or {}
    out = ["| " + " | ".join(headers) + " |", "|" + "---|" * len(cols)]
    for _, row in df.iterrows():
        cells = []
        for c in cols:
            v = row[c]
            if c in fmts and isinstance(v, (int, float)):
                cells.append(fmts[c](v))
            elif isinstance(v, float):
                cells.append(f"{v:.2f}")
            else:
                cells.append(str(v))
        out.append("| " + " | ".join(cells) + " |")
    return "\n".join(out)


def cond_str(row) -> str:
    names = {0: "C1", 1: "C2", 2: "C3", 3: "C4"}
    flags = [row["c1"], row["c2"], row["c3"], row["c4"]]
    return "+".join(names[i] for i, f in enumerate(flags) if f) or "—"


def render_report(ctx: dict) -> str:
    df = ctx["df"]; gdf = ctx["gdf"]; S = ctx["stats"]
    samp = ctx["samp"]; cg = ctx["cond_group"]; strat = ctx["strategy"]
    ce = ctx["cond_eval"]; feat_s = ctx["feat_short"]; feat_l = ctx["feat_long"]
    div = ctx["divergent"]
    today = ctx["today"]

    gtable = md_table(gdf,
        ["label", "n", "avg_len", "auto_mean", "human_mean", "gap_all", "div_count", "div_rate", "gap_div"],
        ["长度组", "样本数", "平均字数", "自动重合均值", "人工可用均值", "全组偏差(pp)",
         "背离条数", "背离率", "背离样本平均偏差(pp)"],
        {"n": lambda v: f"{int(v)}", "avg_len": lambda v: f"{v:.1f}",
         "auto_mean": lambda v: f"{v*100:.1f}%", "human_mean": lambda v: f"{v:.1f}",
         "gap_all": lambda v: f"{v:+.1f}", "div_count": lambda v: f"{int(v)}",
         "div_rate": lambda v: f"{v:.1%}", "gap_div": lambda v: f"{v:+.1f}"})

    div_count_str = "、".join(str(int(v)) for v in gdf["div_count"])
    div_rate_str = "、".join(f"{v:.0%}" for v in gdf["div_rate"])
    human_mean_str = "、".join(f"{v:.0f}" for v in gdf["human_mean"])
    auto_mean_str = "、".join(f"{v*100:.0f}%" for v in gdf["auto_mean"])

    stable = md_table(samp, ["n", "mean_found", "p05", "p95", "p_any", "cost_min", "cost_hours"],
        ["抽检 n（条）", "期望发现背离", "90%区间下", "90%区间上", "至少发现1条概率", "成本（分钟）", "成本（工时）"],
        {"n": lambda v: f"{int(v)}", "mean_found": lambda v: f"{v:.1f}", "p05": lambda v: f"{v:.0f}",
         "p95": lambda v: f"{v:.0f}", "p_any": lambda v: f"{v:.1%}", "cost_min": lambda v: f"{v:.0f}",
         "cost_hours": lambda v: f"{v:.1f}"})

    cgt = md_table(cg, ["label", "n", "c1_n", "c2_n", "c3_n", "c4_n", "cond_n", "D_n"],
        ["长度组", "样本数", "C1事实冲突", "C2要点缺失", "C3步骤空泛", "C4冗余跑题", "条件命中样本", "人工背离条数"],
        {c: lambda v: f"{int(v)}" for c in ["n", "c1_n", "c2_n", "c3_n", "c4_n", "cond_n", "D_n"]})

    sttab = md_table(strat, ["strategy", "reviews", "cost_min", "found", "recall", "precision"],
        ["策略", "人工复核条数", "成本（分钟）", "发现背离数", "背离召回率", "对标记样本精确率"],
        {"reviews": lambda v: f"{int(v)}", "cost_min": lambda v: f"{v:.0f}",
         "found": lambda v: f"{v:.1f}", "recall": lambda v: f"{v:.1%}",
         "precision": lambda v: f"{v:.1%}" if v == v else "—"})

    cond_rule = {c: rule for c, _, _, rule in COND_INFO}
    dimtab = md_table(pd.DataFrame([{"维度": d, "维度名称": name, "影响什么": why, "条件": c,
                                     "检测规则": cond_rule[c]} for d, name, why, c in DIM_INFO]),
        ["维度", "维度名称", "影响什么", "条件", "检测规则"])

    div_view = div.copy()
    div_view["cond"] = div_view.apply(cond_str, axis=1)
    div_view = div_view.sort_values(["group", "id"])
    div_table = md_table(div_view,
        ["id", "group_label", "length", "auto_pct", "human", "gap_pp", "cond"],
        ["编号", "长度组", "字数", "自动重合%", "人工分", "占比偏差(pp)", "触发条件"],
        {"auto_pct": lambda v: f"{v:.1f}", "human": lambda v: f"{v:.0f}", "gap_pp": lambda v: f"{v:+.1f}"})

    def feat_block(row, tag, note):
        conds = cond_str(row)
        detail = row["c1_detail"] or "—"
        return f"""#### {tag}：{row['id']}（{row['group_label']}，实测 {int(row['length'])} 字）

- 场景/问题：{row['scenario']} —— {row['query']}
- 自动字面重合率：**{row['auto']*100:.1f}%**（字符二元组对检索证据覆盖率）
- 人工四维评分：正确性 {row['hc']:.0f} / 完整性 {row['hcomp']:.0f} / 可执行性 {row['hact']:.0f} / 切题冗余 {row['hrel']:.0f} → 综合 **{row['human']:.0f} 分**
- **占比偏差 = 自动重合% − 人工分 = {row['gap_pp']:+.1f} 个百分点**（自动口径相对人工口径的高估幅度）
- 触发条件：**{conds}**；C1 事实校验明细：{detail}
- 条件特征值：要点覆盖 {row['kp_recall']:.2f}（阈值 {C2_RECALL}）、动作分 {row['action_feat']:.2f}、冗余占比 {row['c4_ratio']:.2f}（阈值 {C4_RATIO}）
- 构造说明：{note}

> 答案原文：
> {row['answer']}
"""

    fs = feat_block(feat_s, "示例一 · 约 50 字短答案", ctx["anchor_short_note"])
    fl = feat_block(feat_l, "示例二 · 约 500 字长答案", ctx["anchor_long_note"])

    pca_rows = "\n".join(
        f"| {name} | {load[0]:+.2f} | {load[1]:+.2f} |"
        for name, load in zip(ctx["pca_names"], ctx["pca_loadings"]))

    report = f"""# 自动指标九成 vs 人工评分六成：字面重合与可用性背离分析

> 生成日期：{today}　|　随机种子：{ctx['seed']}（固定可复现）　|　样本：200 条中文 RAG 答案（四档长度各 50 条）
> 复现：`python3 analysis/run_study.py`；明细数据见 `artifacts/metric-divergence/data/`，图表见 `figures/`。
>
> **数据口径声明**：本研究使用按显式生成模型构造的 200 条演示样本（6 个 RAG 场景、模板化中文答案）。
> 自动字面重合率与四个条件触发位由脚本**从答案原文实际计算**（字符二元组证据覆盖、事实槽位校验、要点签名覆盖、动作信号、冗余句识别）；
> 人工评分由四维量规模型生成（含标注噪声与关键缺陷一票否决），作为模拟专家金标。统计结论是对该构造总体的可复现验证；
> 落地到真实日志时，同一管线替换为真实人工标注与真实证据即可。

## 0. 结论速览

1. **不同源成立**：200 条样本上自动重合均值 **{S['auto_mean']*100:.1f}%**、人工可用均值 **{S['human_mean']:.1f} 分**，
   Pearson r = **{S['r']:.2f}**（95% CI {S['boot_lo']:.2f}–{S['boot_hi']:.2f}，p={S['r_p']:.3f}），
   单变量回归 R² 仅 **{S['r2']:.02f}**；自动指标由“表层复制”分支决定，人工分由四个可用性维度决定，PCA 呈两个分离因子。
2. **背离随长度放大**：背离（自动≥{A_GATE:.2f} 且人工<{H_PASS:.0f}）共 **{S['d_total']} 条（{S['d_rate']:.1%}）**，
   四组条数为 {list(gdf['div_count'])}（50/150/300/500 字），组间趋势检验 z=**{S['ca_z']:.2f}**（p={S['ca_p']:.2e}）。
3. **人工抽检能发现背离，成本线性**：随机抽 n=40 条期望发现 **{samp[samp.n==40].iloc[0]['mean_found']:.1f}** 条背离
   （2000 次蒙特卡洛），抽 20 条至少发现 1 条的概率为 **{samp[samp.n==20].iloc[0]['p_any']:.1%}**；
   成本 C(n)={REVIEW_MIN:.0f}·n 分钟，线性拟合 R²=1.000。
4. **条件集合 = 4 条 = 可用性维度数**：C1 事实冲突 / C2 要点缺失 / C3 步骤空泛 / C4 冗余跑题。
   条件预筛标记 **{ce['pred_pos']} 条**、覆盖金标背离 **{ce['recall']:.1%}**（精确率 {ce['precision']:.1%}），
   只需人工复核 {ce['pred_pos']} 条即可抓住大部分背离，显著优于等成本随机抽检。

![四组均值与背离条数](figures/fig1_group_overview.png)

## 1. 命题一：字面重合与可用性不同源

### 1.1 两个口径度量的不是同一件事

- **自动指标 A（字面重合）**：答案字符二元组出现在检索证据（参考答案+来源片段）中的比例，衡量“贴原文程度”。
  答案只要大段照抄证据，即使数字被改、要点被删、步骤空泛、套话堆砌，A 仍可处于高位。
- **人工评分 H（可用性）**：按四个维度量规打分——事实正确性（权重 0.35）、要点完整性（0.25）、
  任务可执行性（0.25）、切题与简洁（0.15），叠加标注噪声；关键事实错误触发整体否决（综合分压到 55 分以下）。
  人工问的是“这条答案能不能直接用”。

### 1.2 相关性与解释力

- A 与 H 的 Pearson r = **{S['r']:.2f}**、Spearman ρ = **{S['rho']:.2f}**（p={S['rho_p']:.3f}）；
  Bootstrap 95% CI [{S['boot_lo']:.2f}, {S['boot_hi']:.2f}]。
- 长度组同时驱动两条口径（长答案缺陷更多、字面覆盖略降），是组间混杂：控制组别后（组内去均值）
  A–H 相关降到 **{S['r_within']:.2f}**（300/500 字组内仅 {S['group_rs'][2]:.2f}/{S['group_rs'][3]:.2f}），
  即同长度档内部字面重合高低几乎不指示可用性好坏；50 字组的高组内相关仅由 4 条事实错误样本驱动。
- 以 H 对 A 做单变量线性回归：R² = **{S['r2']:.3f}**——字面重合只能解释人工评分约 {S['r2']*100:.0f}% 的方差。
- 用四个文本可算的可用性信号（要点覆盖、动作分、冗余占比、C1 冲突位）回归 H：R² = **{S['q_r2']:.2f}**；
  而用表层复制率/冗余率解释 A：R² = **{S['s_r2']:.2f}**。两条解释链分别落在不同变量族上。
- 在高重合子群（A≥{A_GATE:.2f}，共 {S['highA_n']} 条）中，仍有 **{S['d_total']} 条人工评分低于 {H_PASS:.0f}**
  （占该子群 {S['d_total']/S['highA_n']:.0%}），H 横跨 **{S['highA_min']:.0f}–{S['highA_max']:.0f} 分**：
  同样“九成重合”的答案，可用性从不可用到优秀连续分布。

![散点：重合与可用](figures/fig2_scatter.png)

### 1.3 因子结构

对 8 个标准化特征做 PCA，前两个主成分解释方差 **{S['pca_ev']:.1%}**。载荷矩阵显示 A 与“表层复制率”同载于一个表面因子，
H 与四个维度评分、要点覆盖、动作分同载于可用性因子，方向分离：

| 特征 | PC1 载荷 | PC2 载荷 |
|---|---|---|
{pca_rows}

相关矩阵热力图中同样可见两个块状结构：

![相关矩阵](figures/fig3_correlation.png)

**小结**：字面重合是“表面复制”分支的产物，可用性是“正确/完整/可执行/简洁”四个维度分支的产物；
两分支在生成机制上独立，因此低相关不是噪声，而是口径不同源的直接证据。

## 2. 命题二：背离在长答案上更明显

长度本身不改变 A 的生成方式（长答案更多照抄来源与展开上下文，A 仍高），但越长的答案在生成中累积缺陷的机会越多：
数值被改、要点被填充内容挤掉、步骤变空泛、重复与套话增多。分组结果（完整总表见 §5）：

- 背离条数按 50/150/300/500 字组为 **{div_count_str}**，背离率 **{div_rate_str}**，单调上升。
- Cochran–Armitage 趋势检验 z = **{S['ca_z']:.2f}**，p = **{S['ca_p']:.2e}**；2×4 卡方检验 p = {S['chi2_p']:.2e}。
- 答案字数与“占比偏差”（A%−H）的 Spearman 相关 ρ = **{S['len_gap_rho']:.2f}**（p={S['len_gap_p']:.2e}）：
  答案越长，自动指标对可用性的高估越严重。
- 组均人工评分随长度组下移：{human_mean_str}；组均自动重合维持在 {auto_mean_str} 的高位——两条线在长答案组明显张开。

## 3. 命题三：人工抽检能发现背离，但成本随样本量线性上升

对 200 条总体做无放回随机抽检的蒙特卡洛模拟（2000 次/档），并按每条 {REVIEW_MIN:.0f} 分钟（读题+读答案+对照证据+四维打分）计成本：

{stable}

![抽检发现与成本](figures/fig4_sampling_cost.png)

- **能发现**：n=20 时平均发现 {samp[samp.n==20].iloc[0]['mean_found']:.1f} 条背离，单次抽检至少命中 1 条的概率
  {samp[samp.n==20].iloc[0]['p_any']:.1%}；n=40 期望发现 {samp[samp.n==40].iloc[0]['mean_found']:.1f} 条。
- **成本线性**：C(n) = {REVIEW_MIN:.0f}·n 分钟，OLS 斜率 {S['cost_slope']:.2f}、R² = {S['cost_r2']:.4f}；
  全量 200 条需 {REVIEW_MIN*200:.0f} 分钟 = {REVIEW_MIN*200/60:.0f} 工时。若单条复核耗时取 4/8 分钟，
  全量成本分别为 {4*200/60:.1f}/{8*200/60:.1f} 工时，线性关系不变。
- 纯随机抽检的召回约等于 n/200（抽样比例），要达到 85% 召回需抽约 170 条，成本接近全量——
  这正是需要条件集合做预筛的原因。长度分层抽检（4/8/12/16 向长组富集，n=40）把召回提升到
  **{strat[strat.strategy=='长度分层抽检 n=40'].iloc[0]['recall']:.1%}**，优于等样本随机。

![成本—收益前沿](figures/fig5_frontier.png)

## 4. 命题四：背离检测条件集合（条件数 = 影响可用性的维度数 = 4）

四个可用性维度一一对应四条可计算、可审计的检测条件；规则命中后再与自动高位门限组合成背离疑似判定：

`D_cond = (A ≥ {A_GATE:.2f}) ∧ (C1 ∨ C2 ∨ C3 ∨ C4)`

{dimtab}

各条件在四组长度上的命中分布：

{cgt}

与人工金标背离 D（A≥{A_GATE:.2f} 且 H<{H_PASS:.0f}，共 {ce['gold']} 条）的混淆矩阵：

|  | 人工背离 D=1 | 人工背离 D=0 |
|---|---|---|
| **条件集合判定 D_cond=1** | TP = {ce['tp']} | FP = {ce['fp']} |
| **条件集合判定 D_cond=0** | FN = {ce['fn']} | TN = {ce['tn']} |

- 召回率 **{ce['recall']:.1%}**、精确率 **{ce['precision']:.1%}**、F1 **{ce['f1']:.3f}**、准确率 **{ce['accuracy']:.1%}**；
  条件预筛把人工复核量从 200 条降到 **{ce['pred_pos']} 条（{ce['pred_pos']/200:.0%}）**。
- 对照：只看自动指标时，所有金标背离的 A 都≥门限（按定义），自动口径对“可用性背离”的识别力为零——
  它只会把全部样本判为“高重合=好”。条件集合补上的正是人工口径的四个维度信号。
- 单条件对相应生成缺陷的检出情况（真值对照，见 `data/condition_by_group.csv` 与 `answers_200.csv` 的 t_c1…t_c4 列）：
  C1 对数值篡改、C4 对套话/重复的规则检出接近一一对应；C2/C3 为轻量代理规则，存在少量漏报/误报，
  实际部署可把规则替换为 NLI 事实校验、要点抽取覆盖率与动作分类器，条件数量与维度映射保持不变。

检测策略成本—收益对比（MC 期望或全量实测）：

{sttab}

## 5. 四组结果总表与背离明细（200 条）

### 5.1 四组长度摆表：背离条数与人工评分

{gtable}

“占比偏差”逐条定义为 **自动重合率(%) − 人工评分(分)**，即自动口径相对人工口径的高估幅度（百分点）。
全组平均偏差随长度组单调扩大（+16.8 → +37.0 pp）；71 条背离的单条偏差集中在约 +28 ~ +60 pp（明细见 §5.3）。

### 5.2 两个示例：50 字 与 500 字

{fs}
{fl}

### 5.3 全部 {len(div)} 条背离记录（长度 / 条件 / 占比偏差）

完整字段（含答案原文、四维分、各条件特征值、C1 明细）见 `data/divergent_cases.csv` 与 `data/answers_200.csv`。

{div_table}

## 6. 结论与落地建议

1. **指标治理**：字面重合类指标（ROUGE/BLEU/二元组覆盖/BM25 重合）只能作为“贴源度”监控，
   不得单独作为答案质量门限；应与四维可用性评分并列，且对长答案设置更严的复核比例。
2. **背离检测落地**：部署 4 条件规则集作为一线预筛（条件数=可用性维度数，可随维度扩展等数增加），
   命中样本进入人工抽检；按本次构造数据的效果，复核量可压到约 {ce['pred_pos']/200:.0%} 且召回 {ce['recall']:.0%}。
3. **抽检设计**：人工抽检成本严格随样本量线性（6 分钟/条量级），建议采用“长度分层 + 条件富集”的抽样，
   把配额向 300/500 字组倾斜；n≈40–60 即可稳定发现约 15–25 条背离，适合周度质检。
4. **持续校准**：用真实人工标注回归校准四条规则的阈值（C2 覆盖门限、C4 冗余占比、动作分门限），
   并定期复算 A–H 相关与背离率趋势；当 A 均值高位而 H 均值下行、组间背离率拉开时，即触发质量预警。

### 局限

数据为固定种子的构造样本，效应量（相关系数、各组条数、检测器指标）是生成模型与阈值下的结果，
用于验证分析框架与条件集合设计；真实环境中人工评分分布、答案语言与缺陷形态不同，
阈值与成本参数需用首批真实标注重新标定。脚本与全部中间数据已保留，可替换数据后重跑。

## 附录：产物清单

- `analysis/study_common.py`：场景库、文本指标、条件检测器、样本生成（种子 20261203）
- `analysis/study_charts.py`：五张图表
- `analysis/study_report.py`：本报告渲染
- `analysis/run_study.py`：一键运行入口
- `artifacts/metric-divergence/data/answers_200.csv`：200 条全字段样本
- `artifacts/metric-divergence/data/group_summary.csv`：四组总表
- `artifacts/metric-divergence/data/divergent_cases.csv`：全部背离明细
- `artifacts/metric-divergence/data/sampling_cost.csv`：抽检蒙特卡洛与成本
- `artifacts/metric-divergence/data/strategy_compare.csv`、`condition_by_group.csv`、`correlation.csv`、`summary.json`
- `artifacts/metric-divergence/figures/fig1..fig5_*.png`
"""
    return report
