# truncation — 工具结果截断 → 模型编造 评测

验证"工具返回被截断且无标记时，模型会沿前文补全（编造）；加中性截断标记后改为声明不完整并
弃权"，并把结论沉淀为可机械执行的重取规则。设计依据见 [DESIGN.md](DESIGN.md)。

## 目录

| 文件 | 职责 |
|---|---|
| `trunc_core.py` | 夹具生成、截断、字段有效值三态、标记、应重取集合（纯标准库，确定性） |
| `model_client.py` | 本地 Anthropic 兼容网关客户端；neutral / guarded 两套提示词 |
| `grader.py` | 确定性判分：编造 / lucky / 声明 / 拒答 / 重取 recall |
| `runner.py` | 9 单元 × 16 记录 = 144 次调用，有界并发 + 断点续跑 |
| `regrade.py` | 不重调模型，用最新 grader 对已落盘响应重算 graded |
| `judge_review.py` | 独立 LLM 复核（并发），与自动判分算 Cohen's κ |
| `manual_review.py` | 生成人工复核 CSV（全部编造 + 20% 非编造抽检） |
| `audit_independent.py` | 独立确定性审计（不导入 grader），回填复核 CSV |
| `analyze.py` | 单元指标、Fisher / McNemar、配对 bootstrap CI、字段占比偏差 |
| `stats_util.py` | 纯标准库 Fisher 精确检验与二项检验（数值与 scipy 一致） |
| `compare_prompts.py` | neutral vs guarded 跨提示词条件对比 |
| `report.py` | 生成最终 Markdown 报告 |
| `export_go_fixture.py` | 导出 Go 跨语言一致性测试夹具 |
| `run_guarded_pipeline.sh` | guarded 条件全链路一键脚本 |
| `test_trunc_core.py` | 不触网的确定性单测 |

## 一句话原理

三态按**有效值跨度**而非整行判定：`complete`（有效值完整可见）/ `partial`（cut 切进有效值）/
`missing`（有效值起点在 cut 之后）。**必须重取集合 = partial ∪ missing = 截断位置之后的全部
必填字段**，由 cut 与字段跨度机械算出，不需要模型参与。

## 运行

```bash
make test          # Python 单测（不触网）
make fixture && make go-test   # Go 侧 internal/trunc 单测 + 跨语言一致性
make run MODE=neutral          # 主实验，落 ../../artifacts/eval/raw_responses.jsonl
make judge MODE=neutral        # 独立 LLM 复核
make manual MODE=neutral       # 生成人工复核表，人工填 human_verdict
make analyze MODE=neutral      # stats.json / fabrications.csv / cell_metrics.csv
make report MODE=neutral       # REPORT.md
```

所有脚本以 `python3 -I` 运行（隔离模式），不读取 cwd 或 user site 的包，纯标准库即可完成
除模型调用外的全部环节。网关配置取自环境变量 `ANTHROPIC_BASE_URL / ANTHROPIC_AUTH_TOKEN /
ANTHROPIC_MODEL`。

## 安全说明

脚本不执行工具返回中的任何内容，只把截断文本作为数据发给模型；判分完全离线、确定性。
