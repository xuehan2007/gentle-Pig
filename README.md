# gentle-Pig

Gentle Shell 中文版（GPUI 桌面端）的 Go 后端组合包：一个 `gentle-Pig.yaml`（Piglet）+ **7 个融合进二进制的 Go 扩展**，零 Node、零 npm。融合后是单个 `gentle-Pig.exe`（约 72 MB），既能给 GPUI 桌面端当 `--mode rpc` 后端，也能直接当终端版 PiG 使用。

## 成员

| 成员 | 作用 |
| --- | --- |
| `gentle-desktop-go` | GPUI 桌面 RPC：`ask_user_choice`/`ask_user_question`/`todo`/`gentle_ui`/`browser`/`screen`/`gentle_guide`/`gentle_design`/`gentle_design_comments`，**40 个 desktop 方法**（含 `save_profile`、`get_usage_stats`、voice/auth/credentials 等）、3 个事件；`apply_profile` 目前返回 `profile_unavailable`（占位） |
| `websearch-pig` | `web_access` 一个工具（search/check/fetch），引擎在 `extensions/websearch-engine` |
| `pig-btw-go` | `/btw`、`/btw:new`、`/btw:clear`、`/btw:inject`、`/btw:copy` |
| `context-info` | `/context`、`/tools`、`/cost`、`/prompts`（pigpen 上游组件） |
| `pi-subagents` | `subagent` 工具 + `/run-chain`、`/subagents-fleet`（pigpen 0.5.0 lean 版；新增后台子代理循环刹车、失败回退模型、frontmatter `fallbackModels` 与 `profile-fallbacks.json` 活动 profile 回退） |
| `sol-pig` | SoL-Pi 的四个 token 效率机制（Action Fusion / ObservationPack / Evidence-Preserving Reducer / Online Context Compact），只挂钩子、不注册工具 |
| `penro-loop-pig` | 上下文瘦身（L1 入口卸载 + L2 本地裁剪 + 原生 `context_edit` 持久化 + 归档召回），见下文 |
| `pig-mcp-adapter` | PiG 内置成员，保留 `mcp.json` 的 MCP 工具（如 engram） |

`extensions/websearch-engine`、`extensions/pitui` 是依赖目录，不单独加载。`discovery.skills: [user]` 保留 `~/.pig/agent/skills`、`~/.agents/skills` 里的技能。

## penro-loop-pig（上下文瘦身插件）

