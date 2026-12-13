# Bilibili API OpenAPI 实测与修复报告

本报告记录了使用 [`tools/openapi`](../tools/openapi) 对 `docs/` 下全部 **627** 个 HTTP/HTTPS 接口进行规范转换与实测验证的结果。

## 安全测试策略

为确保测试过程安全、无副作用：
1. **只读查询接口（`SAFE_READ` = 321）**：使用文档中的 `curl` 测试例与标准浏览器请求头，对需要 WBI 签名的接口自动计算 `wts` 与 `w_rid`；请求及报告输出中已自动脱敏用户 ID 与 Cookie。
2. **写操作 / 支付 / 登录 / 删除 / 互动接口（`MUTATING_OR_AUTH` = 306）**：**严禁携带 Cookie、CSRF (`bili_jct`) 或 `access_key`**，仅发送无鉴权空探针以验证服务端路由存活状态（区分存活路由与 HTTP 404/410 已下线接口）。

## 总体统计

- **解析接口总数**：627（对应 616 个唯一 OpenAPI 路径，36 个独立模块文件）
- **实测通过（`passed`）**：278
- **安全探针确认路由存活（`dry_probe_alive`）**：282
- **权限/状态门控存活（`role_gated`）**：11（如风纪委员、转正答题、直播回放等特定账号状态接口）
- **动态路径模板（`template_only`）**：2（`/bfs/dm/{data}.bin`、`/correspond/1/{correspondPath}`）
- **需客户端鉴权/签名（`app_auth_required`）**：3
- **已废弃/失效接口（`deprecated` / `dead_or_404`）**：43（其中 36 个直接返回 HTTP 404，其余返回 `-404` 接口下线 / HTTP 403 / 500 / 502）
- **其他待条件/上游波动（`stale_or_param` / `login_or_risk` / `network_error` 非废弃项）**：8（如 `comment.bilibili.com` DNS 不可达、AI 摘要上游 `-504` 超时、缺少他人私有 ID 等）

## 分模块统计表

| 模块 | 总数 | 实测通过 | 探针存活 | 门控/模板/APP | 已废弃/失效 | 其他 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `activity` | 2 | 2 | 0 | 0 | 0 | 0 |
| `album` | 12 | 0 | 2 | 0 | 10 | 0 |
| `APP_widget` | 5 | 5 | 0 | 0 | 0 | 0 |
| `article` | 7 | 4 | 3 | 0 | 0 | 0 |
| `audio` | 18 | 15 | 3 | 0 | 0 | 0 |
| `bangumi` | 7 | 5 | 2 | 0 | 0 | 0 |
| `blackroom` | 21 | 9 | 7 | 4 | 1 | 0 |
| `broadcast` | 1 | 1 | 0 | 0 | 0 | 0 |
| `cheese` | 3 | 3 | 0 | 0 | 0 | 0 |
| `clientinfo` | 5 | 5 | 0 | 0 | 0 | 0 |
| `comment` | 14 | 8 | 6 | 0 | 0 | 0 |
| `creativecenter` | 37 | 18 | 16 | 0 | 2 | 1 |
| `customerservice` | 2 | 1 | 1 | 0 | 0 | 0 |
| `danmaku` | 25 | 11 | 12 | 1 | 0 | 1 |
| `dynamic` | 44 | 21 | 16 | 0 | 6 | 1 |
| `electric` | 16 | 0 | 16 | 0 | 0 | 0 |
| `emoji` | 5 | 3 | 2 | 0 | 0 | 0 |
| `fav` | 13 | 6 | 7 | 0 | 0 | 0 |
| `garb` | 8 | 6 | 1 | 0 | 1 | 0 |
| `historytoview` | 11 | 4 | 6 | 0 | 1 | 0 |
| `live` | 61 | 32 | 25 | 2 | 1 | 1 |
| `login` | 49 | 6 | 38 | 1 | 4 | 0 |
| `manga` | 18 | 3 | 11 | 3 | 0 | 1 |
| `message` | 34 | 14 | 19 | 1 | 0 | 0 |
| `misc` | 12 | 5 | 7 | 0 | 0 | 0 |
| `newbie_exam` | 13 | 3 | 6 | 4 | 0 | 0 |
| `note` | 9 | 3 | 5 | 0 | 0 | 1 |
| `opus` | 2 | 2 | 0 | 0 | 0 | 0 |
| `search` | 12 | 12 | 0 | 0 | 0 | 0 |
| `teenager` | 1 | 0 | 1 | 0 | 0 | 0 |
| `user` | 80 | 33 | 37 | 0 | 9 | 1 |
| `video` | 60 | 26 | 26 | 0 | 7 | 1 |
| `video_ranking` | 9 | 6 | 2 | 0 | 1 | 0 |
| `vip` | 7 | 4 | 3 | 0 | 0 | 0 |
| `wallet` | 1 | 0 | 1 | 0 | 0 | 0 |
| `web_widget` | 3 | 2 | 1 | 0 | 0 | 0 |

