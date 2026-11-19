# 关卡上传（NotGarupa!）

NotGarupa! 是服务器根路径上的第四个 Sonolus 服务器（`https://<地址>`；另外三个在 `/official`、`/bestdori`、`/test`），列出从 GarupaEditor 上传的关卡。代码：`cmd/devserver/uploads.go`（上传与 Sonolus 接口）、`db/levels.go`（关卡表）、`cmd/ngadmin`（管理命令）。

上传使用 Bestdori 账号：GarupaEditor 登录 Bestdori 后，上传时附带 Bestdori 登录与自身版本，服务器向 Bestdori 确认登录、验证请求来自足够新的 GarupaEditor（签名），频率与封禁按 Bestdori 账号计算，大小按带宽限制。关卡显示的作者仍是上传时填写的谱面作者。

## 接口

NotGarupa! 自己的接口都在根路径下的 `/api/levels`，不占用 Sonolus 规范的 `/sonolus/` 路径（那里只有 Sonolus App 使用的标准接口，见 Sonolus wiki 的 Custom Server Specs）。

`POST /api/levels`，`multipart/form-data`，并带下面的请求头（见「请求头」与「签名」）。表单字段与 GarupaEditor 现有的 NotGarupa 上传一致：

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

失败时返回 JSON `{"error": "原因", "code": "代码"}`：`error` 是可以直接显示的说明，`code` 供 GarupaEditor 按代码显示自己的提示（不认识的代码显示 `error`）。

| 状态码 | `code` | 原因 |
|---|---|---|
| 400 | `invalid_upload` | 内容无效：缺少标题或文件、评级不是整数、标签不是字符串数组、谱面无法转换（附转换器的错误）、歌曲不是音频、封面不是 PNG / JPEG |
| 401 | `login_required` | 没有 Bestdori 登录：「上传需要登录 Bestdori 账号。」 |
| 401 | `login_expired` | Bestdori 不接受这个登录（已退出或过期）：「Bestdori 登录已失效，请重新登录。」 |
| 401 | `invalid_signature` | 没有签名或签名无效、时间相差超过 5 分钟、重复的请求：「上传请求校验失败。」 |
| 403 | `account_banned` | 账号被禁止上传：「该账号已被禁止上传：原因」 |
| 408 | `upload_timeout` | 上传超过 `NOTGARUPA_UPLOAD_TIMEOUT` |
| 413 | `upload_too_large` | 超过大小上限 |
| 426 | `client_outdated` | 没有 `X-NotGarupa-Client`、不是 GarupaEditor，或版本低于 `NOTGARUPA_UPLOAD_MIN_CLIENT_VERSION`：「GarupaEditor 版本过低，请更新到 x 或更高版本。」 |
| 429 | `rate_limited` | 同一账号距上次上传不足 `NOTGARUPA_UPLOAD_INTERVAL`、已有 `NOTGARUPA_UPLOAD_CONCURRENCY` 个上传在进行，或同一地址登录验证失败过多；`Retry-After` 给出秒数，说明中也写明 |
| 500 | `server_error` | 保存失败 |
| 503 | `bestdori_unavailable` | 无法向 Bestdori 确认登录（连不上、超时、Bestdori 返回错误或不是账号数据）：「暂时无法连接 Bestdori，请稍后再试。」，`Retry-After: 60` |
| 503 | `uploads_unavailable` | 未配置上传密钥，或数据库不可用：「服务器暂不接受上传。」 |

服务器先检查请求头能决定的内容（客户端与版本、Bestdori 登录、封禁、频率），全部通过后才读取请求体，所以被拒绝的上传不占用带宽；签名覆盖请求体，在读取后验证。

谱面在上传时就转换为关卡数据，转换失败直接返回给 GarupaEditor。转换器改变时提高 `uploadConverterVersion`，服务器启动后把旧版本转换的关卡重新转换。

## 请求头

