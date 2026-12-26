# penro-loop-pig

Gentle Shell 后端 `gentle-Pig` 的 Go 扩展（piglet 成员）：在不调用模型、不依赖 Node、不改写会话文件的前提下给上下文瘦身：

- **L1 入口卸载**：工具结果一产生，超过阈值（默认 6000 token，`read` 类 12000；未显式设置时阈值随剩余空间动态下调：≥50% 可用窗口减半、≥75% 降到 1/4（最低 1500））就归档并替换成 `penro-pig-checkpoint` 预览卡片；JSON/NDJSON 输出还会生成结构摘要（键名/条数/首尾样例），不让大输出进模型/缓存。
- **lean 模式**：`PENRO_PIG_LEAN=1`（或 `/penro lean on`）只跑 L1 入口卸载 + 归档召回，不注册/不执行 L2 裁剪与原生压缩钩子；长会话压到最后仍由原生压缩兜底。
- **L2 持久化裁剪（context_edit）**：在 `turn_end` 边界把选中的旧工具结果以原生 `context_edit` 条目写进会话投影（`targetId`/`replacement`），跨重载、分叉和原生压缩保留；`context` 钩子继续作为旧宿主/首轮的回退路径，两者共用同一阈值、滞后、经济性护栏与缓存。
- **L2 本地裁剪**：每次请求前，把已完成轮次里的大工具结果（默认 ≥1000 token、非错误）换成卡片；原文始终留在会话文件和本地归档。已裁过的卡片每次必重新应用；新卡片受**滞后窗口**（默认上下文再涨 8000 token 或到压力线才批量新增）和**经济性护栏**（按模型 input/cacheRead 单价与 10 次请求收益预估，便宜缓存模型在低压力时跳过不划算的前缀重写；`PENRO_PIG_ECONOMIC_GUARD=off` 可关）。
- **原生压缩兜底**：读取 agent `settings.json` 的 `compaction.reserveTokens` / `modelOverrides`，按 `窗口 - reserve` 计算可用预算；在 `session_before_compact` 对 `length` 停写的空响应且仍有空间时取消一次阈值压缩；不替代 PiG 原生压缩。
- **只追加护栏**：检测签名/加密 reasoning（Anthropic 签名 thinking、redacted、Google `thoughtSignature`/`textSignature`、OpenAI Responses 推理模型等），命中后只做 L1，不重写旧消息。
- **归档与召回**：原文按会话归档（sha256/字节/行数校验、配额裁剪、30 天过期清理），`penro_context` 工具可按行读回/字面搜索/列出。