## 本次文档修复与更新清单

### 修复测试例 / 文档错误（均已实测通过）
- [`docs/note/info.md`](../docs/note/info.md)：修正“查询该稿件是否禁止笔记”示例误写为 `/x/note/info` 且缺少 `-G` 的问题，改为 `curl -G 'https://api.bilibili.com/x/note/is_forbid'`。
- [`docs/dynamic/topic.md`](../docs/dynamic/topic.md)：修正 `/x/topic/pub/is_existed` 示例代码块中 `-curl` 拼写错误。
- [`docs/dynamic/detail.md`](../docs/dynamic/detail.md)：修正 `/x/polymer/web-dynamic/v1/detail/pic` 示例代码块中 `-curl` 拼写错误。
- [`docs/video/interact_video.md`](../docs/video/interact_video.md)：原示例 `graph_version=155446` 返回 `99003 剧情图被修改已失效`，更新为当前有效剧情图版本号 `1762245`。
- [`docs/audio/musicstream_url.md`](../docs/audio/musicstream_url.md)：原示例音频 `au682118` 已下架返回 `7201006`，更新示例为可用音频 `au15664`。
- [`docs/cheese/videostream_url.md`](../docs/cheese/videostream_url.md)：原示例请求 1080P60 未带 DASH 参数返回 `-400 not dash`，补充 `fnval=16` 参数说明及示例。
- [`docs/danmaku/history.md`](../docs/danmaku/history.md)：原示例 `month=2020-01` 当前返回 `-400`，更新为有效月份 `2024-01` 并补充说明。

### 标注已下线 / 已失效接口
- [`docs/live/live_bill.md`](../docs/live/live_bill.md)：`/gift/v1/master/getGiftTypes`（接口返回 `-404 接口已下线，请升级到最新版本`）。
- [`docs/creativecenter/railgun.md`](../docs/creativecenter/railgun.md)：`/studio/up-rating/rating/history`（HTTP 404）。
- [`docs/dynamic/basicInfo.md`](../docs/dynamic/basicInfo.md)：`/dynamic_repost/v1/dynamic_repost/repost_detail`、`/dynamic_like/v1/dynamic_like/spec_item_likes`（HTTP 404，提示改用 `detail.md`）。
- [`docs/dynamic/get_dynamic_detail.md`](../docs/dynamic/get_dynamic_detail.md)：`/dynamic_svr/v1/dynamic_svr/get_dynamic_detail`（HTTP 404，提示改用 `detail.md`）。
- [`docs/dynamic/publish.md`](../docs/dynamic/publish.md)：`/vote_svr/v1/vote_svr/create_vote`（HTTP 404）。
- [`docs/video/pbp.md`](../docs/video/pbp.md)：`bvc.bilivideo.com/pbp/data`（HTTP 404）。
- [`docs/video/snapshot.md`](../docs/video/snapshot.md)：`/pvideo`（HTTP 404，提示改用 `/x/player/videoshot`）。
- [`docs/video/summary.md`](../docs/video/summary.md)：`/x/web-interface/view/conclusion/set`（HTTP 404）。
- [`docs/video_ranking/dynamic.md`](../docs/video_ranking/dynamic.md)：`/x/web-interface/dynamic/region`（返回 `-404 啥都木有`）。
- [`docs/historytoview/toview.md`](../docs/historytoview/toview.md)：`space.bilibili.com/ajax/channel/addAllToView`（HTTP 404）。
- [`docs/user/space.md`](../docs/user/space.md)：`space.bilibili.com/ajax/*` 系列旧接口及 `/x/space/lastplaygame`（HTTP 404）。
- [`docs/login/login_action/password.md`](../docs/login/login_action/password.md)：`passport.bilibili.com/web/login/v2`（HTTP 502，提示改用 `/x/passport-login/web/login`）。
- [`docs/garb/color.md`](../docs/garb/color.md)：`club.bilibili.com/api/query.skin.list.do`（HTTP 500）。