- `X-NotGarupa-Client`：客户端名与版本，`GarupaEditor/<版本>`（如 `GarupaEditor/0.4.0-alpha.9`），版本按语义化版本比较（`0.4.0-alpha.10` 晚于 `0.4.0-alpha.9`，预发布版早于正式版）。低于 `NOTGARUPA_UPLOAD_MIN_CLIENT_VERSION`（空时不限）时返回 `client_outdated`。以后上传接口改变时提高这个版本，旧的 GarupaEditor 会得到明确的提示。
- `X-NotGarupa-Bestdori-Session`：GarupaEditor 登录 Bestdori 时 `/api/user/login` 设置的 Cookie（即之后请求 Bestdori 时发送的 `Cookie` 头）。服务器把它作为 `Cookie` 请求 `https://bestdori.com/api/user/me`，`{"result": true, "username": …}` 时以 `username` 为上传者，`{"result": false}` 时为 `login_expired`，其他情况（连不上、超时、错误状态、不是账号数据）为 `bestdori_unavailable`。这个值只用于这一次请求，不写入日志与数据库；确认过的登录按其 SHA-256 记住 5 分钟，期间不再询问 Bestdori。
- `X-NotGarupa-Timestamp`、`X-NotGarupa-Nonce`、`X-NotGarupa-Signature`：签名，见下。

## 签名

签名证明请求来自 GarupaEditor，并把客户端版本、Bestdori 登录与全部内容绑在一起。请求带三个头：

- `X-NotGarupa-Timestamp`：Unix 秒，与服务器时间相差不超过 5 分钟；
- `X-NotGarupa-Nonce`：16–64 个 `A–Z a–z 0–9 _ -` 字符，每次上传不同（10 分钟内重复的请求被拒绝）；
- `X-NotGarupa-Signature`：下面消息的 HMAC-SHA256（小写十六进制），密钥为上传密钥。

消息为以 `\n` 连接的各行（末尾没有换行）：

```
NotGarupa-Upload-2
<timestamp>
<nonce>
<X-NotGarupa-Client 的值>
sha256(X-NotGarupa-Bestdori-Session 的值)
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

`sha256(x)` 为该部分原始字节（字段为发送的字符串，文件为文件内容）的 SHA-256 小写十六进制；没有发送的部分按空字节计算。签名覆盖全部内容，改动任何部分（包括换成别的客户端版本或别的登录）都会使签名失效。旧的 `NotGarupa-Upload-1` 签名不再接受（它们也不带 `X-NotGarupa-Client`，先得到 `client_outdated`）。

服务器的密钥为 `NOTGARUPA_UPLOAD_KEYS`（逗号分隔，可同时有多个，便于更换：先加入新密钥、发布使用新密钥的 GarupaEditor，再去掉旧密钥）。

GarupaEditor 的仓库是公开的，所以密钥不能写在源码中：在构建 GarupaEditor 的 Tauri 后端时由环境变量注入（例如 Rust 的 `option_env!("NOTGARUPA_UPLOAD_KEY")`，CI 中来自仓库 Secret），签名在后端计算，前端不接触密钥。这能拒绝伪造 User-Agent 等普通方式发来的上传，但不能阻止有人从 GarupaEditor 的程序中取出密钥；取出密钥的人仍然需要一个 Bestdori 账号才能上传，而账号可以被限制频率与封禁，密钥泄露时更换即可。

## 限制

大小按带宽限制，频率与封禁按 Bestdori 账号：

- 一个上传最多用 `NOTGARUPA_UPLOAD_BANDWIDTH`（字节 / 秒，默认 1 MiB/s）的带宽、`NOTGARUPA_UPLOAD_TIMEOUT`（默认 1 分钟）的时间，所以请求最大为两者之积（默认 60 MiB）；超过的请求在读取前（按 `Content-Length`）或读取中被拒绝。`NOTGARUPA_UPLOAD_BANDWIDTH` 应设为主机入站带宽中允许一个上传占用的部分。文件本身不另设上限。
- 同时进行的上传最多 `NOTGARUPA_UPLOAD_CONCURRENCY` 个（默认 1），不分账号：它保护的是服务器的带宽。
- 同一 Bestdori 账号每 `NOTGARUPA_UPLOAD_INTERVAL`（默认 1 分钟）只能开始一次上传；通过登录验证后被拒绝的上传同样占用这次机会，因为带宽已经用掉。
- 登录验证失败（`login_expired`）的请求不计入账号，但同一地址（IP；在 Cloudflare 隧道后用 `NOTGARUPA_UPLOAD_CLIENT_IP=CF-Connecting-IP` 取真实地址）在一个 `NOTGARUPA_UPLOAD_INTERVAL` 内失败 10 次后，到这段时间结束前不再接受它的上传。
- 被封禁的账号（`ngadmin ban`）的上传返回 `account_banned`，已上传的关卡不受影响（需要时另行下架）。

## 自定义背景

上传了 `illustBackground` 的关卡，Sonolus 条目带一个只属于它的背景条目（`<ID>-illust-background`，标题「自定义背景」，内嵌在关卡条目中，不出现在背景列表里），关卡数据的 `Initialization` 带 `illustBackground`。引擎据此按原作轻量模式（`InGameGraphicsMode.Light`）显示卡面插画的方式显示它：拉伸到 1920×1440 的背景控件、局部 y = −164，舞台保持开场起始姿态，不显示舞台灯光、音箱与荧光棒，亮度为引擎的「背景亮度」选项（默认 80）；`#HABAHIRO` 谱面同样使用自定义背景（只换用 HABAHIRO 皮肤与粒子）。细节与原作依据见引擎的 `docs/LEVEL_DATA.md`。

