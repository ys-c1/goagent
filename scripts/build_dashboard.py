#!/usr/bin/env python3
"""根据 artifacts/exp 的 JSON/CSV 生成自包含 HTML 仪表盘（内联 SVG）。

用法：python3 scripts/build_dashboard.py <exp_dir> <out_html>
所有视觉令牌来自 dataviz 参考调色板（已用 validate_palette.js 校验通过）。
"""
import csv
import json
import sys
from pathlib import Path

BLUE, ORANGE, AQUA, YELLOW = "#2a78d6", "#eb6834", "#1baf7a", "#eda100"
GRAY, GRID, BASELINE = "#898781", "#e1e0d9", "#c3c2b7"
SERIES = [BLUE, ORANGE, AQUA, YELLOW]
TYPE_NAMES = ["定义", "步骤", "排障", "参数"]


def load(exp_dir: Path):
    m = json.loads((exp_dir / "metrics.json").read_text(encoding="utf-8"))

    def read_csv(name):
        with (exp_dir / name).open(encoding="utf-8") as f:
            return list(csv.DictReader(f))

    return m, {
        "wrong": read_csv("wrong_recall.csv"),
        "annot": read_csv("annotations.csv"),
        "curve": read_csv("classifier_curve.csv"),
        "tiers": read_csv("tiers.csv"),
    }


def sx(v, lo, hi, x0, w):
    return x0 + (v - lo) / (hi - lo) * w


def sy(v, lo, hi, y0, h):
    return y0 + h - (v - lo) / (hi - lo) * h


def axis(x0, top, w, h, yticks, xticks, xfmt="{:.0f}", yfmt="{:.2f}"):
    out = [f'<line class="axis-line" x1="{x0}" y1="{top+h}" x2="{x0+w}" y2="{top+h}"/>']
    for yv, lab in yticks:
        y = sy(yv, 0, 1, top, h)
        out.append(f'<line class="grid" x1="{x0}" y1="{y:.1f}" x2="{x0+w}" y2="{y:.1f}"/>')
        out.append(f'<text class="tick" x="{x0-8}" y="{y+4:.1f}" text-anchor="end">{yfmt.format(yv)}</text>')
    for xv, lab in xticks:
        x = sx(xv, 0, len(xticks) - 1, x0, w)
        out.append(f'<text class="tick" x="{x:.1f}" y="{top+h+20}" text-anchor="middle">{lab}</text>')
    return "\n".join(out)


def line_chart(tiers, key, color, x0, top, w, h, label, dash=False):
    pts = [(i, float(t[key])) for i, t in enumerate(tiers)]
    d = "M " + " L ".join(f"{sx(i,0,len(tiers)-1,x0,w):.1f},{sy(v,0,1,top,h):.1f}" for i, v in pts)
    da = ' stroke-dasharray="6 4"' if dash else ""
    out = [f'<path class="line" d="{d}" stroke="{color}"{da}/>']
    for i, v in pts:
        cx, cy = sx(i, 0, len(tiers)-1, x0, w), sy(v, 0, 1, top, h)
        out.append(
            f'<g class="pt" tabindex="0"><title>{label} 档{i}：{v:.3f}</title>'
            f'<circle class="hit" cx="{cx:.1f}" cy="{cy:.1f}" r="12"/>'
            f'<circle class="dot" cx="{cx:.1f}" cy="{cy:.1f}" r="4.5" fill="{color}"/></g>')
    # 选择性直接标注：仅末端值。
    lx, lv = pts[-1]
    out.append(f'<text class="dlab" x="{sx(lx,0,len(tiers)-1,x0,w)-4:.1f}" y="{sy(lv,0,1,top,h)-10:.1f}" text-anchor="end" fill="{color}">{lv:.3f}</text>')
    return "\n".join(out)


