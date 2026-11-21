# Merging two independent audits of one module

Two auditors (Codex = report A, Claude Opus = report B) audited the same module of the htmlcss CSS engine independently, using the same brief (docs/audit/briefs/00-common.md plus the module brief). Your job is to produce ONE merged, verified report for the module.

## Rules
- Read 00-common.md and the module brief first: they define sources (pinned local specs, Chromium source, the engine code) and the license rule.
- Then read both reports in full.
- Align findings: same underlying issue = one row, even if worded differently or cited at different lines.
- Verification:
  - Every finding reported by only ONE auditor with impact 高: open the cited engine code (and spec / Blink if the claim depends on it) and decide 确认 / 否定 / 部分成立.
  - Every point where the two reports DISAGREE (one says implemented, the other missing; different root causes; different severities by two levels): open the code and decide; explain briefly.
  - Findings both auditors report: spot-check the cited engine path:line still says what they claim (one look is enough); mark 双方一致.
  - Single-source findings of impact 中/低: carry them over marked 未复核 unless cheap to check.
  - You may run existing tests (`go test -run X ./htmlcss/` etc. in the repo) to confirm a behavior. Do not add test files, do not edit anything except your output file.
- Cite path:line only for lines you opened. Keep the license note (LGPL/BSD) for each Blink file.
- Write in Chinese; identifiers in English.

## Output structure (Markdown)
1. 摘要 — 10 lines max: the module's state and the top risks.
2. 合并差距表 — one row per issue: 编号 | 特性/问题 | 规范出处 | 现状 + path:line | Blink 参照 (path:line, LGPL/BSD) | 影响 高/中/低 | 改动量 S/M/L | 来源 (A / B / A+B) | 核实 (双方一致 / 已复核确认 / 已复核否定 / 部分成立 / 未复核).
   Sort by impact, then by 改动量.
3. 分歧裁决 — each disagreement, what each report said, what the code shows, verdict.
4. 结构性问题 — merged list, each with Blink's design and why it avoids the bug class.
5. WPT — merged directories, counts (recount if the two differ), cheapest entry points.
6. 合并后的重做顺序 — one sequence reconciling both proposals, each step with acceptance criteria.
7. 被否定或降级的结论 — listed so nobody re-reports them.
