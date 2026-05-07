# 08 — Endpoint: `/v1/models` + 模型注册表

`GET /v1/models` 返回**硬编码**的模型清单(OpenAI 风格 schema)。

---

## 暴露给客户端的接口

```
GET /v1/models
```

不带请求体。鉴权可选(为了简单起见,**不强制带 token**——这只是个静态清单)。

---

## 响应格式(OpenAI 兼容)

```json
{
  "object": "list",
  "data": [
    {
      "id": "claude-opus-4-7",
      "object": "model",
      "created": 1735689600,
      "owned_by": "anthropic",
      "vendor": "anthropic",
      "endpoint": "/v1/messages"
    },
    {
      "id": "gpt-5.5",
      "object": "model",
      "created": 1735689600,
      "owned_by": "openai",
      "vendor": "openai",
      "endpoint": "/v1/chat/completions"
    },
    ...
  ]
}
```

`id` 是模型字符串(就是用户在请求体 `"model": "..."` 里写的那个),
`owned_by` 是 OpenAI schema 的标准字段,
`vendor` / `endpoint` 是我们扩展字段(方便客户端判断哪个 endpoint 调它)。

OpenAI SDK 的 `client.models.list()` 只看 `id` 和 `object`,扩展字段不会爆炸。

---

## 完整模型注册表(server 硬编码)

下面是**全部**的模型 + 对应 endpoint 的权威映射。
建议放在一个共享的 `models_registry.{py,go,...}`,各 endpoint 文件 `import` 同一个 list。

### Anthropic(8 个,endpoint = `/v1/messages`)

```
claude-sonnet-4-20250514       owned_by=anthropic
claude-opus-4-1-20250805       owned_by=anthropic
claude-sonnet-4-5-20250929     owned_by=anthropic
claude-haiku-4-5-20251001      owned_by=anthropic
claude-opus-4-5-20251101       owned_by=anthropic
claude-sonnet-4-6              owned_by=anthropic
claude-opus-4-6                owned_by=anthropic
claude-opus-4-7                owned_by=anthropic
```

### OpenAI Chat Completions(46 个,endpoint = `/v1/chat/completions`)

```
gpt-3.5-turbo
gpt-4
gpt-4-turbo
gpt-4o
gpt-4o-mini
gpt-4.1
gpt-4.1-mini
gpt-4.1-nano
o1
o3-mini
o3
o4-mini
gpt-5
gpt-5-mini
gpt-5-nano
gpt-5.1
gpt-5.2
gpt-5.2-pro
gpt-5.4
gpt-5.4-pro
gpt-5.4-mini
gpt-5.4-nano
gpt-5.5
gpt-5.5-pro

gpt-3.5-turbo-0125
gpt-4-0613
gpt-4-turbo-2024-04-09
gpt-4o-2024-11-20
gpt-4o-mini-2024-07-18
o1-2024-12-17
o3-mini-2025-01-31
o3-2025-04-16
o4-mini-2025-04-16
gpt-4.1-2025-04-14
gpt-4.1-mini-2025-04-14
gpt-4.1-nano-2025-04-14
gpt-5-2025-08-07
gpt-5-mini-2025-08-07
gpt-5-nano-2025-08-07
gpt-5.1-2025-11-13
gpt-5.2-2025-12-11
gpt-5.4-2026-03-05
gpt-5.4-mini-2026-03-17
gpt-5.4-nano-2026-03-17
gpt-5.5-2026-04-23
```

### OpenAI Responses(53 个,endpoint = `/v1/responses`)

= chat 的全部 + codex 系列:

```
# (上面 chat 的 46 个全部包括)

gpt-5-codex
gpt-5.1-codex
gpt-5.1-codex-mini
gpt-5.1-codex-max
gpt-5.2-codex
gpt-5.3-codex
gpt-5.3-codex-spark-preview
```

> 同一个 model id 同时出现在两个 endpoint 是允许的(像 `gpt-4.1`)。
> `/v1/models` 列出每个 model 时,`endpoint` 字段填**主推路径**——
> 老模型(GPT-4 系列)填 `/v1/chat/completions`,GPT-5+ 和 codex 填 `/v1/responses`。
>
> 决策规则(server 硬编码):
> - codex 任意 → `/v1/responses`
> - GPT-5 / GPT-5.x / o1 / o3 / o4 → `/v1/responses`
> - 其它(GPT-3.5/4/4.1) → `/v1/chat/completions`

### Google Gemini(9 个,endpoint = `/v1beta/models/{model}:generateContent`)

```
gemini-2.0-flash-001          owned_by=google
gemini-2.0-flash-lite-001     owned_by=google
gemini-2.5-pro                owned_by=google
gemini-2.5-flash              owned_by=google
gemini-2.5-flash-lite         owned_by=google
gemini-3-flash-preview        owned_by=google
gemini-3.1-pro-preview        owned_by=google
gemini-3.1-flash-lite-preview owned_by=google
gemini-flash-early-exp        owned_by=google
```

