# 09 — SSE 流式响应透传

让 server 的 streaming 行为正确,避免缓冲、死锁、半字符截断。

---

## 核心策略:全流式

**不论上游响应是流式还是非流式,server 都用流式方式接收和发送**。
这样实现最简单——一个代码路径搞定两种情况。

```pseudo
upstream_resp = upstream_client.send(req, stream=True)

response.status = upstream_resp.status_code
copy_response_headers(upstream_resp.headers, response.headers)

FOR EACH chunk IN upstream_resp.iter_raw_bytes(chunk_size=4096):
    response.write(chunk)
    response.flush()              # 关键:每个 chunk 立即 flush 给客户端
response.close()
```

---

## 必须透传的响应头

```
Content-Type            ← 直接 copy 上游的(json / text/event-stream / text/plain 都可能)
Transfer-Encoding       ← 通常上游会发 chunked,直接透
Cache-Control           ← copy
```

**不要 copy 的头**:`Connection`、`Content-Length`(流式时没意义)、上游内部头(`Grazie-*`、`X-Forwarded-*`)。

具体白名单:

```
ALLOWED_RESPONSE_HEADERS = {
    "content-type",
    "cache-control",
    "transfer-encoding",
    "x-request-id",         # 有些 vendor 带,留着便于排错
    "openai-organization",  # OpenAI 透传
    "anthropic-ratelimit-*", # Anthropic 透传(多个)
}
```

不在白名单的 header 不要透回客户端(避免泄露 Grazie 路由元数据)。

---

## 各 vendor 的 SSE 事件示例

server 不需要解析这些,**仅供调试时知道在传什么**。

### Anthropic(`event: name + data: json`)

```
event: message_start
data: {"type":"message_start","message":{"id":"msg_xxx","type":"message",...}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":42}}

event: message_stop
data: {"type":"message_stop"}
```

### OpenAI Chat(只 `data:` 行)

```
data: {"id":"chatcmpl-xxx","object":"chat.completion.chunk","choices":[{"delta":{"role":"assistant","content":"Hello"}}]}

data: {"id":"chatcmpl-xxx","object":"chat.completion.chunk","choices":[{"delta":{"content":" world"}}]}

data: {"id":"chatcmpl-xxx","object":"chat.completion.chunk","choices":[{"finish_reason":"stop"}]}

data: [DONE]
```

### OpenAI Responses(`event: name + data: json`)

```
event: response.created
data: {"type":"response.created","response":{"id":"resp_xxx",...}}

event: response.output_text.delta
data: {"type":"response.output_text.delta","item_id":"...","output_index":0,"delta":"Hello"}

event: response.completed
data: {"type":"response.completed","response":{...}}
```

### xAI Responses

格式同 OpenAI Responses(xAI 用 OpenAI 协议)。

### Google generateContent(JSON 数组流)

`Content-Type: application/json`(注意**不是** SSE),server 看到的内容形如:

```
[
{"candidates":[{"content":{"parts":[{"text":"He"}]},...}]}
,
{"candidates":[{"content":{"parts":[{"text":"llo"}]},...}]}
,
{"candidates":[{"content":{"parts":[{"text":" world"}]},"finishReason":"STOP",...}]}
]
```

每条对象前带 `,`(除第一个),整体一个数组。SDK 端按 newline 分割再 parse。
server 也是 chunked transfer,逐行透传。

---

## 实现要点(语言无关)

### 1. 不要 buffer 整个响应

错误示例(同步等待全部):

```python
# ❌ BAD
upstream_resp = httpx.post(...)
return Response(upstream_resp.content)
```

正确:

```python
# ✅ Python httpx + FastAPI/Starlette
async def forward(...):
    upstream_resp = await client.send(upstream_req, stream=True)
    return StreamingResponse(
        upstream_resp.aiter_raw(),       # async iterator of bytes
        status_code=upstream_resp.status_code,
        media_type=upstream_resp.headers.get("content-type"),
        background=BackgroundTask(upstream_resp.aclose),
    )
```

### 2. 不要按行 split,按字节 chunk

```python
# ❌ 按行可能丢/拼字符
async for line in upstream_resp.aiter_lines():
    yield line + "\n"

# ✅ 按字节 chunk
async for chunk in upstream_resp.aiter_raw(chunk_size=4096):
    yield chunk
```

理由:UTF-8 多字节字符可能被 split 成两半,按行也可能被服务端中途断开。
按字节 chunk 透传永远正确。

### 3. 客户端断开时取消上游

如果客户端先关闭连接,server 应该立刻关闭上游连接,避免 quota 浪费。

```python
# httpx async with 自动处理
try:
    async with client.stream("POST", url, ...) as upstream:
        async for chunk in upstream.aiter_raw():
            yield chunk
except (ConnectionResetError, asyncio.CancelledError):
    # 客户端断了,context manager 会关上游
    raise
```

### 4. Timeout 设置

```
连接 timeout:    10s
首字节 timeout:  60s  (LLM 启动可能慢)
chunk 间 timeout: 60s  (推理停顿)
总 timeout:      300s+ (长上下文 + reasoning 慢)
```

---

## 非流式响应(走同一代码路径)

非流式时上游响应一次性发完,server 一样按 chunk 接收,只是循环很快结束。
**不需要分支处理**。

```python
# 一份代码同时处理流式 / 非流式
async def forward(req):
    async with client.stream(...) as upstream:
        # 状态码、Content-Type 都是上游决定
        async for chunk in upstream.aiter_raw():
            yield chunk
```

---

## 为什么不在 server 解析 SSE

诱惑很大("我可以记录 token 用量、注入指标"),但**不要**:

1. **协议演化快**:Anthropic 加新事件类型(`thinking_delta` 等)时,server 没准备就会丢事件
2. **协议各异**:5 个 vendor 5 种格式,解析层是噩梦
3. **性能损失**:每个 chunk 都 utf8 decode + json parse 显著增加延迟
4. **正确性风险**:flush 时机错了客户端就僵
5. **vendor SDK 已经做了**:OpenAI / Anthropic SDK 自己解析得很好

如果**确实**需要观测(比如计算 token 量),用 `Content-Length` 估算 + 上游响应里的 `usage`(非流式)即可,
不要在流式路径里 inline parse。

---

## 测试 checklist

- [ ] curl `--no-buffer` 调流式 endpoint,看到逐字输出而不是一次性出全部
- [ ] 客户端中途 Ctrl+C,server 日志显示上游连接被关闭
- [ ] 5 分钟长生成,不被 timeout 中断
- [ ] 同时 100 个并发流式请求,server 内存平稳(说明没在 buffer)
- [ ] Anthropic `event: ` 和 `data: ` 行原样输出,行间空行保留
- [ ] OpenAI `data: [DONE]` 准时到达
- [ ] Google JSON 数组流的 `,` 和换行结构完整

---

## 接下来

- [10-error-handling.md](10-error-handling.md)
- [11-configuration.md](11-configuration.md)
