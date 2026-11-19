# 数据库

服务器使用 PostgreSQL（Docker 部署中为 `postgres:17-alpine` 服务 `db`，只在 compose 内部网络可达，数据在 `NOTGARUPA_PGDATA`，默认 `./pgdata`）。数据库只保存元数据与状态；文件留在 `data/` 中：资源包在 `store/` 按 sha1 存放，上传的关卡每个一个目录 `uploads/<id>/`。

## 连接与迁移

- 连接：`NOTGARUPA_DATABASE_URL`（PostgreSQL 连接串），为空时使用 libpq 环境变量 `PGHOST`、`PGUSER`、`PGPASSWORD`、`PGDATABASE`、`PGSSLMODE`。compose 设置了后者（密码为 `.env` 的 `POSTGRES_PASSWORD`）。两者都没有时不使用数据库。
- 代码：`db/`（`db.Open` 连接并迁移；迁移在 `db/migrations/NNNN_name.sql`，嵌入二进制）。
- 迁移在启动时按编号依次执行，每个一个事务，已执行的记录在 `schema_migrations`；同时启动的多个进程由 advisory lock 保证只执行一次。
- 迁移只增加（新表、新列、新索引），不删除、不改名：launcher 可以把服务器退回上一版本，旧版本必须能在新的结构上运行。需要删除的内容先停止使用，在之后的版本中再处理。
- 数据库不可达时服务照常运行：launcher 每分钟重试连接，期间的事件留在内存中，连接后按顺序写入。

## 现有的表

### `update_events`（0001）

launcher 为保持服务器最新所做的事，`launcher status`（最近 5 条）与 `launcher history [条数]` 显示：

| 列 | 内容 |
|---|---|
| `at` | 时间 |
| `component` | `server`、`engine`、`skin`、`effect`、`particle`、`background`；`content`（启动时被拒绝的整体内容） |
| `action` | `available`（发现可用版本，notify 策略下每个版本记录一次）、`install`、`refuse`（服务器拒绝加载的内容，已恢复）、`switch`、`rollback`、`crash`、`restart` |
| `from_version`、`to_version` | 版本（镜像中的 devserver 记为 `<版本> (image)`） |
| `ok`、`message` | 是否成功；原因或错误 |

### `levels`、`level_moderation`（0002）

从 GarupaEditor 上传到 NotGarupa! 的关卡（接口、签名与限制见 [UPLOAD.md](UPLOAD.md)）：

| 列 | 内容 |
|---|---|
| `id` | 8 个字符的随机 ID，也是 Sonolus 中的关卡名 |
| `title`、`artists`、`author`、`description`、`tags`、`rating` | 关卡信息 |
| `difficulty`、`full_length` | 难度（`easy` … `special`，未给出时为空）；是否为全长曲（转换时写入关卡数据的 `fullLength`） |
| `hidden` | 不进入列表，只能按 ID 找到 |
| `status` | `published`、`pending`、`rejected`、`removed`；只有 `published` 的关卡被提供 |
| `chart`、`bgm`、`cover`、`data` | 关卡目录 `data/uploads/<id>/` 中四个文件的 SHA-1：`chart.json`（上传的 Garupa JSON）、歌曲、封面、`level.json.gz`（转换后的关卡数据） |
| `bgm_file`、`cover_file` | 歌曲与封面在关卡目录中的文件名（如 `bgm.mp3`、`cover.png`） |
| `preview`、`preview_file` | 预览片段的 SHA-1 与文件名；没有上传时为空，预览为整首歌曲 |
| `illust_background`、`illust_background_file`、`illust_background_data`、`illust_background_configuration` | 自定义背景图片的 SHA-1 与文件名，及其背景数据、配置的 SHA-1；没有上传时为空 |
| `converter`、`habahiro` | 关卡数据的转换器版本（旧版本在启动时重新转换）；是否为 `#HABAHIRO` 谱面 |
| `client`、`created_at`、`updated_at` | 上传的客户端（`X-NotGarupa-Client`，如 `GarupaEditor/0.4.0-alpha.9`；0003 之前为 User-Agent）与时间 |
| `uploader` | 上传者的 Bestdori 用户名（0003 起；之前上传的关卡为空），只在管理中使用 |

`level_moderation` 记录每次状态变化：上传本身（`actor` 为 `upload`）与之后的审核或下架（`ngadmin`），附原因。

### `banned_uploaders`（0003）

被禁止上传的 Bestdori 账号（`ngadmin ban` / `unban` / `bans`）：

| 列 | 内容 |
|---|---|
| `username` | Bestdori 用户名 |
| `reason` | 原因，在拒绝上传时告诉上传者 |
| `banned_at` | 时间 |

## 以后

上传已按 Bestdori 账号区分（`uploader`）；以后需要让上传者管理自己的关卡、或为 Sonolus 玩家提供账号时，再增加 `users`；以及成绩、点赞、举报（`level_results`、`likes`、`reports`）。谱面转换在上传时同步完成，目前不需要任务队列；需要异步处理（音频转码、截取预览）时再增加 `jobs`（`SELECT … FOR UPDATE SKIP LOCKED`）。
