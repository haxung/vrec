# ASR 文件转写

项目通过 `[asr]` 配置异步转写。北京端点的示例配置如下。

```toml
[asr]
api_url = "https://cn-beijing.maas.qianwenaiapi.com/api/v1"
api_key = ""
model = "qwen-audio-3.1-asr-flash-filetrans"
```

密钥需与端点地域匹配。

| 操作 | 相对于 `api_url` 的路径 |
| --- | --- |
| 提交 | `POST /services/audio/asr/transcription` |
| 查询 | `GET /tasks/{task_id}` |
| 取消排队任务 | `POST /tasks/{task_id}/cancel` |

所有请求使用 `Authorization: Bearer <api_key>`。提交时加上 `Content-Type: application/json` 和 `X-DashScope-Async: enable`。项目每次提交一条音频 URL；Qwen 默认识别第一条音轨。

```json
{
  "model": "qwen-audio-3.1-asr-flash-filetrans",
  "input": { "file_urls": ["https://example.com/audio.m4a"] },
  "parameters": { "channel_id": [0] }
}
```

提交成功后保存 `output.task_id`，轮询 `output.task_status`。任务成功且子任务有结果时，从 `output.results[0].transcription_url` 下载转写 JSON。结果中的句子时间戳以毫秒计，`speaker_id` 取决于是否启用说话人分离。

请求示例见 [test_asr.http](../test_asr.http)。参数及兼容性见官方文档。

- [Qwen 文件转写](https://www.alibabacloud.com/help/en/model-studio/qwen-audio-asr-filetrans-http-api)
- [异步任务管理](https://www.alibabacloud.com/help/en/model-studio/manage-asynchronous-tasks)
- [旧版 FunASR 文件转写](https://help.aliyun.com/zh/model-studio/fun-asr-recorded-speech-recognition-restful-api)
