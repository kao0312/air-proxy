# 07 — Endpoint: `/xai/v1/responses` (xAI Grok)

实现 xAI Responses 协议的透传。

---

## 暴露给客户端的接口

```
POST /xai/v1/responses
```

> 路径多一层 `/xai` 前缀,因为 OpenAI 也用 `/v1/responses`,两边模型不一样,必须区分。

**协议:xAI Responses(OpenAI Responses 兼容)原样**。
xAI 的接口跟 OpenAI Responses 几乎一样,SDK 也用 OpenAI client 调。

---

## 客户端用法(用 OpenAI SDK 调 xAI)

```python
from openai import OpenAI

client = OpenAI(
    base_url="http://your-air-proxy:8080/xai/v1",
    api_key="<grazie-jwt>",
)
resp = client.responses.create(
    model="grok-4.3",
    input="hi",
)
```

curl:

```bash
curl http://your-air-proxy:8080/xai/v1/responses \
  -H "Authorization: Bearer <grazie-jwt>" \
  -H "Content-Type: application/json" \
  -d '{"model":"grok-4-fast-reasoning","input":"hi"}'
```

---

## 上游路径映射

| 本地 | 上游 |
|---|---|
| `POST /xai/v1/responses` | `POST <upstream_host>/user/v5/llm/xai/v1/responses` |

---

## XAI_ALLOWLIST

```
grok-4-0709
grok-4-fast-reasoning
grok-code-fast-1-0825
grok-4-1-fast-reasoning
grok-4-1-fast-non-reasoning
grok-4.3
```

---

## 处理流程

跟 [05-endpoint-openai.md](05-endpoint-openai.md) 完全一样,只是 allowlist 不同、上游路径不同。

```
1. POST /xai/v1/responses
2. extract token
3. parse body, read body["model"]
4. validate model in XAI_ALLOWLIST
5. resolve_latest_jwt
6. forward to <upstream>/user/v5/llm/xai/v1/responses
7. stream / non-stream same as OpenAI Responses
```

---

## 错误响应

xAI 的错误格式与 OpenAI 一致:

```json
{"error": {"message":"...","type":"invalid_request_error","code":"...","param":"..."}}
```

server 内部产生的错误也用这个 schema。

---

## 测试 checklist

- [ ] `grok-4-fast-reasoning` 非流式
- [ ] `grok-4.3` 流式
- [ ] OpenAI 模型在 xAI endpoint,400(model_not_allowed)
- [ ] xAI 模型在 OpenAI endpoint,400

---

## 接下来

- [08-endpoint-models.md](08-endpoint-models.md)
- [09-streaming.md](09-streaming.md)
