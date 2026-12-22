# sonolus-notgarupa-server

NotGarupa 的谱面转换器与 Sonolus 路由服务：把 GarupaEditor 的 Garupa JSON（以及 Bestdori 官方谱面 JSON）转换为 Ex-Garupa 引擎读取的 Sonolus LevelData，并提供四个 Sonolus 服务器端点（`/sonolus`、`/official/sonolus`、`/bestdori/sonolus`、`/test/sonolus`）及其媒体资源路由。

网站、数据库、上传 API、launcher 与 Docker 部署位于中心仓库 `notgarupa-server`。

- 转换器设计：[docs/CONVERTER.md](docs/CONVERTER.md)
- 输出的关卡数据格式由引擎约定：`sonolus-notgarupa-engine/docs/LEVEL_DATA.md`
- 资源条目名由引擎约定：`sonolus-notgarupa-engine/docs/RESOURCE_CONTRACT.md`

## 目录

| 路径 | 内容 |
|---|---|
| `notgarupa/` | 无第三方依赖的共用定义（兼容 `js/wasm`）：四个源列表、音频 MIME 嗅探、中心与 Sonolus 服务间的协议结构 |
| `levelconv/` | 谱面 → Sonolus LevelData 转换器（Garupa JSON、Bestdori JSON；官方 BMS → Garupa JSON），以及 `GzipJSON` / `HabahiroData` |
| `bestdori/` | Bestdori 官方曲目列表与素材、社区谱面接口与账号验证，带磁盘缓存 |
| `ayachan/` | Ayachan 测试服接口 |
| `cmd/levelconv` | 转换器命令行 |
| `cmd/fullmusic` | 从官方 master 重新生成全长曲列表 `levelconv/fullmusic_gen.go` |
| `cmd/devserver` | Sonolus 服务：加载引擎与资源包，挂载四个源，通过 `-center` 读取中心上传的关卡 |

```sh
go test ./...   # 转换器测试（levelconv/testdata/bms 的官方谱面不随仓库发布，缺少时 BMS 测试跳过）
```

## 运行 `devserver`

```sh
go run ./cmd/devserver -addr :8081 -center http://127.0.0.1:8080
```

主要参数（均可使用 `NOTGARUPA_` 前缀环境变量）：

- `-addr`：监听地址（默认 `:8080`）。
- `-center`：中心 `notgarupa-server` 地址（`NOTGARUPA_CENTER`）；为空时根服不列出上传关卡。
- `-active` / `-active-interval` / `-status-file`：监听 `active.json` 热加载引擎与资源包并记录加载状态。
- `-official-cache` / `-official-cache-ttl` / `-test-cache-ttl`：Bestdori 与 Ayachan 缓存目录及过期时间。
- `-sonolus-version`：`Sonolus-Version` 响应头（默认 `1.1.4`）。
- `-listen-fd` / `-ready-fd`：供 `notgarupa-server` 的 `launcher` 托管监听套接字与报告就绪。

内部端点：

- `GET /healthz`：存活检查，返回 `ok`。
- `GET /internal/status`：返回当前实际已加载生效的 `notgarupa.SonolusStatus`（`serverVersion`、`sonolusVersion`、`engineVersion`、`packs`）。

## 谱面转换

```sh
go run ./cmd/levelconv -format garupa   -o level.json chart.json
go run ./cmd/levelconv -format bestdori -stats    -o level.json.gz bestdori.json
```

Garupa 谱面中 `"long": true` 的两节点 Slide 才是原作 Long；带 `{"type":"Header","data":"#HABAHIRO"}` 的谱面是 HABAHIRO（宽音符）谱面，可带 `{"type":"System","beat":…,"data":"#LANE_CHANGE"}` 换道。

### 全长曲

- 官方谱面给出乐曲 ID：`levelconv -music-id 243`，或关卡 `meta.json` 的 `"musicId": 243`。
- 自制谱面：`levelconv -full-length`，或 `meta.json` 的 `"fullLength": true`。

官方新增全长曲时重新生成列表：

```sh
go run ./cmd/fullmusic -version 10.2.0.140 selection-master.json
```

## Release 与发版顺序

本仓 Release 归档前缀为 `notgarupa-sonolus`（`notgarupa-sonolus_<ver>_<goos>_<arch>.tar.gz` / `.zip`），内含 `devserver`、`levelconv` 与 `README.md`，不再构建 Docker 镜像。拆分验收时应先推送 `feat/split-sonolus` 分支供中心仓按 commit 引用完成 Docker 验收，通过后再合入 `main` 并打 `v0.5.0`。
