# 配置与部署

HTTP 服务使用[根目录配置示例](../config.toml.example)，本地批处理另有[配置示例](../cmd/local/config.toml.example)。相对文件路径以进程工作目录为基准。

## 服务配置

| 配置项 | 用途 |
| --- | --- |
| `[server].port` | HTTP 端口，默认 `8080`。`-listen host:port` 可覆盖完整监听地址 |
| `[server].secure_cookie` | 默认 `false`。通过 HTTPS 反向代理提供服务时设为 `true` |
| `[database].path` | SQLite 文件，默认 `vrec.db`。运行用户需要对父目录具有写权限 |
| `[database].result_compression_threshold_bytes` | 结果正文的 gzip 压缩阈值，见下文 |
| `[s3]` | 存储端点、区域、凭据、bucket 和读取签名有效期。bucket 默认 `vrec`，读取签名默认有效 3 天 |
| `[asr]` | ASR 基础地址（含 `/api/v1`）、密钥和模型。示例显式选择 Qwen 模型，省略模型时程序使用 `fun-asr` |
| `[llm]` | 会议纪要配置。启用后填写 API 基础地址、密钥和模型。留空提示词时使用[内置提示词](../internal/service/meeting_summary_prompt.md) |
| `[logger]` | 日志输出和文件轮转配置，见下文 |

启动前由存储管理员创建 bucket。服务需要对相应对象授予 `s3:GetObject` 和 `s3:PutObject`。HTTP 服务还需要 `s3:DeleteObject`，用于清理建单失败后未被订单引用的音频对象，以及 S3 直传确认失败或并发重试产生的副本。bucket 的 CORS 和生命周期由存储管理员配置。

ASR 密钥需与端点地域匹配。切换端点前先等已有任务在原端点完成。服务提交和查询 ASR 任务使用同一套配置。

`[asr].callback_url` 可选，仅用于 HTTP 服务向 ASR 服务提交任务时传递的回调地址。订单请求中的 `callback_url` 由 VREC 在转写成功后调用。

## Docker Compose（Debian 13）

从仓库根目录构建 Compose 使用的 `vrec:debian13` 镜像。镜像包含 Web 服务、本地批处理和账号管理工具。若本地已有该镜像，可直接启动。

```sh
docker build -t vrec:debian13 .
docker compose up -d
docker compose logs -f vrec
```

默认访问 `http://127.0.0.1:18081/`。Compose 使用 Linux 宿主机网络，支持通过 `VREC_BIND` 和 `VREC_PORT` 指定监听地址及端口。配置默认从 `./config.toml` 只读挂载，可通过 `VREC_CONFIG` 指定。SQLite 默认写入 `vrec-data` 数据卷，可通过 `VREC_DATA_VOLUME` 指定卷名。容器以 UID/GID 10001 运行，配置文件需对该用户可读。

```sh
docker compose exec vrec vrec-accounts -config /config/config.toml create alice
docker compose exec vrec vrec-accounts -config /config/config.toml reset-password alice
```

相对数据库和日志路径在容器内以 `/data` 为基准。若自定义数据库路径，将文件放在挂载的数据卷内，并确保 UID/GID 10001 对父目录可写。账号命令需要与服务使用同一份配置和数据库。

## S3 直传

在生产配置的 `[s3]` 中设置 `upload_endpoint`，使用浏览器可直连的 S3 API HTTPS 端点，并指向与 `endpoint` 相同的 bucket。端点需支持路径风格请求（`/{bucket}/{key}`）。Cloudflare R2 可使用控制台提供的 `https://<ACCOUNT_ID>.r2.cloudflarestorage.com`。留空时网页通过 `/orders/stream` 上传。

在 bucket 的现有 CORS 配置中合并以下规则，将站点域名换成实际部署的 HTTPS 源。

```json
[
  {
    "AllowedOrigins": ["https://recordings.example.com"],
    "AllowedMethods": ["PUT"],
    "AllowedHeaders": ["Content-Type"],
    "MaxAgeSeconds": 3600
  }
]
```

可为 `direct-uploads/` 配置两天后过期的生命周期规则来清理临时和未提交的文件。浏览器的单次 PUT 签名有效期为一小时。上传成功后，服务端会从正式对象下载音频到临时磁盘，再进行校验。单次确认的处理超时为 90 秒。

通过反向代理接收 `/orders/stream` 上传时，代理的请求体上限和超时需要覆盖实际录音大小和上传耗时。服务端在 multipart 解析和音频探测时会使用临时磁盘。

## 结果存储与升级

HTTP 服务将原始音频上传到 S3，转写 JSON、SRT 字幕和 纯文本会议纪要写入 SQLite。正文超过 `[database].result_compression_threshold_bytes` 时使用 gzip 压缩，默认阈值为 256 KiB（262144 字节）。设为 `0` 使用默认值，设为 `-1` 禁用新写入的压缩。服务读取时自动识别 gzip，已有原文和压缩记录均可读取。

启动时会移除旧的 `result_s3_key`、`subtitle_s3_key` 和 `summary_s3_key` 列。升级前应完成仅存于 S3 的历史正文迁移，并备份 SQLite。S3 引用用于原始音频，转写、字幕和纪要从 SQLite 读取。

HTTP 服务首次启动时自动初始化 SQLite，并补齐支持的旧表字段。升级前备份 SQLite 文件和需要保留的 S3 对象。已有 PostgreSQL 数据需单独迁移。软删除仅隐藏工作台中的记录，备份和数据保留仍需考虑这些记录及其关联对象。

## 日志

服务、批处理和账号工具使用 Zap。通过 `[logger].level` 设置级别，`format` 可选 `json` 或 `console`。设置 `path` 后，Lumberjack 按配置级别写入并轮转文件，stderr 只输出 `warn` 及以上日志，也遵守配置级别。留空 `path` 时，日志按配置级别输出到 stderr。文件轮转由 `max_size`（MB）、`max_backups`、`max_age`（天）和 `compress` 控制保留策略。并行运行的进程各用自己的日志文件路径。
