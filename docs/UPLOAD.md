# 关卡上传（NotGarupa!）

NotGarupa! 是服务器根路径上的第四个 Sonolus 服务器（`https://<地址>`；另外三个在 `/official`、`/bestdori`、`/test`），列出从 GarupaEditor 上传的关卡。代码：`cmd/devserver/uploads.go`（上传与 Sonolus 接口）、`db/levels.go`（关卡表）、`cmd/ngadmin`（管理命令）。

目前没有账号与邀请：上传只验证请求来自 GarupaEditor（签名），并按带宽限制大小与频率。

## 接口

NotGarupa! 自己的接口都在根路径下的 `/api/levels`，不占用 Sonolus 规范的 `/sonolus/` 路径（那里只有 Sonolus App 使用的标准接口，见 Sonolus wiki 的 Custom Server Specs）。

`POST /api/levels`，`multipart/form-data`，字段与 GarupaEditor 现有的 NotGarupa 上传一致：

| 部分 | 内容 |
|---|---|
| `title` | 标题，必填 |
| `rating` | 评级，整数 |
| `artists`、`author`、`description` | 艺术家、作者、描述 |
| `tags` | 标签，JSON 字符串数组 |
| `hidden` | `true` 时不进入列表，只能按 ID 找到 |
| `difficulty` | 难度：`easy`、`normal`、`hard`、`expert`、`special`（不区分大小写），可省略；显示为难度标签 |
| `fullLength` | `true` 时为全长曲：引擎把 Miss / Bad 的生命伤害减半（原作 `musicDataType` 为 `full` 的乐曲），并显示 FULL 标签 |
| `chart` | 谱面，只接受 Garupa JSON（GarupaEditor 的谱面格式） |
| `bgm` | 歌曲（音频文件） |
| `cover` | 封面，PNG 或 JPEG |
| `preview` | 预览片段（音频），可省略；省略时预览为整首歌曲 |
| `illustBackground` | 自定义背景，PNG 或 JPEG，可省略；按原作轻量模式的卡面背景显示（见「自定义背景」） |

每个部分只取第一个。成功时返回 `200 {"uid": "<ID>", "status": "published"}`；ID 为 8 个字符（随机，隐藏关卡不能被猜到），也是关卡在 Sonolus 中的名称。之后：

- `GET /api/levels/<ID>/<文件>`：关卡的文件（见「存储」）：`chart.json`（上传的原始 Garupa JSON）、歌曲、封面、预览、`level.json.gz`（关卡数据）。Sonolus 关卡条目中的封面、歌曲、预览与数据也指向这里。
- `GET /sonolus/levels/<ID>`：Sonolus 规范的关卡详情（GarupaEditor 显示的链接）。

只有 `published` 的关卡会被列出、提供详情与文件。

## 存储

每个关卡的文件在它自己的目录 `data/uploads/<ID>/` 中：

| 文件 | 内容 |
|---|---|
| `chart.json` | 上传的 Garupa JSON |
| `bgm.<扩展名>` | 歌曲（按内容识别：mp3、ogg、wav、aiff、au） |
| `cover.<扩展名>` | 封面（png、jpg） |
| `preview.<扩展名>` | 预览片段（上传了才有） |
| `illust-background.<扩展名>`、`illust-background-data.json.gz`、`illust-background-configuration.json.gz` | 自定义背景（png、jpg）与它的 Sonolus 背景数据、配置（上传了才有） |
| `level.json.gz` | 转换后的关卡数据（转换器改变后重新生成） |

关卡信息在数据库的 `levels` 表中（标题、标签、状态等，以及歌曲与封面的文件名和四个文件的 SHA-1；Sonolus App 按 SHA-1 缓存）。上传时文件先写入 `data/uploads/.tmp-*`，关卡得到 ID 并写入数据库时整体改名为关卡目录，所以目录中只有完整的关卡。同一首歌被多个关卡使用时各存一份。

失败时返回 JSON `{"error": "原因"}`：

| 状态码 | 原因 |
|---|---|
| 400 | 内容无效：缺少标题或文件、评级不是整数、标签不是字符串数组、谱面无法转换（附转换器的错误）、歌曲不是音频、封面不是 PNG / JPEG |
| 401 | 没有签名或签名无效、时间相差超过 5 分钟、重复的请求 |
| 408 | 上传超过 `NOTGARUPA_UPLOAD_TIMEOUT` |
| 413 | 超过大小上限 |
| 429 | 同一客户端距上次上传不足 `NOTGARUPA_UPLOAD_INTERVAL`，或已有 `NOTGARUPA_UPLOAD_CONCURRENCY` 个上传在进行；`Retry-After` 给出秒数 |
| 503 | 未配置上传密钥，或数据库不可用 |

谱面在上传时就转换为关卡数据，转换失败直接返回给 GarupaEditor。转换器改变时提高 `uploadConverterVersion`，服务器启动后把旧版本转换的关卡重新转换。

## 签名

请求带三个头：

- `X-NotGarupa-Timestamp`：Unix 秒，与服务器时间相差不超过 5 分钟；
- `X-NotGarupa-Nonce`：16–64 个 `A–Z a–z 0–9 _ -` 字符，每次上传不同（10 分钟内重复的请求被拒绝）；
- `X-NotGarupa-Signature`：下面消息的 HMAC-SHA256（小写十六进制），密钥为上传密钥。

消息为以 `\n` 连接的各行（末尾没有换行）：

