# 123 盘服务端磁力离线 BT — 调研结论与接口链路

> 这是 2026-08 调研的完整结论，供后续接入参考。当前项目**已回退**该功能，
> 磁力离线走 builtin 本地 BT 方案。若要重启原生磁力离线，需先解决下方
> 「阻断点」里的 token 体系问题。

## 一、结论速览

- 123 **服务端原生磁力离线功能仍然可用**（2026-08 实测，油猴脚本仍在维护）。
- 但其 API **不在官方 Open API 文档内**，是网页端（B 端）内部接口。
- 阻断点：B 端接口只认**网页端登录态 token（`authorToken`）**，
  **不认** Open API 的 OAuth access_token。两套 token 不互通。
  本项目走 OAuth，只有 Open API token，因此原生磁力离线**在当前架构下走不通**。

## 二、接口链路（来自 2026-08-13 油猴脚本 + 实测）

### Host 与路径

- **B 端 API host**：`https://api.123278.com/b/api`
  - 注意：**旧域名 `www.123pan.com/b/api` 已失效**（2026-08 起 404 返回 SPA
    `index.html`）。脚本里明确注释「旧域名已失效」。新域名是
    `api.123278.com`。
- resolve：`POST /b/api/v2/offline_download/task/resolve`
- submit：`POST /b/api/v2/offline_download/task/submit`
- 进度查询：**复用官方 Open API** `GET open-api.123pan.com/api/v1/offline/download/process?taskID=<task_id>`
  - 实测：submit 返回的 B 端 `task_id` 能被官方 `/process` 查到
    （`{"code":0,"data":{"process":100,"status":2}}`）。两套体系在进度查询上打通。

### 请求头（resolve / submit 共用）

```
Authorization: Bearer <网页端 authorToken>
platform: web
app-version: 3
Content-Type: application/json;charset=UTF-8
User-Agent: <浏览器 UA，如 Chrome 126>
（可选）Origin: https://www.123pan.com
（可选）Referer: https://www.123pan.com/
（可选）loginuuid: <localStorage LoginUuid>  # 实测不带也能通
```

**关键：`Authorization` 必须是网页端登录态的 `authorToken`，不是 Open API 的 access_token。**

### resolve 请求 / 响应

请求：
```json
{ "urls": "magnet:?xt=urn:btih:<hash>" }
```

响应（实测，已脱去超长 tracker）：
```json
{
  "code": 0,
  "message": "ok",
  "data": {
    "list": [{
      "result": 0,          // 0 = 解析成功
      "err_code": 0,        // 见下表
      "err_msg": "",
      "id": 49736354,       // ← resource_id，submit 时引用
      "name": "流浪地球2...",
      "size": 11265092164,
      "files": [
        { "id": 15855459, "name": "...mkv", "size": ..., "category": 2 },
        { "id": 15855460, "name": "...nfo", "size": ..., "category": 0 },
        ...
      ]
    }]
  }
}
```

- `data.list[0].id` = resource_id（数字）
- `data.list[0].files[].id` = file id（数字），submit 的 `select_file_id` 成员
- `files[].category`：2=视频、0=其他、3=图片（脚本不做过滤，全选；若只下视频可按 category==2 过滤）

#### resolve err_code 映射

| err_code | 含义 |
|---|---|
| 0 | 正常 |
| 1 | 链接无法访问/不支持 |
| 2 | 链接已失效 |
| 3 | 服务繁忙（限流），稍后重试 |
| 4 | 链接格式错误 |
| 5 | 链接已存在离线任务 |

### submit 请求 / 响应

请求：
```json
{
  "resource_list": [{
    "resource_id": 49736354,
    "select_file_id": [15855459, 15855460, 15855461, 15855462, 15855463]
  }],
  "upload_dir": 0            // 目标目录 ID，0 = 根目录
}
```