逻辑蓝本：[pi-live-compact](https://github.com/MerkyorLynn/pi-live-compact) v0.3.3（MIT）；其策略源自 [Penro Loop](https://github.com/muzhi-xie/penro-loop) v1.2.0/v1.2.1（Apache-2.0，见 `NOTICE`/`LICENSE`/`LICENSE-PENRO`）。

## 行为

- 每次 `context` 请求前：`total = 宿主上报的上下文（上次请求，可能已被裁）+ 上次裁剪估算省下的 token`，与本地估算取大；上限用 `可用窗口 = contextWindow - reserve`。
- 默认阈值：`start = min(48000, max(1000, 25% 可用窗口))`，`pressure = min(85% 可用窗口, max(start, 可用窗口 - 24576))`。低于 pressure 时保护当前用户任务（`guardUserSpans=1`）；超过后放开，只保留最近 `keepRounds=3` 轮。
- 卡片前缀 `penro-pig-checkpoint\n这是旧内容摘录…`，包含工具名、toolCallId、原文行数/字符数、归档绝对路径、参数摘录、开头/错误字样行/末尾摘录；同一批消息每次生成稳定结果，对 KV 缓存友好。
- 错误结果默认不裁（`PENRO_PIG_CUT_FAILED=1` 才裁，且 ≥4000 token）；归档写入失败时放弃本次裁剪（fail-closed）。
- L1 跳过：`penro_context`/`edit`/`write`/`todo_write`/`subagent_run`/`job_kill`/`job_list`、嵌套工具调用（`parentToolCallId`）、含非文本块（图片）的结果、参数触碰归档目录的调用；Pi 1.11+ 内置 `read`（字符串 `structuredContent`）与 `bash`/`powershell`（含字符串 `output` 的对象）放行并原样透传 `structuredContent`，其他结构化工具仍跳过。
- 只追加护栏激活时只停 L2，L1 仍可用（新结果不重写旧前缀）。

## 归档位置

默认 `<PIG_CODING_AGENT_DIR>/live-compact/<session-hash>/`（`PENRO_PIG_SHADOW` 覆盖根目录）；每会话配额默认 256MB（`PENRO_PIG_SHADOW_MAX_MB`），超过 30 天的其它会话归档在 `session_start` 清理（`PENRO_PIG_SHADOW_TTL_DAYS`）。

## 命令 / 工具

- `/penro status`（或 `/live-compact status`）— 状态、L1/L2 统计、阈值、原生压缩信息、归档目录、护栏状态。
- `/penro lean on|off` — 当前会话切换 lean（仅 L1）；环境变量 `PENRO_PIG_LEAN=1` 启动时彻底不注册 L2 钩子。
- `/penro freeze` / `unfreeze` — 暂停/恢复新的卸载与裁剪（已有归档仍可读）。
- `/penro enable` / `disable` — 本会话开关。
- `/penro help` — 用法。
- 工具 `penro_context`：
  - `{"action":"read","target":"<toolCallId>","offset":1,"limit":200}` — 按行读回原文（带行号）。
  - `{"action":"find","query":"text","ignoreCase":true}` — 字面/大小写不敏感搜索；加 `"regex":true` 按 Go 正则搜（最多 20 条）。
  - `{"action":"list"}` — 列出已归档的输出。
  - 参数 `ignoreCase` / `regex` 用于 `find`。

## 环境变量

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `PENRO_PIG_ENABLED` | `1` | `0/false/off` 关闭整个扩展 |
| `PENRO_PIG_LEAN` | 空 | 设为 `1` 进入 lean 模式（仅 L1，启动时不注册 L2/压缩钩子）；`PENRO_PIG_MODE=lean|l1` 等效 |
| `PENRO_PIG_INGRESS` | `1` | `0/false/off` 关闭 L1 入口卸载 |
| `PENRO_PIG_INGRESS_MIN_TOKENS` | `6000` | L1 卸载阈值（显式设置后固定；未设置时按可用窗口占用 50%/75% 动态降到 1/2、1/4，最低 1500；read 类翻倍且至少 12000；>200KB 文本强制卸载） |
| `PENRO_PIG_ECONOMIC_GUARD` | `auto` | `auto`/`on`/`off`：L2 低压力裁剪的经济性护栏（模型无定价信息时不拦截） |
| `PENRO_PIG_ECONOMIC_HORIZON` | `10` | 经济护栏预估节省覆盖的后续请求数 |
| `PENRO_PIG_RECUT_GROWTH` | `8000` | L2 新增裁剪的滞后增长 token（0 关闭滞后） |
| `PENRO_PIG_DEBUG` | 空 | 设为 `1` 把决策日志写到 stderr |
| `PENRO_PIG_APPEND_ONLY_GUARD` | `auto` | `auto`/`on`/`off` 只追加护栏 |
| `PENRO_PIG_START_TOKENS` | 自动 | L2 开始裁剪的 token 线 |
| `PENRO_PIG_PRESSURE_TOKENS` | 自动 | 放开当前任务保护的压力线 |
| `PENRO_PIG_GUARD_USER_SPANS` | 自动 | 保护最近 N 个用户轮次 |
| `PENRO_PIG_KEEP_ROUNDS` | `3` | 保留最近 N 个已完结工具轮次（显式设置后按此保留） |
| `PENRO_PIG_KEEP_TOKENS` | `0` | 保留最近轮次至少 N token |
| `PENRO_PIG_MIN_TOKENS` | `1000` | 小于此 token 的结果不裁 |
| `PENRO_PIG_CUT_FAILED` | 空 | 设为 `1` 允许裁错误结果 |
| `PENRO_PIG_FAILED_MIN` | `4000` | 错误结果最小裁剪 token |
| `PENRO_PIG_SHADOW` | agentDir/live-compact | 归档根目录 |
| `PENRO_PIG_SHADOW_MAX_MB` | `256` | 每会话归档配额（0 关闭） |
| `PENRO_PIG_SHADOW_TTL_DAYS` | `30` | 其它会话归档过期天数 |

原生压缩的 reserve 不从环境变量读，读 `<agentDir>/settings.json` 的 `compaction.reserveTokens` 与 `compaction.modelOverrides["provider/model"].reserveTokens`（缺省 16384）。

## 测试

```bash
# 纯函数单测（需要 local go.mod replace 到 PiG staged SDK）
go test ./...
# 真实会话离线回放（可选）
PENRO_PIG_REPLAY_SESSION=<session.jsonl> go test -run TestReplaySession -v
```


## 固定注入 token 与内存（实测，2026-12）

| 项 | 数值 | 说明 |
| --- | --- | --- |
| 固定注入 token | 约 **0.7k** | `penro_context` 工具定义（约 600–700 token）+ `PromptSnippet`（约 25 token）；`/penro` 命令不进模型上下文 |
| 插件常驻内存 | **< 1 MB** | 与 PiG 同进程；归档读缓存上限 16 MB（最多 32 个文件），LRU 淘汰 |
| 每会话归档目录 | 每份被裁工具输出原文一份 `.txt` + `.json` 元数据；单份上限 16 MB；默认 256 MB / 30 天清理 | `live-compact/<session-hash>/` |
| 状态栏 / counters | 约 1 KB 的 `counters.json` | 重启/续会话后恢复 L1/L2 累计 |

## 与原版上游对比（2026-12）

| 维度 | pi-live-compact v0.3.3（Node） | penro-loop v1.2.1（Node） | penro-loop-pig（本 Go 版） |
| --- | --- | --- | --- |
| 运行环境 | Pi/DSH Node 扩展 | Pi Node 扩展 | PiG Go piglet（零 Node） |
| 安装体积 | 数百 KB JS + Node | 数百 KB JS + Node | 融合进 72 MB 单 exe（源码 158 KB） |
| L1 入口卸载 | 有 | 有 | 有（v0.3.3 对齐：builtin `read`/`bash`/`powershell` 文本 `structuredContent` 放行并透传） |
| L2 本地裁剪 | 有 | 有 | 有（per-toolCall 缓存、滞后窗口、经济性护栏、append-only 护栏） |
| L2 持久化 | 原生 `context_edit` | 原生 `context_edit` | `turn_end` 边界写原生 `context_edit`（`boundary.go`），`context` 钩子回退 |
| L3 模型摘要折叠 | 有（可调） | 有 | 未移植（A/B 证明对便宜缓存模型不划算） |
| 原生压缩对齐 | 有 | 有 | 有（`reserveTokens`/`modelOverrides`） |
| 归档/召回 | 有 | 有 | 有（`penro_context read/find/list`，带 16 MB 有界读缓存） |
| 统计持久化 | 有 | 有 | 有（`counters.json`） |
| lean 模式 | 无 | 无 | 有（`PENRO_PIG_LEAN=1` 或 `/penro lean on` 仅 L1） |
| 实测（4×45KB 工具输出，DeepSeek Flash） | — | — | L1-only 费用 −80.3%，L1+L2 −81.0%，质量 4/4 |
