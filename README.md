# gentle-Pig

Gentle Shell 中文版（GPUI 桌面端）的 Go 后端组合包：一个 `gentle-Pig.yaml`（Piglet）+ 6 个融合进二进制的 Go 扩展，零 Node、零 npm。

## 成员

| 成员 | 作用 |
| --- | --- |
| `gentle-desktop-go` | GPUI 桌面 RPC：`ask_user_choice`/`ask_user_question`/`todo`/`gentle_ui`/`browser`/`screen`/`gentle_guide`/`gentle_design`/`gentle_design_comments`，31 个 desktop 方法、3 个事件 |
| `pig-web-access-lean` | `web_access` 一个工具（search/check/fetch），引擎在 `extensions/websearch-engine` |
| `pig-btw-go` | `/btw`、`/btw:new`、`/btw:clear`、`/btw:inject`、`/btw:copy` |
| `context-info` | `/context`、`/tools`、`/cost`、`/prompts`（pigpen 上游组件） |
| `pi-subagents` | `subagent` 工具 + `/run-chain`、`/subagents-fleet`（pigpen 0.5.0，lean 版 `extension.go`） |
| `sol-pig` | SoL-Pi 的四个 token 效率机制（Action Fusion / ObservationPack / Evidence-Preserving Reducer / Online Context Compact），只挂钩子、不注册工具 |

`extensions/websearch-engine`、`extensions/pitui` 是依赖目录，不单独加载。`pig-mcp-adapter` 是 PiG 内置成员，保留 `mcp.json` 的 MCP 工具。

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

## 固定注入与内存占用（实测，2026-12）

| 项 | 数值 |
| --- | --- |
| 固定注入（系统提示 6,793 字符 + 16 个工具定义 13,869 字符） | 约 **5,900 token**（含 codemode，供 MCP/engram 使用） |
| 不含 codemode（不用 MCP 时） | 约 5,570 token |
| 再加 `AGENTS.md`（约 5.5 KB） | 实际每轮约 **7,500–8,000 token** |
| `gentle-Pig.exe` 内存占用 | 约 **165 MB**（GOGC=20、GOMEMLIMIT=100MiB，长会话 ~200 MB） |
| GPUI 桌面端 + 两个 server + engram | 约 268 + 31 + 21 MB |

工具清单（16）：read、bash、edit、write、ask_user_choice、ask_user_question、todo、gentle_ui、browser、screen、gentle_guide、gentle_design_comments、gentle_design、web_access、subagent、codemode。

## 子代理角色（agents/）

`agents/` 里是 10 个现成的子代理角色定义（gentle-ai-explore / gentle-ai-worker / gentle-ai-verify / jd-judge-a / jd-judge-b / review-readability / review-reliability / review-resilience / review-risk / jd-fix-agent）。用法：把 `agents/` 整个复制到

```
<数据目录>\agent\agents\
```

之后 `subagent` 工具就能按名字调用这些角色（例如 `subagent({ agent: "gentle-ai-explore", task: "..." })`）。
