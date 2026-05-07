# 06 — Endpoint: `/v1beta/models/{model}:generateContent` (Google Gemini)

实现 Google Generative AI 协议的透传。

---

## 暴露给客户端的接口

```
POST /v1beta/models/{model}:generateContent
POST /v1beta/models/{model}:streamGenerateContent
```

**协议:Google Generative AI v1beta(generative language API)原样**。
请求/响应格式 = `https://ai.google.dev/api/generate-content` 文档完全一致。

---

## 客户端用法(Google Generative AI SDK)

```python
import google.generativeai as genai

genai.configure(
    api_key="<grazie-jwt>",
    transport="rest",
    client_options={"api_endpoint": "http://your-air-proxy:8080"},
)
model = genai.GenerativeModel("gemini-3.1-pro-preview")
resp = model.generate_content("hi")
```

curl:

```bash
curl "http://your-air-proxy:8080/v1beta/models/gemini-2.5-flash:generateContent" \
  -H "Authorization: Bearer <grazie-jwt>" \
  -H "Content-Type: application/json" \
  -d '{
    "contents": [{"role":"user","parts":[{"text":"hi"}]}]
  }'
```

> Google SDK 默认把 key 放在 `?key=...` query 参数或 `x-goog-api-key` header。
> 这两种 server 也应该接受(详见下方 §"鉴权 header 兼容")。

---

## 上游路径映射

上游用的是 Vertex AI 风格路径,带 project / region 占位:

```
<upstream_host>/user/v5/llm/google/v1/vertex/v1/projects/{p}/locations/{r}/publishers/google/models/{model}:generateContent
```

`{p}` 和 `{r}` 上游会忽略实际值,server 直接用固定占位:

```
{p} = "placeholder"
{r} = "placeholder"
```

| 本地 | 上游 |
|---|---|
| `POST /v1beta/models/{m}:generateContent` | `POST <host>/user/v5/llm/google/v1/vertex/v1/projects/placeholder/locations/placeholder/publishers/google/models/{m}:generateContent` |
| `POST /v1beta/models/{m}:streamGenerateContent` | `POST <host>/user/v5/llm/google/v1/vertex/v1/projects/placeholder/locations/placeholder/publishers/google/models/{m}:streamGenerateContent` |

---

## GOOGLE_ALLOWLIST

```
gemini-2.0-flash-001
gemini-2.0-flash-lite-001
gemini-2.5-pro
gemini-2.5-flash
gemini-2.5-flash-lite
gemini-3-flash-preview
gemini-3.1-pro-preview
gemini-3.1-flash-lite-preview
gemini-flash-early-exp
```

`{model}` 取自 URL 路径(不在请求体里),server 校验它在 allowlist。

---

## 处理流程

```
1. 收 POST /v1beta/models/{model}:generateContent (或 :streamGenerateContent)
2. 路径里 parse 出 {model}(URL 解码)
3. 校验 model in GOOGLE_ALLOWLIST,不在 → 400 Google 风格 error
4. 取 client_token (03-jwt-and-cache §2)
5. resolve_latest_jwt(client_token)
6. 构造上游 URL:
     <upstream>/user/v5/llm/google/v1/vertex/v1/projects/placeholder/locations/placeholder/publishers/google/models/{model}:generateContent
7. 转发字节级 body,headers 加 Grazie-Authenticate-JWT 等
8. 流式 / 非流式 = 路径上 :streamGenerateContent vs :generateContent 区分
   (注意:Google 不靠 body.stream, 靠 URL action)
```

---

## 鉴权 header 兼容

Google SDK 的 key 来源(server 应该都支持):

| 来源 | 提取方式 |
|---|---|
| `Authorization: Bearer <jwt>` | 标准 Bearer |
| `x-goog-api-key: <jwt>` | Google 习惯 header |
| `?key=<jwt>` (URL query) | Google 老式 key 参数 |
| `x-api-key: <jwt>` | 兼容 |

server 按这个优先级取第一个非空。03 §2 描述的逻辑一样,只是多支持 `x-goog-api-key` 和 `?key=`。

---

## Google 协议要点

请求体(generateContent):

```json
{
  "contents": [
    {"role": "user", "parts": [{"text": "..."}, {"inline_data": {"mime_type": "...", "data": "<base64>"}}]}
  ],
  "system_instruction": {"role": "system", "parts": [{"text": "..."}]},
  "generation_config": {
    "temperature": 0.7,
    "top_p": 0.95,
    "max_output_tokens": 1024,
    "response_mime_type": "application/json",
    "response_schema": {...}
  },
  "safety_settings": [...],
  "tools": [...],
  "tool_config": {...}
}
```

响应体:

```json
{
  "candidates": [
    {"content": {"role":"model","parts":[{"text":"..."}]},
     "finish_reason": "STOP",
     "safety_ratings": [...]
    }
  ],
  "usage_metadata": {"prompt_token_count": N, "candidates_token_count": N, ...},
  "model_version": "..."
}
```

server 不解析,只透传。

---

## 流式响应格式

`:streamGenerateContent` 返回的不是标准 SSE,而是**JSON 数组流**:

```
[
{"candidates":[{...}]},
,{"candidates":[{...}]},
,{"candidates":[{...}]}
]
```

每行一个 JSON 对象,前面带 `,`,整体是一个数组。
server 同样只是 chunk 透传,**不需要解析**。

> Google SDK 期待 `Transfer-Encoding: chunked` 或类似的流式响应,Content-Type 通常是
> `application/json` 而不是 `text/event-stream`。**透传上游给的 Content-Type**,不要硬改成 SSE。

---

## 错误响应(Google 风格)

server 自己产生的错误:

```json
{
  "error": {
    "code": 400,
    "message": "...",
    "status": "INVALID_ARGUMENT"
  }
}
```

`status` 取值:
- 400 → `INVALID_ARGUMENT`
- 401 → `UNAUTHENTICATED`
- 403 → `PERMISSION_DENIED`
- 404 → `NOT_FOUND`
- 429 → `RESOURCE_EXHAUSTED`
- 500 → `INTERNAL`
- 503 → `UNAVAILABLE`

详见 [10-error-handling.md](10-error-handling.md)。

---

## 测试 checklist

- [ ] `gemini-2.5-flash:generateContent` 非流式
- [ ] `gemini-2.5-pro:streamGenerateContent` 流式
- [ ] 未知 model `gemini-foo`,400 + Google 风格 error
- [ ] OpenAI 模型 `gpt-4` 名作为 path 段,400(不在 GOOGLE_ALLOWLIST)
- [ ] 用 `?key=<jwt>` 鉴权,200
- [ ] 用 `x-goog-api-key` 鉴权,200
- [ ] vision input(parts 含 inline_data 图片)
- [ ] tool calling(function_call)

---

## 接下来

- [07-endpoint-xai.md](07-endpoint-xai.md)
- [09-streaming.md](09-streaming.md)