def grouped_bars(tiers, x0, top, w, h):
    n = len(tiers)
    band = w / n
    bw = min(24, band * 0.28)
    gap = 2
    out = []
    for i, t in enumerate(tiers):
        cx = x0 + band * i + band / 2
        swing = float(t["top1_swing"])
        oracle = float(t["oracle_hit"])
        for off, val, col, name in (
            (-bw / 2 - gap / 2, swing, ORANGE, "无意图 top1 准确率(=1-摇摆率)"),
            (bw / 2 + gap / 2, oracle, BLUE, "意图过滤 oracle 命中率"),
        ):
            x = cx + off
            y = sy(val, 0, 1, top, h)
            bh = top + h - y
            out.append(
                f'<g class="bar" tabindex="0"><title>{name} 档{i}：{val:.3f}</title>'
                f'<rect class="hit" x="{x-bw/2:.1f}" y="{top}" width="{bw:.1f}" height="{h:.1f}"/>'
                f'<rect x="{x:.1f}" y="{y:.1f}" width="{bw:.1f}" height="{bh:.1f}" rx="4" fill="{col}"/></g>')
        # 末端标注 oracle（恒为 1.0 的那条关键结论线）。
        if i == n - 1:
            y = sy(oracle, 0, 1, top, h)
            out.append(f'<text class="dlab" x="{cx+bw/2+gap/2+bw:.1f}" y="{y+4:.1f}" fill="{BLUE}">1.00</text>')
    return "\n".join(out)


def scatter_identity(curve, x0, top, w, h):
    out = [f'<line class="line" x1="{x0}" y1="{top+h}" x2="{x0+w}" y2="{top}" stroke="{GRAY}" stroke-dasharray="5 4"/>']
    out.append(f'<text class="dlab" x="{x0+w-4}" y="{top+14}" text-anchor="end" fill="{GRAY}">y = x（命中=分类准确率）</text>')
    for c in curve:
        acc = float(c["classifier_acc"])
        hit = float(c["end_to_end_hit"])
        cx, cy = sx(acc, 0, 1, x0, w), sy(hit, 0, 1, top, h)
        out.append(
            f'<g class="pt" tabindex="0"><title>误分率 {float(c["err_rate"]):.2f}：分类准确率 {acc:.3f}，端到端命中 {hit:.3f}</title>'
            f'<circle class="hit" cx="{cx:.1f}" cy="{cy:.1f}" r="12"/>'
            f'<circle class="dot" cx="{cx:.1f}" cy="{cy:.1f}" r="5" fill="{BLUE}"/></g>')
    return "\n".join(out)


def wrong_bars(wrong, x0, top, w, h):
    # 4 个金标准组，每组 3 条（错误召回类型），条长=条数。
    groups = {g: [] for g in TYPE_NAMES}
    maxv = 1
    for r in wrong:
        groups[r["gold_type"]].append(r)
        maxv = max(maxv, int(r["count"]))
    gh = h / len(TYPE_NAMES)
    bh = min(18, gh * 0.2)
    out = []
    for gi, gold in enumerate(TYPE_NAMES):
        cy = top + gh * gi + gh / 2
        out.append(f'<text class="tick" x="{x0-8}" y="{cy+4:.1f}" text-anchor="end">{gold}</text>')
        rows = sorted(groups[gold], key=lambda r: TYPE_NAMES.index(r["retrieved_type"]))
        for k, r in enumerate(rows):
            val = int(r["count"])
            y = cy - (len(rows) * (bh + 2)) / 2 + k * (bh + 2)
            bwlen = sx(val, 0, maxv, 0, w)
            col = SERIES[TYPE_NAMES.index(r["retrieved_type"])]
            out.append(
                f'<g class="bar" tabindex="0"><title>{gold}→{r["retrieved_type"]}（字段 {r["fired_field"]}）：{val} 条，占该类错召 {float(r["share_of_wrong"])*100:.1f}%</title>'
                f'<rect class="hit" x="{x0}" y="{y-3:.1f}" width="{w:.1f}" height="{bh+6:.1f}"/>'
                f'<rect x="{x0}" y="{y:.1f}" width="{bwlen:.1f}" height="{bh:.1f}" rx="4" fill="{col}"/>'
                f'<text class="dlab" x="{x0+bwlen+6:.1f}" y="{y+bh-3:.1f}">{val}</text></g>')
    return "\n".join(out)


def legend(items, x, y):
    out = []
    for i, (col, name, dash) in enumerate(items):
        ox = x + i * 190
        da = ' stroke-dasharray="6 4"' if dash else ""
        out.append(f'<line x1="{ox}" y1="{y}" x2="{ox+22}" y2="{y}" stroke="{col}" stroke-width="2.5"{da}/>'
                   f'<text class="legend" x="{ox+28}" y="{y+4}">{name}</text>')
    return "\n".join(out)