### xAI(6 个,endpoint = `/xai/v1/responses`)

```
grok-4-0709                   owned_by=xai
grok-4-fast-reasoning         owned_by=xai
grok-code-fast-1-0825         owned_by=xai
grok-4-1-fast-reasoning       owned_by=xai
grok-4-1-fast-non-reasoning   owned_by=xai
grok-4.3                      owned_by=xai
```

---

## models_registry 数据结构(伪代码)

```pseudo
ENUM Vendor:
    ANTHROPIC,
    OPENAI_CHAT,
    OPENAI_RESPONSES,
    GOOGLE,
    XAI,

STRUCT Model:
    id:        str
    vendor:    Vendor
    endpoint:  str          # 主推 endpoint,用于 /v1/models 显示
    owned_by:  str

CONST MODELS: List[Model] = [
    Model("claude-opus-4-7", ANTHROPIC, "/v1/messages", "anthropic"),
    ...
    Model("gpt-5.5", OPENAI_RESPONSES, "/v1/responses", "openai"),
    Model("gpt-4.1", OPENAI_CHAT, "/v1/chat/completions", "openai"),
    Model("gemini-2.5-pro", GOOGLE, "/v1beta/models/{model}:generateContent", "google"),
    Model("grok-4.3", XAI, "/xai/v1/responses", "xai"),
    ...
]

# Allowlist 计算从 MODELS 派生(server 启动时构建一次,不要重复 hardcode):
ANTHROPIC_ALLOWLIST       = {m.id for m in MODELS if m.vendor == ANTHROPIC}
OPENAI_CHAT_ALLOWLIST     = {m.id for m in MODELS if m.vendor IN [OPENAI_CHAT, OPENAI_RESPONSES]
                                                 and is_chat_compatible(m.id)}
OPENAI_RESPONSES_ALLOWLIST= {m.id for m in MODELS if m.vendor IN [OPENAI_CHAT, OPENAI_RESPONSES]}
GOOGLE_ALLOWLIST          = {m.id for m in MODELS if m.vendor == GOOGLE}
XAI_ALLOWLIST             = {m.id for m in MODELS if m.vendor == XAI}
```

OpenAI 那一组逻辑特殊(同一个 model 可能两个 endpoint 都接受),建议存两个标志:

```pseudo
STRUCT Model:
    id: str
    owned_by: str
    accepts_chat: bool          # 进 /v1/chat/completions 是否接受
    accepts_responses: bool     # 进 /v1/responses 是否接受
    accepts_anthropic_messages: bool
    accepts_google_generate: bool
    accepts_xai_responses: bool
```

每个 model 一行声明,allowlist 直接 derive。

---

## `GET /v1/models` 实现伪代码

```pseudo
HANDLER GET /v1/models:
    items = []
    FOR m IN MODELS:
        items.append({
            "id": m.id,
            "object": "model",
            "created": 1735689600,            # 固定值或编译时间戳都行
            "owned_by": m.owned_by,
            "vendor": m.owned_by,             # alias
            "endpoint": m.primary_endpoint,
        })
    RETURN 200, {"object": "list", "data": items}
```

---

## OpenAI SDK 用法

```python
client = OpenAI(base_url="http://your-air-proxy:8080/v1", api_key="<jwt>")
for m in client.models.list():
    print(m.id, m.owned_by)
# 会列出全部 70+ 个模型
```

---

## 总数核对

| Vendor | 数量 |
|---|---|
| Anthropic | 8 |
| OpenAI(去重后) | 46 + 7 codex = 53 |
| Google | 9 |
| xAI | 6 |
| **合计 unique id** | **76** |

(同一 GPT id 同时进 chat / responses 不重复算)

---

## 模型清单怎么更新

新模型上线时:
1. server 运维向上游发个 `_query_` 探测(参考 02 §3.x 末尾说明),拿到当前完整白名单
2. diff 出新增模型
3. 改 `models_registry.{...}` 加上 `Model("...", ...)`
4. 重新部署

不要做"动态从上游拉清单":
- `GET /user/v5/llm/profiles` 给的是 profile id 不是 model id(profile name 跟 model id 不一致)
- 上游没有标准的 list-models endpoint
- 硬编码可控、可审计、可 cache

---

## 测试 checklist

- [ ] `GET /v1/models` 返回 ≥ 70 个模型
- [ ] 每个 entry 有 `id` / `object="model"` / `owned_by`
- [ ] OpenAI SDK `client.models.list()` 能正常 iterate
- [ ] 不同 vendor 的 endpoint 字段正确
- [ ] 不带 token 也能 GET(选择性)

---

## 接下来

- [09-streaming.md](09-streaming.md)
- [10-error-handling.md](10-error-handling.md)
