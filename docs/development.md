# 开发与转写流程

## 本地开发

构建依赖见[快速开始](../README.md#快速开始)。在仓库根目录运行 `npm start` 或 `./scripts/restart.sh`。脚本编译并重启 Go 服务，在用户级 systemd 可用时交由它托管。Web 静态资源嵌入 Go 二进制，修改资源后通过同一脚本重新构建。

工作台的实现与浏览器验收要求见 [Web 前端规范](web-frontend.md)。

| 环境变量 | 默认值 |
| --- | --- |
| `VREC_CONFIG` | `config.toml` |
| `VREC_BIND` | `127.0.0.1` |
| `VREC_PORT` | `18081` |

启动输出见 `bin/vrec-dev.log`，应用日志位置由 `[logger].path` 决定。与 Docker 实例并行运行时，使用独立的数据库和日志路径，并为本地实例指定空闲端口，例如 `VREC_PORT=18082 npm start`。

## 检查与测试

本地安装与 CI 一致的 [golangci-lint v2.15.0](https://github.com/golangci/golangci-lint/releases/tag/v2.15.0)。`.golangci.yml` 配置静态检查，覆盖普通 Go 源码和测试源码。

在标准规则之外，检查 HTTP 响应体和 SQL 查询资源的关闭、行迭代错误、错误分支、时长运算、Gin 用法、Testify 断言和 `nolint` 指令。

```sh
golangci-lint run ./...
go test -race ./...
python3 scripts/check-doc-links.py
docker compose config --quiet
```

GitHub Actions 在推送和拉取请求时运行这些检查，并校验 Go 格式、配置示例和新提交中的明文凭据。密钥扫描输出会脱敏，常规测试使用本地数据。

外部服务集成测试通过 `integration` 构建标签启用。运行前查看 [ASR 提交](../internal/service/asr_integration_test.go)、[ASR 查询](../internal/service/asr_query_integration_test.go)、[S3](../internal/service/s3_integration_test.go) 和 [LLM](../internal/service/subtitle_meeting_integration_test.go) 测试所需的参数和输入。使用测试专用的凭据和 bucket，相关测试会调用外部服务。

## 代码入口

| 目录 | 职责 |
| --- | --- |
| `cmd`、`cmd/local`、`cmd/accounts` | HTTP 服务、本地批处理和账号管理 |
| `internal/handler`、`internal/web` | HTTP 业务接口、会话与订单访问控制、嵌入式 Web 工作台 |
| `internal/service` | 音频探测、存储、ASR、字幕、LLM 和后台任务 |
| `internal/repository`、`internal/account` | SQLite 数据访问、账号与会话持久化 |
| `pkg` | 业务错误、HTTP 响应和日志 |

本地批处理的 `main.go` 负责参数与依赖组装，`inputs.go` 负责输入发现，`transcribe.go` 负责执行转写和生成输出，`view.go` 提供本地工作台，`controller.go` 管理显式启动、排队和取消。批处理状态由 `internal/repository/local_batch.go` 写入 SQLite。

## 转写流程

HTTP 服务启动 ASR worker，它在运行期间提交新订单、查询进行中的任务并保存转写结果。部署时，同一数据库只运行一个 HTTP 服务实例，避免多个 worker 同时提交同一订单。

上传并保存到 S3 后立即返回订单号，订单初始状态为 `pending`。后台提交 Qwen 后转为 `processing`，识别结束进入 `success` 或 `failed`，用户也可取消未完成任务。服务启动时会恢复已上传的排队订单，并按已保存的任务 ID 继续查询进行中的订单。结果与成功状态在同一个数据库事务中写入。若服务在 Qwen 接受请求、任务 ID 尚未写入 SQLite 的瞬间中断，恢复时可能重新提交。

字幕和会议纪要由各自的后台任务处理。任务状态保存在 SQLite，关闭浏览器后仍会执行。服务异常退出后，未完成的任务可在租约过期后重新执行。API 的状态与轮询方式见[接口文档](api.md#字幕与会议纪要)。
