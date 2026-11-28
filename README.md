# VREC - 语音识别服务

VREC 提供录音转写、SRT 字幕和会议纪要，支持 Web 工作台、HTTP API 与本地批处理。HTTP 服务使用 Gin 和 SQLite，将原始录音存储到 S3，通过 FFmpeg 读取音频元数据，并调用配置的 ASR 服务转写。

## 快速开始

构建需要 Go 1.25.12 或更新版本、CGO、C 编译器、pkg-config 和 FFmpeg 5.1 或更新版本的开发库。在 Debian 或 Ubuntu 上，可通过以下命令安装系统依赖。

```sh
sudo apt install build-essential pkg-config libavformat-dev libavcodec-dev libavutil-dev
```

音频探测直接链接 FFmpeg 动态库，无需安装 `ffmpeg` 或 `ffprobe` 命令。

首次配置时复制示例文件。已有 `config.toml` 时跳过复制，直接检查现有配置。

```sh
cp -n config.toml.example config.toml
```

填写 S3 和 ASR 配置，并预先创建 S3 bucket。需要会议纪要时，填写并启用 `[llm]`，然后创建账号并启动服务。

```sh
go run ./cmd/accounts -config config.toml create alice
go run ./cmd -path config.toml -listen 127.0.0.1:8080
```

打开 `http://127.0.0.1:8080/`，用刚创建的账号登录并上传录音。也可请求 `GET /health` 确认服务已启动。

## 文档

| 文档 | 内容 |
| --- | --- |
| [Web 工作台与本地批处理](docs/usage.md) | 账号管理、录音操作、批处理参数和输出 |
| [配置与部署](docs/deployment.md) | 配置项、Docker Compose、S3 直传、数据存储和日志 |
| [HTTP API](docs/api.md) | 会话、建单、分页、转写结果、字幕、纪要和错误码 |
| [开发与转写流程](docs/development.md) | 开发启动、测试、代码入口和后台任务恢复 |
