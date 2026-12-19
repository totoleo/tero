# Tero 合成负载实验归档

[实验复盘](retrospective/README.md) · [离线 HTML](retrospective/report.html) · [20 条经验与成立条件](retrospective/evidence/conditions.csv) · [五个 Codex 技能](../.agents/skills)

代码对应 [PR #8](https://github.com/totoleo/tero/pull/8) 的 f4f41f1，性能基线为 64e56ed。所有消息均由本地生成。服务占比是一组假设，未采集或下载线上流量。

## 如何查找记录

[逐文件索引](records.tsv) 列出 8,729 个文件的相对路径、归属目录、状态、字节数和 SHA-256。路径相对于 tero-native。raw 下有 4,451 个 JSONL 文件，包括压缩文件，共 235,455 行，含 213,652 个计时窗口。计数包括对照、短测和未完成实验中的完整批次，不能把每个窗口视为独立样本。相同数据可能在不同验证环节出现。索引保留每个路径。

- [原始实验](tero-native/raw/) 按研究分目录。用 plan.json 看输入、版本和顺序。每份 JSONL 首行含输入摘要，后续行保存各操作的实际处理量和时序。
- [运行日志](tero-native/session/) 包括预检、失败尝试、调试、阶段日志、复跑和中断片段。标为 interrupted 的文件只供排查。saved 表示已归档，不代表测试成功。
- [模拟器](tero-native/session/tero-simulator.zip) 附带 [10% 嵌套样例](tero-native/example/result.html)。可按[使用说明](tero-native/SIMULATOR.md)调整配比。
- [研究笔记](tero-native/README.md)、[复现命令](tero-native/RUNBOOK.md) 和 [源码快照](tero-native/sources/) 保留停止时的状态。笔记中的后续计划、旧版交互页与部分链接可能尚未更新。以实际存在的记录为准。
- [提交前验证](tero-native/session/pre-push/) 包含栈移动问题修复前后的失败和通过日志。不同测试命令的结果分别存放。

## 实验停止点

[Go 1.26](tero-native/raw/replication/go126/seed-summary.csv) 和 [Go 1.27](tero-native/raw/replication/go127/seed-summary.csv) 的解码复测已完成。[零容量追加](tero-native/raw/controls/cold-empty/seed-summary.csv) 已完成。1 KiB 轮换缓冲实验 cold-fixed 在第 53 批中断，保留了 52 批完整记录及第 53 批片段。其他后续队列没有恢复。实现文件和预检结果不能代替正式计时。

计时指向各实验各自的源码版本。PR 在此后修复了编码回调引起栈迁移时的输出地址问题。最终合并代码通过了本地正确性测试，未在最终提交上重跑整套性能实验。分支中的候选补丁和 Git bundle 用来重建历史版本，不要直接叠加至最新 PR。

## 校验

在本目录中运行以下命令。第一条核对完整文件内容，第二条从存档重算索引。

```sh
sha256sum --quiet -c SHA256SUMS
python3 -B index_records.py
git diff --exit-code -- records.tsv
```