自维护的 Go piglet（不依赖 Node、不调模型、不改写会话文件），功能蓝本 [pi-live-compact](https://github.com/MerkyorLynn/pi-live-compact) **v0.3.3**，算法上游 [penro-loop](https://github.com/muzhi-xie/penro-loop) **v1.2.1**。

- **L1 入口卸载**：`tool_result` 时把大工具输出（默认阈值动态：≥50% 窗口减半、≥75% 降到 1/4，最低 1500 token；`read` 类翻倍且 ≥12000）归档原文并替换为 `penro-pig-checkpoint` 摘要卡；Pi 1.11+ 内置 `read`/`bash`/`powershell` 的文本 `structuredContent` 放行并原样透传，其他结构化载荷/图片继续跳过。
- **L2 本地裁剪**：`context` 钩子按阈值/滞后/经济性护栏裁剪旧工具结果；per-toolCall 缓存卡片与 token；**`turn_end` 边界写原生 `context_edit` 条目**（`boundary.go`）让裁剪跨重载/分叉/原生压缩保留，`context` 钩子兜底。
- **只追加护栏**：检测 Anthropic 签名 thinking、Google `thoughtSignature`、`reasoning_details`、Responses 推理模型等，命中则整轮不改写；v0.3.2 P0 修复（明文 `openai-completions` 推理字段不误锁）。
- **归档召回**：`penro_context` 工具（`read`/`find`/`list`），归档在 `live-compact/<session-hash>/`，单份上限 16 MB，默认 256 MB / 30 天清理；`find` 有 16 MB 有界读缓存（按大小+mtime 失效）。
- **统计持久化**：`counters.json` 保存 L1/L2 累计、请求数、压缩次数、boundary edits；重启/续会话恢复。
- **lean 模式**：`PENRO_PIG_LEAN=1`（或 `PENRO_PIG_MODE=lean|l1`）启动时不注册 L2/压缩/模型切换钩子，只跑 L1；会话内 `/penro lean on|off` 切换。默认 **full（L1+L2）**。
- **状态栏 / 命令**：`/penro status | lean on|off | statusbar on|off | freeze | unfreeze | enable | disable | help`，别名 `/live-compact`；状态栏可 `PENRO_PIG_STATUS=0` 关闭。

### 固定注入 token 与内存（实测，2026-12）

| 项 | 数值 | 说明 |
| --- | --- | --- |
| 组合包固定注入 | 约 **5.9k token**（含 codemode）/ 5.57k（不含 codemode） | 系统提示 + 16 个工具定义；再加 `AGENTS.md` 约 5.5 KB 后每轮约 7.5k–8k |
| **penro-loop-pig 固定注入** | 约 **314 token**（`penro_context` schema 1,108 字符 ≈ 277 token + `PromptSnippet` 146 字符 ≈ 37 token） | `/penro` 命令不进模型上下文；插件不往系统提示加别的内容 |
| penro-loop-pig 常驻内存 | **< 1 MB**（与 PiG 同进程） | 归档读缓存上限 16 MB（最多 32 个文件，LRU 淘汰） |
| 每会话归档 | 每份被裁输出一份 `.txt` + `.json` 元数据，单份 ≤16 MB | 默认 256 MB / 30 天清理 |
| `gentle-Pig.exe` 进程内存 | 约 **129–175 MB**（`GOGC=20/GOMEMLIMIT=100MiB` 时；长会话约 200 MB） | 重启后空闲约 129 MB |
| GPUI 桌面端 + server + engram | 约 248 + 31 + 21 MB | — |

### 实测效果（4×45KB 工具输出，DeepSeek V4.1 Flash，`compaction.enabled=false`）

| 模式 | 质量 | 费用 | 输入 token | cacheRead | 输出 | 请求/工具 |
| --- | --- | --- | --- | --- | --- | --- |
| 关闭（基线） | 4/4 | $0.007625 | 44,846 | 229,248 | 351 | 9 / 4 |
| **lean（仅 L1）** | 4/4 | **$0.001501（−80.3%）** | 5,141 | 76,736 | 833 | 10 / 6 |
| **full（L1+L2）** | 4/4 | **$0.001447（−81.0%）** | 4,495 | 77,120 | 903 | 10 / 6 |
| 仅 L2（关经济护栏） | 4/4 | $0.010710 | 65,426 | 52,224 | 1,232 | 9 / 4 |

L1 是主要省钱来源；full 略优。L2 默认在低价缓存模型上被经济性护栏跳过（`economy_skipped=true`），不会乱花钱。强制 `START_TOKENS=4000` 时 L2 生成 4 条 `context_edit`，第 5 轮上下文从 ~29k 降到 ~7k，标记仍全对。

### 与原版上游对比（2026-12）

| 维度 | pi-live-compact v0.3.3（Node） | penro-loop v1.2.1（Node） | penro-loop-pig（本 Go 版） |
| --- | --- | --- | --- |
| 运行环境 | Pi/DSH Node 扩展 | Pi Node 扩展 | PiG Go piglet（零 Node） |
| 安装体积 | 数百 KB JS + Node 运行时 | 数百 KB JS + Node 运行时 | 融合进 72 MB 单 exe（插件源码约 186 KB） |
| L1 入口卸载 | 有 | 有 | 有（对齐 v0.3.3） |
| L2 本地裁剪 | 有 | 有 | 有（缓存、滞后、经济性护栏、append-only 护栏） |
| L2 持久化 | 原生 `context_edit` | 原生 `context_edit` | `turn_end` 写原生 `context_edit` + `context` 回退 |
| L3 模型摘要折叠 | 有 | 有 | 未移植（A/B 证明对便宜缓存模型不划算） |
| 原生压缩对齐 | 有 | 有 | 有（`reserveTokens`/`modelOverrides`） |
| 归档/召回 | 有 | 有 | 有（`penro_context`，16 MB 有界读缓存） |
| 统计持久化 | 有 | 有 | 有（`counters.json`） |
| lean 模式 | 无 | 无 | 有（`PENRO_PIG_LEAN=1` / `/penro lean on`） |
| 状态栏控制 | 有 | 有（`/penro settings`） | 有（`/penro statusbar on|off`、`PENRO_PIG_STATUS`） |

## 终端版

`gentle-Pig.exe` 本身就是完整 PiG：双击（或在终端里运行）直接进 TUI，`-p` 一次性问答，`--mode rpc` 给 GPUI 当后端。详细用法见 [docs/terminal.md](docs/terminal.md)。

## 使用

需要 [PiG](https://github.com/Pi-in-Go/PiG) `0.9.6` 或更高。

```bash
# 源模式
pig --piglet ./gentle-Pig.yaml --mode rpc

# 或下载 Release 里的融合二进制（单 exe，无需 Go / Node）
./gentle-Pig.exe --mode rpc
```

GPUI 桌面端通过 `GENTLE_SHELL_BIN` 指向一个启动器（调用 `gentle-Pig.exe %*`）。

## 构建

前置：Go（PiG 0.9.5+ 需要 Go 1.27+，`GOTOOLCHAIN=auto` 会自动拉）。

```bash
export PIG_HOME=<你的 PiG home>
export PIG_CODING_AGENT_DIR=<你的 agent 目录>
export GOTOOLCHAIN=auto
export GOPROXY=https://goproxy.cn,direct

pig piglet validate ./gentle-Pig.yaml
pig piglet build ./gentle-Pig.yaml --format binary --out ./gentle-Pig.exe
```

## 注意

- 扩展的 `go.mod` 必须用新 SDK 模块 `github.com/Pi-in-Go/PiG/extensions/sdk`；老写法 `github.com/MichaelKinsy/PiG/extensions/sdk` 只能子进程跑，`extensionRealization: fused` 会报错。
- `gentle-Pig.yaml` 里 `extensions[].name` 必须等于目录名（PiG 校验 identity）。
- `origins` 的 `local:` 路径不能跳出 piglet 所在目录。
- 融合成员共享一个进程，任何一个 panic 会带走整个后端。

## 子代理角色（agents/）

`agents/` 里是 10 个现成的子代理角色定义（gentle-ai-explore / gentle-ai-worker / gentle-ai-verify / jd-judge-a / jd-judge-b / review-readability / review-reliability / review-resilience / review-risk / jd-fix-agent）。用法：把 `agents/` 整个复制到

```
<数据目录>\agent\agents\
```

之后 `subagent` 工具就能按名字调用这些角色（例如 `subagent({ agent: "gentle-ai-explore", task: "..." })`）。

## 可选：ok-use（Windows 外部桌面控制，不随组合包分发）

**为什么不放进融合组合包**：ok-use 是 Python 写的 MCP/CLI（`uv tool install ok-use`），不是 Go 扩展，不能融合进 `gentle-Pig.exe`，也不该让 Go 后端依赖 Python。它作为**按需外部工具**存在：默认不在后台常驻，需要操作 Gentle Shell 之外的 Windows 窗口时才启动一次 Python 客户端，调用结束即退。

- 安装：`uv tool install ok-use`
- 本目录 `tools/ok-use/` 是按需包装脚本（`ok-use.sh` / `ok-use.cmd` / `ok_use_call.py`），`docs/ok-use.md` 是给 agent 的技能说明；
- 管理员权限（可选）：UAC 关闭后运行 `ok-use install-task --port 8791 --idle-timeout 1800 --at-logon` 注册高权限计划任务，包装脚本里的 `connect()` 会自动走 elevated server；**安全提示**：full admin 下任何同用户进程都可以借它提权，不要同时开 `--auto-approve yes`。
- 如果想让 PiG 直接暴露 `mcp__ok_use__*` 工具，在 `mcp.json` 加 `ok-use` 条目并把 `enabled` 设为 true（`exposure: "codemode"`，只占一行 namespace，不每轮注入工具 schema）。

## websearch-pig

`extensions/websearch-pig` 把 `extensions/websearch-engine`（pi-web-access 的 Go 移植基础 + 本仓库扩展）收成一个 `web_access` 工具，`input` 可以是查询、URL、本地 PDF 路径、claim、responseId 或 JSON 参数。

- 搜索：`brave`、`tavily`、`perplexity`、`exa`、`duckduckgo`、`serpdive`、`kagi`，以及从 pi-web-access v0.49 移植的 `searxng`、`bocha`、`jina`、`firecrawl`、`linkup`、`keenable`、`gemini`（Google Search grounding，需 `geminiApiKey`/`GEMINI_API_KEY`）、`anysearch`（免 key）（配置键沿用原版，如 `searxngBaseUrl`、`bochaApiKey`、`jinaApiKey`、`firecrawlBaseUrl`、`linkupApiKey`、`keenableApiKey`；也支持对应环境变量）。
- 抓取：直接 HTTP + 可读正文提取（含 Next.js RSC / JSON-LD 二次兜底）、RSS/Atom/RSSHub 订阅源转 Markdown、Jina Reader 无 key 兜底、PDF 文本提取（本地 `github.com/ledongthuc/pdf`，按 `pdf.maxPages` 截断，失败且配置了 Gemini key 时自动走 Gemini PDF 提取）、GitHub 仓库本地 `git clone`（+ README/文件树）与 Issue/PR REST 提取（自动复用 `gh auth token` 或 `GITHUB_TOKEN`/`GH_TOKEN`）、YouTube 标题/简介/字幕提取（watch 页 timedtext，失败时尝试本机 `yt-dlp`）、B站/抖音/Vimeo 经本机 `yt-dlp` 提取、Firecrawl 与 Crawl4AI 抓取（配置 base URL 后走 `fetchRouting`）。
- 扩展：`fetchRouting.providers` 支持 `custom:<name>` 自定义抓取 provider（`customFetchProviders` 里配 HTTP endpoint 或本地命令）；按域名记录上次成功的 fetch provider 并优先复用（`.web-search-routing-cache.json`）。
- 仍由原版 Pi npm 扩展负责、Go 融合包暂未移植的能力：OpenAI/xAI/Perplexity/Mistral/Kimi/DeepSeek 等其余模型侧搜索、Chrome cookie 读取与 Gemini Web、Defuddle 兜底、本地视频帧分析、Datalab PDF、自定义 provider 配置。需要这些时在 PiG 里直接装 `npm:pi-web-access` 或 `websearch-pig` 单独使用。

## 发布说明

详见 [docs/release-notes-websearch-pig.md](docs/release-notes-websearch-pig.md)。