响应（实测）：
```json
{
  "code": 0,
  "message": "ok",
  "data": {
    "task_list": [{
      "info_hash": "94c6789b3527781d07596f435c4de90b03df062e",
      "third_task_id": "",
      "task_id": 10994141,     // ← 进度查询用，喂给官方 /process
      "result": 0,             // 0 = 提交成功
      "resource_id": 49736354
    }]
  }
}
```

- **注意响应结构**：`task_id` 在 `data.task_list[0].task_id`，不是顶层 `data.task_id`。
- `upload_dir` 是整数目录 ID（不是路径）。

### 进度查询（官方 Open API）

`GET https://open-api.123pan.com/api/v1/offline/download/process?taskID=10994141`
```
Authorization: Bearer <Open API access_token>
Platform: open_platform
```
响应：
```json
{ "code":0, "data": { "process": 100, "status": 2 } }
```
- `process`：0–100
- `status`：0=运行中、1=失败、2=成功、3=重试中

## 三、两套 token 体系（核心阻断点）

| | Open API | B 端网页 API |
|---|---|---|
| Host | `open-api.123pan.com` | `api.123278.com/b/api` |
| Token 来源 | OAuth 授权得到 | 网页登录态 localStorage `authorToken` |
| Token 特征 | JWT，`scope`/`aud`/`iss:123pan` | JWT，`platform:2` |
| 请求头 | `Platform: open_platform` | `platform: web`, `app-version: 3` |
| 能打对方接口？ | ❌ Open API token 打 B 端 → `token is expired` | （未测，大概率也不行） |

实测：用 Open API 的 access_token 打 B 端 resolve，无论带 `platform:web`
还是 `Platform:open_platform`，都返回 `{"code":401,"message":"token is expired"}`。
即 Open API token **不被 B 端接受**。

## 四、网页端 authorToken 怎么拿（脚本的做法）

油猴脚本 `getToken()` 的取值优先级：
1. `localStorage.getItem('authorToken')`（主）
2. `JSON.parse(localStorage.getItem('userInfo')).token`（兜底）
3. cookie 里名字含 `token`/`Token` 的项（再兜底）

即：**在已登录 123 网页版的浏览器里**，从 localStorage 读 `authorToken`。
这个 token 是网页登录态的，**没有 OAuth refresh 机制**，过期后需要重新登录网页版拿新的。

## 五、若要重启接入的设计要点

1. **Token 来源**：必须在 123_Open 的 `Addition` 里新增一个 `WebToken` 字段，
   让用户手动从网页版 localStorage 拷 `authorToken` 填入。
   Open API 的 `d.currentToken()` **不能用**。
   - 代价：用户要手动维护网页端 token，它过期没自动刷新，过期后得重新拷。
2. **Host**：`https://api.123278.com/b/api`（不是 `www.123pan.com/b/api`）。
3. **请求头**：`platform: web` + `app-version: 3` + 浏览器 UA。
4. **流程**：detect magnet → resolve（取 resource_id + 全部 file id）→ submit
   （`data.task_list[0].task_id`）→ 进度复用现有官方 `/process`。
5. **错误码**：resolve `err_code` 1-5 见上表；submit `task_list[0].result != 0` 视为失败。
6. **文件选择**：通用盘应提交磁力内全部文件，不继承上游脚本/工具的「只挑视频」过滤。
7. **安全/风控**：默认关闭 + 节流（复用 intervalGate）+ 失败返回明确错误让用户切 builtin。
   单纯调用未公开 B 端端点不会直接封号，风险来自使用模式（频率/内容/指纹），不是接口本身。

## 六、当前状态

- 项目代码：**已回退**（commit `8ef6139`），磁力走 builtin 本地 BT。
- 本文档：保留接口链路，供后续重启接入或换 token 方案时直接参考。
- 来源：Greasy Fork「123云盘批量离线」脚本（namespace 591150，version 1.0.0.20260813）
  + 用真实 token + 磁力链的全链路实测（resolve/submit/process 均返回 code:0）。