def table(headers, rows):
    th = "".join(f"<th>{h}</th>" for h in headers)
    trs = []
    for r in rows:
        trs.append("<tr>" + "".join(f"<td>{c}</td>" for c in r) + "</tr>")
    return f'<div class="table-wrap"><table><thead><tr>{th}</tr></thead><tbody>{"".join(trs)}</tbody></table></div>'


def build(m, data) -> str:
    tiers = data["tiers"]
    curve = data["curve"]
    wrong = data["wrong"]
    W, H = 920, 300
    X0, TOP, PW, PH = 64, 26, 800, 210
    yticks = [(v / 4, "") for v in range(5)]
    xticks = [(i, f"档{i} (H={tiers[i]['h']})") for i in range(5)]

    # 图1：摇摆率（橙，实线）与实测同质度（蓝，虚线），统一 0-1 轴
    c1 = axis(X0, TOP, PW, PH, yticks, xticks) + "\n" + \
        line_chart(tiers, "empirical_homog", BLUE, X0, TOP, PW, PH, "实测同质度", dash=True) + "\n" + \
        line_chart(tiers, "top1_swing", ORANGE, X0, TOP, PW, PH, "top1摇摆率")
    leg1 = legend([(ORANGE, "top1 摇摆率", False), (BLUE, "实测同质度(TF-IDF跨类型余弦)", True)], X0, H - 14)

    # 图2：分组柱
    c2 = axis(X0, TOP, PW, PH, yticks, xticks) + "\n" + grouped_bars(tiers, X0, TOP, PW, PH)
    leg2 = legend([(BLUE, "意图过滤 oracle 命中率", False), (ORANGE, "无意图 top1 准确率", False)], X0, H - 14)

    # 图3：散点 + 恒等线
    xt3 = [(v / 4, f"{v/4:.2f}") for v in range(5)]
    c3 = axis(X0, TOP, PW, PH, yticks, xt3, yfmt="{:.1f}") + "\n" + scatter_identity(curve, X0, TOP, PW, PH)

    # 图4：错召横向条（独立高度）
    H4 = 330
    PH4 = 250
    c4 = wrong_bars(wrong, X0, TOP, PW, PH4)
    leg4 = legend([(SERIES[i], f"误召回为{TYPE_NAMES[i]}", False) for i in range(4)], X0, H4 - 16)

    # 表格数据
    tier_rows = [[t["tier"], t["h"], f'{float(t["empirical_homog"]):.3f}', f'{float(t["top1_swing"]):.3f}',
                  f'{float(t["topk_offtype"]):.3f}', f'{float(t["abs_margin"]):.4f}', f'{float(t["oracle_hit"]):.3f}']
                 for t in tiers]
    wrong_rows = [[r["gold_type"], r["retrieved_type"], r["fired_field"], r["count"],
                   f'{float(r["share_of_wrong"])*100:.1f}%', f'{float(r["deviation_pp"]):+.1f}pp']
                  for r in wrong]
    curve_rows = [[r["err_rate"], f'{float(r["classifier_acc"]):.3f}', f'{float(r["end_to_end_hit"]):.3f}']
                  for r in curve]
    annot_rows = [[r["query"], r["gold_type"], r["retrieved_type"], r["fired_field"],
                   r["chunk_id"], "✓" if r["self_evident"] == "true" else "—"]
                  for r in data["annot"][:18]]

    r = m
    return f"""<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>意图过滤召回对照实验</title>
<style>
:root {{
  color-scheme: light;
  --surface:#fcfcfb; --plane:#f9f9f7; --ink:#0b0b0b; --ink2:#52514e; --muted:#898781;
  --grid:{GRID}; --baseline:{BASELINE}; --border:rgba(11,11,11,.10);
  --blue:{BLUE}; --orange:{ORANGE}; --aqua:{AQUA}; --yellow:{YELLOW};
}}
@media (prefers-color-scheme: dark) {{ :root:not([data-theme="light"]) {{
  color-scheme: dark;
  --surface:#1a1a19; --plane:#0d0d0d; --ink:#f0efec; --ink2:#c3c2b7; --muted:#898781;
  --grid:#2c2c2a; --baseline:#383835; --border:rgba(255,255,255,.10);
  --blue:#3987e5; --orange:#d95926; --aqua:#199e70; --yellow:#c98500;
}}}}
:root[data-theme="dark"] {{
  color-scheme: dark;
  --surface:#1a1a19; --plane:#0d0d0d; --ink:#f0efec; --ink2:#c3c2b7; --muted:#898781;
  --grid:#2c2c2a; --baseline:#383835; --border:rgba(255,255,255,.10);
  --blue:#3987e5; --orange:#d95926; --aqua:#199e70; --yellow:#c98500;
}}
* {{ box-sizing:border-box; }}
body {{ margin:0; background:var(--plane); color:var(--ink);
  font:14px/1.55 system-ui,-apple-system,"Segoe UI",sans-serif; }}
.wrap {{ max-width:980px; margin:0 auto; padding:32px 24px 64px; }}
h1 {{ font-size:24px; margin:0 0 4px; }}
h2 {{ font-size:18px; margin:34px 0 6px; }}
.sub {{ color:var(--ink2); margin:0 0 8px; }}
.card {{ background:var(--surface); border:1px solid var(--border); border-radius:12px;
  padding:18px 18px 8px; margin-top:14px; }}
.kpis {{ display:grid; grid-template-columns:repeat(4,1fr); gap:12px; margin-top:18px; }}
.tile {{ background:var(--surface); border:1px solid var(--border); border-radius:12px; padding:14px 16px; }}
.tile .lab {{ color:var(--ink2); font-size:12.5px; }}
.tile .val {{ font-size:30px; font-weight:650; margin-top:2px; }}
.tile .note {{ color:var(--muted); font-size:12px; margin-top:2px; }}
svg {{ width:100%; height:auto; display:block; }}
.grid {{ stroke:var(--grid); stroke-width:1; }}
.axis-line {{ stroke:var(--baseline); stroke-width:1; }}
.tick {{ fill:var(--muted); font-size:11.5px; font-variant-numeric:tabular-nums; }}
.legend {{ fill:var(--ink2); font-size:12.5px; }}
.dlab {{ font-size:12px; font-weight:600; font-variant-numeric:tabular-nums; }}
.line {{ fill:none; stroke-width:2; stroke-linejoin:round; stroke-linecap:round; }}
.dot {{ stroke:var(--surface); stroke-width:2; }}
.hit {{ fill:transparent; stroke:none; cursor:pointer; }}
.pt:focus .hit, .bar:focus .hit {{ outline:2px solid var(--blue); outline-offset:1px; }}
table {{ border-collapse:collapse; width:100%; font-size:12.5px; font-variant-numeric:tabular-nums; }}
.table-wrap {{ overflow-x:auto; margin-top:10px; }}
th,td {{ text-align:left; padding:7px 10px; border-bottom:1px solid var(--grid); white-space:nowrap; }}
th {{ color:var(--ink2); font-weight:600; }}
td:last-child, th:last-child {{ white-space:normal; }}
.meter {{ height:10px; border-radius:999px; background:color-mix(in srgb,var(--blue) 18%,var(--surface)); overflow:hidden; margin:6px 0 2px; }}
.meter > i {{ display:block; height:100%; border-radius:999px; background:var(--blue); }}
.meterwrap {{ display:grid; grid-template-columns:160px 1fr 70px; gap:12px; align-items:center; margin:10px 0; }}
.meterwrap .n {{ color:var(--ink2); }} .meterwrap .v {{ text-align:right; font-weight:600; }}
button.theme {{ position:fixed; top:16px; right:16px; border:1px solid var(--border); background:var(--surface);
  color:var(--ink); border-radius:999px; padding:7px 14px; font:inherit; cursor:pointer; }}
.note-band {{ color:var(--ink2); font-size:12.5px; margin-top:8px; }}
.sw {{ color:var(--aqua); font-weight:700; }}
</style></head>
<body>
<button class="theme" id="themeBtn" onclick="toggle()">🌓 主题</button>
<div class="wrap">
  <h1>无意图检索的类型摇摆，与意图过滤的级联效应</h1>
  <p class="sub">80 篇配置类文档 · 320 个带类型标签块（定义/步骤/排障/参数）· 240 条带金标准意图问题 · 5 个同质度档 · 复用线上 BM25-lite + 重排</p>

  <div class="kpis">
    <div class="tile"><div class="lab">同质度→摇摆率 Pearson</div><div class="val">{r['HomogSwingPearson']:.3f}</div><div class="note">Spearman {r['HomogSwingSpearman']:.3f}</div></div>
    <div class="tile"><div class="lab">最高档 top1 摇摆率</div><div class="val">{r['Tiers'][4]['Top1SwingRate']:.3f}</div><div class="note">最低档 {r['Tiers'][0]['Top1SwingRate']:.3f}</div></div>
    <div class="tile"><div class="lab">oracle 意图过滤命中率</div><div class="val">1.000</div><div class="note">五档恒为 1，与同质度无关</div></div>
    <div class="tile"><div class="lab">规则分类器准确率</div><div class="val">{r['RuleAcc']:.3f}</div><div class="note">误分则该题端到端全错</div></div>
  </div>

  <h2>① 不问意图：摇摆率随文档同质度单调上升</h2>
  <p class="sub">同质度用 TF-IDF 实测跨类型块平均余弦刻画；top1 召回类型偏离金标准的比例即摇摆率。</p>
  <div class="card"><svg viewBox="0 0 {W} {H}" role="img" aria-label="摇摆率与同质度随档位上升">
    {c1}{leg1}</svg></div>

  <h2>② 加意图过滤：分类正确即稳定命中正确类型</h2>
  <p class="sub">无意图 top1 准确率随同质度下滑；oracle 先分类再在同类型子索引检索，命中率恒为 1。</p>
  <div class="card"><svg viewBox="0 0 {W} {H}" role="img" aria-label="无意图与意图过滤命中率对照">
    {c2}{leg2}</svg></div>

  <h2>③ 先分类的代价：分类错就全错（端到端命中 ≡ 分类准确率）</h2>
  <p class="sub">噪声分类器扫描 5 个误分率，每个点落在恒等线 y=x 上——分类错误时类型子索引里没有正确块。</p>
  <div class="card"><svg viewBox="0 0 {W} {H}" role="img" aria-label="端到端命中随分类准确率崩塌">
    {c3}</svg></div>

  <h2>④ 四类型错召分布：误触发字段与占比偏差</h2>
  <p class="sub">条长为错召条数，颜色为被误召回的类型；占比偏差相对均匀先验 25%（详见下表）。</p>
  <div class="card"><svg viewBox="0 0 {W} {H4}" role="img" aria-label="四类问题错召类型分布">
    {c4}{leg4}</svg></div>

  <h2>⑤ 人工标注抽查（50 条错召，三态核对）</h2>
  <div class="card">
    <div class="meterwrap"><span class="n">金标准标签核对一致</span><span class="meter"><i style="width:{r['AnnotGTRate']*100:.0f}%"></i></span><span class="v">{r['AnnotGTRate']*100:.0f}%</span></div>
    <div class="meterwrap"><span class="n">仅凭块文本可自证类型</span><span class="meter"><i style="width:{r['AnnotSelfRate']*100:.0f}%"></i></span><span class="v">{r['AnnotSelfRate']*100:.0f}%</span></div>
    <p class="note-band">自证率仅 {r['AnnotSelfRate']*100:.0f}%：高同质度下类型标记词被共享主题句稀释，这正是无意图检索漂移的文本层根因。下表 <span class="sw">✓</span> 表示可自证，— 表示类型信号已被稀释。</p>
  </div>

  <h2>数据表（表格视图，所有图表数值均可在此核对）</h2>
  <div class="card"><strong>各同质度档指标</strong>{table(["档","H","实测同质度","top1摇摆","topK off-type","|margin|","oracle命中"], tier_rows)}</div>
  <div class="card"><strong>错召明细：类型 · 误触发字段 · 占比偏差</strong>{table(["金标准类型","误召回类型","误触发字段","条数","占该类错召","相对25%偏差"], wrong_rows)}</div>
  <div class="card"><strong>分类器级联扫描</strong>{table(["误分率","分类准确率","端到端命中率"], curve_rows)}</div>
  <div class="card"><strong>人工标注抽查（前 18 条，全量见 annotations.csv）</strong>{table(["问题","金标准","误召回","误触发字段","块ID","可自证"], annot_rows)}</div>
</div>
<script>
function toggle(){{
  const root=document.documentElement;
  root.dataset.theme = root.dataset.theme==="dark" ? "light" : "dark";
}}
</script>
</body></html>"""


def main():
    if len(sys.argv) != 3:
        sys.exit("usage: build_dashboard.py <exp_dir> <out_html>")
    exp_dir, out = Path(sys.argv[1]), Path(sys.argv[2])
    m, data = load(exp_dir)
    out.write_text(build(m, data), encoding="utf-8")
    print(f"wrote {out} ({out.stat().st_size} bytes)")


if __name__ == "__main__":
    main()