## 审核

关卡状态：`published`（列出并可游玩；`hidden` 的只能按 ID 找到）、`pending`（等待审核）、`rejected`、`removed`。`NOTGARUPA_UPLOAD_MODERATION=auto`（默认）时上传即发布；`manual` 时上传为 `pending`，审核后发布。每次状态变化记录在 `level_moderation`。管理：

```sh
docker compose exec server /app/ngadmin levels                  # 最近的关卡（-status pending 只看待审核，-uploader <用户名> 只看某个账号的）
docker compose exec server /app/ngadmin level <ID>              # 一个关卡与其状态记录
docker compose exec server /app/ngadmin set <ID> removed 原因     # 下架；published 恢复 / 通过审核
docker compose exec server /app/ngadmin ban <用户名> 原因          # 禁止一个 Bestdori 账号上传
docker compose exec server /app/ngadmin unban <用户名>            # 解除
docker compose exec server /app/ngadmin bans                    # 被禁止上传的账号
```

关卡的上传者（`levels.uploader`，Bestdori 用户名）只在管理中使用，不在 Sonolus 中显示。

状态变化立即生效。下架的关卡不再提供，文件保留在它的目录中，恢复发布后照常使用；要彻底删除时删掉数据库中的行与 `data/uploads/<ID>/`。

## GarupaEditor

GarupaEditor 按上面的接口上传：Tauri 后端的 `notgarupa_upload_level` 命令（`src-tauri/src/notgarupa_upload.rs`）计算签名、加上请求头，发送到 `https://notgarupa.sov8.cn/api/levels`；密钥在构建时由环境变量 `NOTGARUPA_UPLOAD_KEY` 注入（发布工作流取自 GarupaEditor 仓库的 Secret `NOTGARUPA_UPLOAD_KEY`，它必须在服务器的 `NOTGARUPA_UPLOAD_KEYS` 中）。没有密钥的构建与浏览器版不能上传。

- `X-NotGarupa-Client` 为 `GarupaEditor/<构建时的版本>`（Cargo 包版本，与发布版本号一致）。
- `X-NotGarupa-Bestdori-Session` 为 GarupaEditor 后端保存的 Bestdori 登录（「Bestdori 账号」中登录），前端不接触它；没有登录时不发送请求，直接按 `login_required` 提示。服务器返回 `login_expired` 时，GarupaEditor 重新检查登录，清除失效的登录并提示重新登录。
- 发送 `title`、`rating`、`artists`、`author`、`description`、`tags`、`difficulty`（小写）、`fullLength`（全长曲时为 `true`）、`hidden`，以及 `chart`、`bgm`、`cover` 与谱面有自定义背景时的 `illustBackground`，每个部分一次；封面与自定义背景不是 PNG / JPEG 时转换为 PNG。
- GarupaEditor 没有预览片段，不发送 `preview`。
- 原始谱面地址为 `/api/levels/<ID>/chart.json`，关卡链接为 `/sonolus/levels/<ID>`。
- 失败时，账号、版本、签名、封禁与频率的原因（`login_required`、`login_expired`、`bestdori_unavailable`、`client_outdated`、`invalid_signature`、`account_banned`、`rate_limited`、`uploads_unavailable`）直接显示服务器的说明，其他按状态码显示原因并附上服务器的 `error`。
