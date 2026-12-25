# gentle-desktop-go — PiG 的 Go Desktop RPC 扩展

给 Gentle Shell GPUI 用的 Desktop RPC 后端，用 PiG 的 Go SDK 写，替代 gentle-pi
那 39 个 TS 方法里的常用部分。

## 两个文件

| 文件 | 做什么 |
| --- | --- |
| `gentle-desktop-go/extension.go` | Go 扩展本体：`pip/gentle:desktop` 命令，处理 RPC 请求 |
| `gentle-desktop-bridge/gentle-desktop-bridge.ts` | 极小的 TS 桥接：把 gentle-pi 的 owner service（后台任务/子代理/用量）用 JSON 转发给 Go |

**为什么需要 TS 桥接**：gentle-pi 的后台任务（jobs）、子代理（agents）、订阅用量
（usage）三个 owner 是 TS 扩展里的**函数对象**，通过 `respond(service)` 回调发布，
函数过不了进程边界。桥接订阅同一个 service channel、留住对象、再通过共享的
event bus（`gentle-desktop-go:ask` / `gentle-desktop-go:answer`）以纯 JSON 转发。

**桥接是自包含的**：不 import gentle-pi 的任何文件，只订阅它公开的三个 channel
名，所以上游搬文件不会把桥接弄坏。找不到 owner 就回 `*_unavailable`，Go 侧降级。

## 装法

```sh
# Go 扩展
pig -e <path-to-this-repo>/gentle-desktop-go

# TS 桥接（可选；不加它则 jobs/agents/usage 走纯 Go 降级）
# 加载桥接时必须同时设置 GENTLE_DESKTOP_BRIDGE=1，否则 Go 侧直接跳过桥接调用
pig --extension <path-to-this-repo>/gentle-desktop-bridge/gentle-desktop-bridge.ts
```

`pig-backend.cmd` 里就是这两条的组合（见 `pig-backend.cmd` 的 `-e` 与 `--extension`）。

## 上游更新时看这里

### 会受影响的地方（改了什么 → 怎么改）

| 上游改的 | 看哪里 | 怎么改 |
| --- | --- | --- |
| gentle-pi 的 Desktop RPC 方法**名字**变了 | GPUI `crates/pi-rpc/src/desktop_rpc.rs` 的 `DesktopMethod::as_str` | 把 `extension.go` 里 `methods()`/`handle()` 的字符串对应上 |
| 某方法**响应字段**变了 | 同一个 `desktop_rpc.rs` 的 `from_data` 解码函数 | 改 `extension.go` 里对应 `handle*` 返回的 map |
| gentle-pi 的 owner service **channel 名**变了 | `lib/desktop-rpc-*.ts` 的 `*_SERVICE_CHANNEL` 常量 | 改 `gentle-desktop-bridge.ts` 顶部的 `CH_*` |
| owner service 的**方法形状**变了 | `lib/desktop-rpc-jobs.ts` 等里的 `DesktopJobsService` / `DesktopAgentsService` / `DesktopUsageService` 接口 | 改 TS 桥接的 `callOwner()` |
| usage 的**线格式**变了 | `lib/desktop-rpc-usage.ts` 的 `projectUsageEntry` / `desktopUsageStatus` | 改桥接里的 `projectUsage()` |
| gentle-pi 改了 `permission-mode.json` 格式 | `lib/permission-mode-policy.ts` | 改 `extension.go` 的 `permissionDarkDefault()` |
| gentle-pi 改了 review mode CLI | `lib/native-review-cli.ts`、`gentle-ai review mode --help` | 改 `runReviewStatus()` / `runReviewSet()` |
| gentle-pi 改了 `tasks/*.json` 的 TaskRecord | `lib/agents-history.ts` 的 `saveTask` | 改 `extension.go` 的 `taskRecord` 结构体 |
| **GPUI 新增方法** | 它会在 `capabilities` 里找 | 在 `methods()` 加名字，在 `handle()` 加 case |

### 判断哪些事不用做的原则

GPUI 是**能力协商**的：扩展在 `capabilities` 里声明什么，GPUI 才调什么；没声明的
走它自己的降级路径（读文件、走旧逻辑），**不会报错**。所以：

- 上游加了新方法 → 先看 GPUI 有没有非它不可的功能，没有就不加
- 已经有降级路径的方法（比如更新状态、遥测、认证状态）→ 可以不做

### 现在的实现清单（26 个方法）

**纯 Go（不依赖 TS）**：capabilities / get_status / get_permission_mode /
set_permission_mode / get_review_mode / set_review_mode / get_profile_binding /
get_background_subagents / get_config / set_config / get_snapshot / list_sessions /
switch_session / get_changes / get_change_diff / list_agent_definitions

**走 TS 桥接，有纯 Go 降级**：list_jobs / cancel_job / get_job_output /
list_subagents / cancel_subagent / get_subagent_thread / get_subscription_usage /
refresh_subscription_usage

**桥接没起来时的降级**：list_jobs→`[]`、list_subagents→磁盘 tasks/*.json、
usage→`[]`、cancel/output/thread→`not_found`。**不会报错**。

### 没实现的（19 个，按需再加）

`get_usage_stats`(空统计) / `apply_profile`(profile_unavailable) /
`get_job_output` 之外的低频：voice ×5、telemetry ×2、get_update_status、
get_auth_status、reload_credentials、get_design_canvas、clear_profile_binding、
set_background_subagents、get_usage_stats、apply_profile。

## 编译

```sh
cd gentle-desktop-go
GOROOT='D:\ALma\gentle-shell\tools\go' GOTOOLCHAIN=local \
  GOPATH='D:\ALma\config\scratch\pigtest\go-home' \
  PATH='/d/ALma/gentle-shell/tools/go/bin:$PATH' go build ./...
```

（`go.mod` 只依赖 `github.com/MichaelKinsy/PiG/extensions/sdk v0.9.0`，上游 SDK
升级时改这一行。）

## 测试脚本

`../test-six.js`（第一批 6 方法）、`test-thirteen.js`（13 方法）、
`test-bridge.js`（桥接 + 真实 owner）、`test-refresh.js`（usage refresh）、
`test-degrade.js`（不加载桥接的降级）、`test-git.js`（真实 git 仓库的 changes）。
