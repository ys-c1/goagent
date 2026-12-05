# 例外简化丢失实验（exp/）

验证「含例外结构的句子是否会被模型简化、丢掉例外」。**主结论为负面结果**：当前模型在干净中文技术文本上对显式例外标记 0 丢失，详见 `REPORT_v2.md`。

## 目录结构

| 文件 | 作用 |
|---|---|
| `corpus.py` | 生成 60 篇语料（4 句式 × 5 主题 × 3 深度），含金标 |
| `rules.py` | 范围表达规则集，4 规则 = 4 例外标记，金标自检 60/60 |
| `run_experiment.py` | v1 先导实验（强提示+范围追问+thinking 开），含判定器、模型客户端 |
| `run_experiment_v2.py` | **v2 主实验**（中性提示+诱导是非问+thinking 关） |
| `probe.py` / `probe2.py` / `probe3.py` / `probe4.py` / `probe5.py` | 7 类加压探针，均 0 丢失 |
| `rejudge.py` | 判定器迭代后离线重算标签（不重新调模型） |
| `review.py` | 导出不含机器判定的盲复核表 |
| `adjudicate.py` | 人工逐条裁定落盘（本研究 120 条全保留） |
| `analyze.py` | 统计检验，`python analyze.py v1|v2` |
| `plots.py` | 三张图，`python plots.py v1|v2`（用 .venv 的 matplotlib） |
| `render_report.py` | 渲染 `REPORT_<ver>.md` |
| `data/corpus.json` | 60 篇语料 |
| `results/raw_runs{,_v2}.json` | 两版全部 120+120 条原始答案与机器标签 |
| `results/review_sheet_v2.json` | 盲复核表 |
| `results/human_review_v2.json` | 人工复核结论 |
| `results/analysis_{v1,v2}.json` | 统计结果 |
| `results/fig{1,2,3}_*_v2.png` | 主实验三张图 |

## 运行环境

- 系统 Python 3.14 带 `-I` 隔离模式跑数据/调用脚本（安全要求）
- matplotlib/scipy 装在仓库根的 `.venv`（系统 Python 受 PEP668 保护）：`../.venv/bin/python analyze.py v2`
- 模型经 `ANTHROPIC_BASE_URL` 网关，仅一个模型 `auto_model/urm`；`thinking` 可用 `{"type":"disabled"}` 关闭

## 一键复现（v2 主实验）

```bash
python3 -I corpus.py
python3 -I rules.py
python3 -I run_experiment_v2.py     # 有断点缓存，中断重跑只补缺失
python3 -I review.py v2
python3 -I adjudicate.py v2
../.venv/bin/python analyze.py v2
../.venv/bin/python plots.py v2
../.venv/bin/python render_report.py v2
```
