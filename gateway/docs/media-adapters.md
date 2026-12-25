# 媒体与流式适配

版本 0.3 开发验证采用本地模拟厂商及 PostgreSQL。以下接口配置已按官方协议实现，生产模型、地域、账号开通范围、价格和特定参数仍须使用真实凭证联调。

| 协议编码 | 模型类型 | 创建路径 | 查询模式 |
| --- | --- | --- | --- |
| volc-image | 火山 Seedream | /api/v3/images/generations | 同步 URL 结果 |
| volc-video | 火山 Seedance | /api/v3/contents/generations/tasks | GET 原任务 ID |
| ali-image | 阿里 Wan2.5 或更早的异步图像协议 | /api/v1/services/aigc/text2image/image-synthesis | /api/v1/tasks/{task_id} |
| ali-video | 阿里 Wan2.7 文生视频协议 | /api/v1/services/aigc/video-generation/video-synthesis | /api/v1/tasks/{task_id} |
| openai-image | OpenAI 兼容 URL 生图 | /v1/images/generations | 同步 URL 结果 |
| volc-speech | 豆包语音 V3 | /api/v3/tts/unidirectional | 完整 HTTP Chunked 音频文件 |
| ali-speech | 阿里 Qwen-TTS | /api/v1/services/aigc/multimodal-generation/generation | 音频 URL 或 Base64 |
| openai-speech | OpenAI 兼容 TTS | /v1/audio/speech | 音频文件 |
| openai-transcriptions | OpenAI 兼容 STT | /v1/audio/transcriptions | WAV 转写 |

火山的图像、视频共用方舟连接，语音使用独立 Resource ID 和音色映射。参见 [火山生图](https://docs.volcengine.com/docs/ark/image-generation-api)、[创建视频](https://docs.volcengine.com/docs/ark/create-video-generation-task-api)、[查询视频](https://docs.volcengine.com/docs/ark/get-video-generation-task-api)、[豆包语音](https://docs.volcengine.com/docs/doubao-voice/http-chunked-sse-unidirectional-streaming-v3)。

阿里模型和 Key 必须匹配服务地域，模型版本决定使用的接口协议。参见 [Wan 异步生图](https://docs.modelstudio.console.alibabacloud.com/en/model-studio/text-to-image-v2-api-reference)、[Wan2.7 文生视频](https://www.alibabacloud.com/help/en/model-studio/text-to-video-api-reference/)、[Qwen-TTS](https://docs.modelstudio.console.alibabacloud.com/en/model-studio/qwen-tts-api)、[异步任务管理](https://www.alibabacloud.com/help/en/model-studio/manage-asynchronous-tasks)。

## 统一与原生

统一路由由应用功能配置选择上游。统一图片、视频、TTS 和 STT 返回网关任务号，再通过 /v1/tasks/{id} 查询状态及素材引用。已登记模型必须满足请求规格，配置大小、分辨率、时长、比例、参考图及音频控制能力。

图片、视频和远端音频素材以鉴权后的短期引用返回，/v1/assets/{id} 先验证应用及用户归属，再跳转到厂商 HTTPS 资源。业务系统可将受控素材 URL 注册为参考图片，需要平台提前授权素材域名。大文件无需经过 Go 内存。网关不推理或转码。输出格式设为 auto 时沿用厂商格式。明确格式只在已登记适配能力允许时匹配。

原生模式需平台授予供应商、应用 Key 开启原生代理、业务功能获准使用公开别名。提交地址为 /native/{supplier}/{provider_path}，X-Model-Alias 指定路由与授权别名，模型仍为厂商真实 ID。原始媒体 JSON 参数传给登记的路径，认证由服务注入，厂商响应保留。视频和异步图片的原任务号也绑定到应用、用户和原连接。原生查询只接受已登记的任务，返回厂商状态响应。查询缓存由后台刷新，不重复生成。同步语音的中间字节沿原生协议转发，统一语音则生成文件。

## 任务一致性

- 提交前预留上游预算，媒体提交执行位全局默认 1。厂商确认受理后保存任务号、查询地址、凭证引用快照和上游费率快照。
- 重启恢复已确认受理的任务，取消、失败和超时均需核对。提交时进程崩溃或网络超时未取得厂商任务号，进入待核对，避免重复生成。
- 阿里取消提交给已受理任务的取消接口。火山先检查排队状态才调用取消路径，因厂商同一 DELETE 支持删除已结束任务记录，遇到竞态或未知状态保持待核对。
- 执行状态和用量独立。生成失败或取消仍可能产生上游成本。成功但用量未知时可以查询结果，平台另行核对。
- 输入输出字节、素材访问及可选正文受限。已过期的素材链接不得继续访问，过期清理不删除调用和用量记录。

## SSE

四种文本协议均通过 /v1/chat/completions 的 stream=true 统一输出增量文本与公开别名。按 OpenAI Chat Completions、Responses、Anthropic Messages、Gemini generateContent 各自的事件提取内容和计量。只在完整流结束并保存用量后发出 [DONE]，有确切用量时先输出 usage。流中断缺少确认用量时保留待核对，禁止跨上游重投。

客户端函数工具和协议专用参数请参照[业务接口](integration.md)。图文输入需逐模型验证，托管工具、实时双向 WebSocket 和部分专有事件尚未覆盖。厂商实际计费数据需要对账，后台成本是基于配置费率的估算值。
