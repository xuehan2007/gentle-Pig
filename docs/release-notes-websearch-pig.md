# websearch-pig 发布说明（2026-12-27）

`websearch-pig`（原名 `pig-web-access-lean`）是 `gentle-Pig` 组合包里的联网搜索/抓取插件：引擎为 `extensions/websearch-engine`（pi-web-access 的 Go 移植 + 本仓库扩展），对外仍只有一个工具 `web_access`，保持 lean 单工具设计。

## 本次更新

### 搜索 provider
- 保留：`brave`、`tavily`、`perplexity`、`exa`、`duckduckgo`、`serpdive`、`kagi`
- 新增：`searxng`（自托管）、`bocha`、`jina`、`firecrawl`、`linkup`、`keenable`（免 key 公共端点）、`gemini`（Google Search grounding，需 `geminiApiKey` / `GEMINI_API_KEY`，默认模型 `gemini-3.8-flash`，可配 `geminiSearchModel`）、`anysearch`（免 key）

### 抓取与特殊 URL
- **PDF**：本地文本提取（`github.com/ledongthuc/pdf`，按 `pdf.maxPages` 截断）；本地失败且配置了 Gemini key 时自动走 Gemini PDF 提取；`pdf.provider` 可设 `auto|gemini|unpdf`。
- **GitHub**：仓库优先用本地 `git clone --depth 1` 缓存（返回克隆路径、README、文件树），失败回退 REST API；Issue/PR 仍走 REST；token 自动读 `GITHUB_TOKEN`/`GH_TOKEN`，否则调用本机 `gh auth token`。
- **YouTube**：watch 页元数据 + timedtext 字幕（自动优先人工 en/zh 字幕），失败时尝试本机 `yt-dlp`。
- **B站 / 抖音 / Vimeo**：检测到视频 URL 且本机有 `yt-dlp` 时提取标题/作者/简介/字幕。
- **RSS / Atom / RSSHub**：订阅源自动转 Markdown 列表（标题、链接、日期、摘要）。
- **现代 JS 页面**：`Next.js RSC` payload 兜底 + JSON-LD Article/WebPage 与 `<article>` 二次提取，失败时才报告 incomplete。
- **Firecrawl / Crawl4AI**：配置 base URL 后走 `fetchRouting`。
- **自定义抓取 provider**：`web-search.json` 的 `customFetchProviders` 支持 HTTP endpoint 或本地命令；在 `fetchRouting.providers` 写 `custom:<name>` 即可调用。
- **路由记忆**：按域名缓存上次成功的 fetch provider（`.web-search-routing-cache.json`，30 天过期，最多 500 条），下次优先复用。

### 其它
- 修复：默认 Gemini 模型更新为 `gemini-3.8-flash`（旧 2.5/2.0 对新用户已下线）。
- 帮助文案（`op=help`）更新了 provider 与特殊 URL 说明，不改工具 schema。
- 固定注入保持：单工具 `web_access`，工具定义 733 字符 ≈ 184 token（按 4 字符/token 估算）；整个 `gentle-Pig` 组合包仍约 5.9k（含 codemode）/ 5.57k（不含），加 `AGENTS.md` 后每轮约 7.5k–8k。

## 验证记录（2026-12-27）
- 通过：`go build`、`go vet`、`go test`。
- 实测通过：本地 PDF 文本提取、GitHub REST 提取与本地 clone（`xuehan2007/gentle-Pig`）、Keenable 公共端点、AnySearch（免 key）、Next.js RSC 合成页面、JSON-LD 二次提取、RSS 解析、custom fetch provider（本地命令）、路由缓存、YouTube `dQw4w9WgXcQ`（标题/简介/字幕 2703 字符）。
- 已安装 `yt-dlp==2026.12.12` 作为 B站/YouTube 兜底；B站/抖音未做真实站点抓取验证。
- 未验证：Gemini 搜索与 PDF（当前网络下 API 返回 429 quota exceeded / 400 User location is not supported，key 已写入 `web-search.json`，需要在受支持地区/有免费额度的项目下重试）；未配 key 的 provider（Bocha/Jina/Linkup/Firecrawl/Crawl4AI 等）仅编译验证。

## 配置示例
```json
{
  "geminiApiKey": "你的 key",
  "geminiSearchModel": "gemini-3.8-flash",
  "customFetchProviders": {
    "rsshub": {
      "url": "http://127.0.0.1:1200/fetch",
      "timeoutSeconds": 30
    }
  },
  "fetchRouting": {
    "allowRemoteHostedProviders": true,
    "providers": ["http", "custom:rsshub", "jina", "http"]
  }
}
```
注意：`fetchRouting.providers` 不能有重复项；自定义 provider 的 HTTP endpoint 接收 `POST {"url": "..."}`，返回纯 Markdown/文本或 `{"content": "...", "title": "..."}`；本地命令则把 URL 作为最后一个参数，stdout 作为 Markdown。

## 已知未移植
Defuddle 原版 JS 兜底、Chrome cookie / Gemini Web、OpenAI/xAI/Perplexity/Mistral/Kimi/DeepSeek 等其余模型 provider、Datalab PDF、自定义 **search** provider（仅实现了 custom fetch）、YouTube 视频画面分析。

## 升级
1. 重启 Gentle Shell（当前运行的 `gentle-Pig.exe` 需要重启才会加载新插件）。
2. 如需 Gemini 搜索，在 `D:\Gentle Shell Gpui\data\agent\web-search.json` 配 `geminiApiKey`。
3. 可选安装 `yt-dlp`（`uv tool install yt-dlp`）获得 YouTube 兜底与 B站/抖音/Vimeo 提取。