```
NotGarupa-Upload-1
<timestamp>
<nonce>
sha256(title)
sha256(rating)
sha256(artists)
sha256(author)
sha256(description)
sha256(tags)
sha256(hidden)
sha256(difficulty)
sha256(fullLength)
sha256(chart)
sha256(bgm)
sha256(cover)
sha256(preview)
sha256(illustBackground)
```

`sha256(x)` 为该部分原始字节（字段为发送的字符串，文件为文件内容）的 SHA-256 小写十六进制；没有发送的部分按空字节计算。签名覆盖全部内容，改动任何部分都会使签名失效。

服务器的密钥为 `NOTGARUPA_UPLOAD_KEYS`（逗号分隔，可同时有多个，便于更换：先加入新密钥、发布使用新密钥的 GarupaEditor，再去掉旧密钥）。

GarupaEditor 的仓库是公开的，所以密钥不能写在源码中：在构建 GarupaEditor 的 Tauri 后端时由环境变量注入（例如 Rust 的 `option_env!("NOTGARUPA_UPLOAD_KEY")`，CI 中来自仓库 Secret），签名在后端计算，前端不接触密钥。这能拒绝伪造 User-Agent 等普通方式发来的上传，但不能阻止有人从 GarupaEditor 的程序中取出密钥；有账号之前，配合下面的频率与大小限制使用，密钥泄露时更换即可。

## 限制

大小与频率按带宽限制：

- 一个上传最多用 `NOTGARUPA_UPLOAD_BANDWIDTH`（字节 / 秒，默认 1 MiB/s）的带宽、`NOTGARUPA_UPLOAD_TIMEOUT`（默认 1 分钟）的时间，所以请求最大为两者之积（默认 60 MiB）；超过的请求在读取前（按 `Content-Length`）或读取中被拒绝。`NOTGARUPA_UPLOAD_BANDWIDTH` 应设为主机入站带宽中允许一个上传占用的部分。文件本身不另设上限。
- 同时进行的上传最多 `NOTGARUPA_UPLOAD_CONCURRENCY` 个（默认 1）。
- 同一客户端（IP；在 Cloudflare 隧道后用 `NOTGARUPA_UPLOAD_CLIENT_IP=CF-Connecting-IP` 取真实地址）每 `NOTGARUPA_UPLOAD_INTERVAL`（默认 1 分钟）只能开始一次上传；被拒绝的上传同样占用这次机会，因为带宽已经用掉。

## 自定义背景

上传了 `illustBackground` 的关卡，Sonolus 条目带一个只属于它的背景条目（`<ID>-illust-background`，标题「自定义背景」，内嵌在关卡条目中，不出现在背景列表里），关卡数据的 `Initialization` 带 `illustBackground`。引擎据此按原作轻量模式（`InGameGraphicsMode.Light`）显示卡面插画的方式显示它：拉伸到 1920×1440 的背景控件、局部 y = −164，舞台保持开场起始姿态，不显示舞台灯光、音箱与荧光棒，亮度为引擎的「背景亮度」选项（默认 80）；`#HABAHIRO` 谱面同样使用自定义背景（只换用 HABAHIRO 皮肤与粒子）。细节与原作依据见引擎的 `docs/LEVEL_DATA.md`。

## 审核

关卡状态：`published`（列出并可游玩；`hidden` 的只能按 ID 找到）、`pending`（等待审核）、`rejected`、`removed`。`NOTGARUPA_UPLOAD_MODERATION=auto`（默认）时上传即发布；`manual` 时上传为 `pending`，审核后发布。每次状态变化记录在 `level_moderation`。管理：

```sh
docker compose exec server /app/ngadmin levels                  # 最近的关卡（-status pending 只看待审核）
docker compose exec server /app/ngadmin level <ID>              # 一个关卡与其状态记录
docker compose exec server /app/ngadmin set <ID> removed 原因     # 下架；published 恢复 / 通过审核
```

状态变化立即生效。下架的关卡不再提供，文件保留在它的目录中，恢复发布后照常使用；要彻底删除时删掉数据库中的行与 `data/uploads/<ID>/`。

## GarupaEditor

GarupaEditor（`dev` 分支 3b13f87 起）按上面的接口上传：Tauri 后端的 `notgarupa_upload_level` 命令（`src-tauri/src/notgarupa_upload.rs`）计算签名、加上三个头，发送到 `https://notgarupa.sov8.cn/api/levels`；密钥在构建时由环境变量 `NOTGARUPA_UPLOAD_KEY` 注入（发布工作流取自 GarupaEditor 仓库的 Secret `NOTGARUPA_UPLOAD_KEY`，它必须在服务器的 `NOTGARUPA_UPLOAD_KEYS` 中）。没有密钥的构建与浏览器版不能上传。

- 发送 `title`、`rating`、`artists`、`author`、`description`、`tags`、`difficulty`（小写）、`fullLength`（全长曲时为 `true`）、`hidden`，以及 `chart`、`bgm`、`cover` 与谱面有自定义背景时的 `illustBackground`，每个部分一次；封面与自定义背景不是 PNG / JPEG 时转换为 PNG。
- GarupaEditor 没有预览片段，不发送 `preview`。
- 原始谱面地址为 `/api/levels/<ID>/chart.json`，关卡链接为 `/sonolus/levels/<ID>`。
- 失败时按状态码显示原因（附服务器的 `error`），429 时显示 `Retry-After` 的秒数。
