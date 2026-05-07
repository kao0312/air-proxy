# 03 — JWT 鉴权 + Token Cache 设计

这是整个 server 唯一有"状态"的地方,本文档把它讲透。

---

## 0. 三句话总结

1. 用户提交一份 Grazie JWT 当 API key,我们叫它 **client token**。
2. server 在内存(或 redis)里维护一个 **token cache**:`SHA256(client_token) → { latest_jwt, exp, ... }`。
3. 用户每次请求带 `client_token`,server 在 cache 里查最新可用的 `latest_jwt`,**用 latest 上调 Grazie**;
   后台 worker 定期把临近过期的 `latest_jwt` 调 `/auth/jwt/refresh` 续期成新的 14 天 JWT。

这样用户可以**永远拿同一份 client_token**(即使早就过期),server 内部一直保持 alive。

---

## 1. JWT 是什么?

是 Grazie 上游签发的 RS512 标准 JWT。结构:`<base64url(header)>.<base64url(payload)>.<base64url(signature)>`。

**典型 payload**(已截短):

```json
{
  "iss": "https://auth.jetbrains.ai",
  "sub": "Grazie Authentication",
  "kid": "default",
  "uid": "45f7c155-bc21-4f4f-b829-5a699cccf362",
  "user_state": "NONE",
  "registration_date": 1778091386234,
  "token_type": "user",
  "license": "SXEHA5221J",
  "license_type": "grazie.individual.lite",
  "customer_code": 26203215,
  "org_type": "PERSONAL",
  "org_id": "81d9f877-...",
  "org_user_id": "a053645f-...",
  "workspace_id": "ccf26d4e-...",
  "global_user_id": "e199d069-...",
  "org_user_context_principal": "<嵌套子 JWT, server 不用关心>",
  "exp": 1779303877
}
```

server **不需要验证签名**(上游会验)。但 server 应该:
- 解 base64 取 `payload.exp`,用于决定何时 refresh
- 保留原始 JWT 字符串(签名部分必须完整),不能重新签

JWT 的 sha256 fingerprint 用作 cache key,避免大字符串到处传。

---

## 2. 客户端怎么传 JWT 给 server

兼容三种风格(任一即可):

| Header | 例子 |
|---|---|
| `Authorization: Bearer <jwt>` | OpenAI / xAI SDK 默认这样 |
| `x-api-key: <jwt>` | Anthropic SDK 默认这样 |
| `Grazie-Authenticate-JWT: <jwt>` | 直接走 Grazie 原生 |

server 按上面**优先级顺序**取第一个非空的。三个都没有 → 401(见 [10-error-handling.md](10-error-handling.md))。

> 不要解析 query string,不要从 body 拿。客户端 SDK 都是 header 形式。

取到的 client token 经过 SHA256 → 用作 cache key。

---

## 3. Token Cache 数据结构

每个 cache 条目:

```
key:    fingerprint = sha256(client_token)
value:  CacheEntry {
          latest_jwt:     string         # 当前可用的 JWT (server 转发时用这个)
          latest_exp:     unix_seconds   # 上面 JWT 的 exp claim
          last_refreshed: unix_seconds   # 上次成功 refresh 的时间
          consecutive_refresh_failures: int  # 连续 refresh 失败次数
          state:          "ALIVE" | "DEAD"   # DEAD 表示 refresh 链已断
          mutex:          一个互斥锁,refresh 时持有
        }
```

cache 实现选择:
- **单进程**:进程内 `dict` + `RWLock`
- **多进程 / 多副本**:Redis(`HSET fingerprint latest_jwt 'eyJ...'` + `HSET fingerprint latest_exp 1779...`)
- **持久化**:可选——重启会丢但下次首次请求会重建

**cache 大小**:每条 entry < 4 KB,1 万用户 ≈ 40 MB,内存就够。
LRU 上限可配置,默认 10000 entries。

---

## 4. 请求 → cache lookup 流程

```
FUNCTION resolve_latest_jwt(client_token):
    fp = sha256(client_token)
    entry = cache.get(fp)

    IF entry IS NONE:
        # 首次见到这个 client_token
        entry = bootstrap_entry(client_token)
        cache.put(fp, entry)
        RETURN entry.latest_jwt

    IF entry.state == "DEAD":
        # refresh 链断了,这个 client_token 已经回不来
        RAISE 401("token_revoked")

    RETURN entry.latest_jwt
```

```
FUNCTION bootstrap_entry(client_token):
    payload = parse_jwt_payload(client_token)
    IF payload.iss != "https://auth.jetbrains.ai":
        RAISE 401("invalid_jwt_issuer")
    IF payload.exp <= now():
        # 已经过期,试着 refresh 一次
        new_jwt = call_upstream_refresh(client_token)
        IF new_jwt IS NONE:
            RAISE 401("expired_and_unrefreshable")
        RETURN CacheEntry(latest_jwt=new_jwt, latest_exp=parse_exp(new_jwt), ...)
    ELSE:
        # 还有效,先用着,后台会接管 refresh
        RETURN CacheEntry(latest_jwt=client_token, latest_exp=payload.exp, ...)
```

> 关键决策:**首次添加时不强制 verify**,直接信。
> 如果 client_token 是假的,第一次转发到 Grazie 就会 401,server 把这个错传回去,
> 同时把 cache 条目标记为 DEAD。这样比每次都先调 verify 更快。

---

## 5. 后台 Refresh Worker

一个长期运行的协程/goroutine,周期 `REFRESH_INTERVAL`(默认 1 小时):

```
LOOP every REFRESH_INTERVAL:
    FOR EACH entry IN cache:
        IF entry.state == "DEAD":
            CONTINUE

        time_to_exp = entry.latest_exp - now()
        IF time_to_exp > REFRESH_THRESHOLD (默认 24h):
            CONTINUE                   # 还早,跳过

        WITH entry.mutex:
            new_jwt = call_upstream_refresh(entry.latest_jwt)
            IF new_jwt IS NONE:
                entry.consecutive_refresh_failures += 1
                IF entry.consecutive_refresh_failures >= MAX_FAILURES (默认 3):
                    entry.state = "DEAD"
                    log("token DEAD: %s", fp[:8])
                CONTINUE

            entry.latest_jwt = new_jwt
            entry.latest_exp = parse_exp(new_jwt)
            entry.last_refreshed = now()
            entry.consecutive_refresh_failures = 0
```

参数推荐:
- `REFRESH_INTERVAL`: 3600s(1 小时)
- `REFRESH_THRESHOLD`: 86400s(24 小时)—— 距离过期不到 24h 就 refresh
- `MAX_FAILURES`: 3 次连续失败标记 DEAD

> 因为 refresh 后的 JWT 给 14 天 TTL,实际上每 13 天 refresh 一次就够了,
> 但每小时扫一遍很便宜,稳健性更高。

---

## 6. 调 `/auth/jwt/refresh` 的细节

```
POST <upstream_host>/auth/jwt/refresh
Content-Type: application/json
{"token": "<entry.latest_jwt>"}
```

**注意**:这个端点不需要 `Authorization` 头。token 在 body 里。

成功响应:
```
HTTP 200
Content-Type: application/json
{"token": "<new_jwt>"}
```

失败:
- 400:body 格式错(我们自己别犯)
- 401:旧 token 已不可恢复 → 标记 DEAD
- 5xx:上游故障 → consecutive_failures+1 但不立即 DEAD

server 应该把这个 refresh 调用走**同一个**带代理的 upstream HTTP client,
跟 LLM 转发用的那个 client 一样。

---

## 7. 失效处理

如果 `entry.state` 变成 `DEAD`,意味着:
- refresh 链断了(token 被吊销 / license 过期 / 账号封禁)
- server 不能再为这个 client_token 提供服务

下次用户带这个 client_token 来,server 直接返回:

```
HTTP 401 Unauthorized
Content-Type: application/json
{"error": {
    "type": "authentication_error",
    "message": "Token has been revoked or expired beyond recovery. Re-issue a new JWT via the bootstrap tool."
}}
```

格式可以根据被命中的 endpoint 改成 vendor 风格(Anthropic / OpenAI / Google),见 [10-error-handling.md](10-error-handling.md)。

---

## 8. 边界 case 速查

| 情况 | 处理 |
|---|---|
| 用户带的 JWT 还有效但 cache 没记录 | bootstrap → 加入 cache → 用 client_token 直接转发 |
| 用户带的 JWT 已过期但 cache 有记录 | 用 cache.latest_jwt 转发(用户透明) |
| 用户带的 JWT 已过期且 cache 没记录 | bootstrap 时 refresh 一次,成功就 cache,失败 401 |
| 同一 fp 并发请求 | 互斥锁保护 refresh,转发可并发 |
| cache 满了 | 按 LRU 驱逐(一旦驱逐,下次访问相当于首次,会重建) |
| server 重启 | 内存 cache 丢失,首次访问重建。如有 redis 后端则不丢 |
| client_token 是别的 server 签的 / 假的 | bootstrap 解析时 `iss` 校验失败 → 401 |
| 上游 refresh 端点临时挂(503) | retry,失败 N 次标记 DEAD;期间继续用旧 JWT 直到 exp |

---

## 9. 安全考虑

- **不要把 client_token 写日志**。日志只写 fingerprint 前 8 个字符。
- **cache 不要落盘明文**。如果用 redis,加密或限制访问。
- **不要给客户端返回 cache 里的 latest_jwt**——客户端只用它自己 bootstrap 时给的那份。
- **TLS**:server 必须 HTTPS 暴露,否则 client_token 在传输中泄露。生产环境用反向代理(nginx/caddy)负责 TLS。

---

## 10. 测试矩阵

| 场景 | 期望 |
|---|---|
| 首次带新 JWT | 200,cache 新增 entry |
| 同一 JWT 重复调用 | 200,cache hit,不应触发 refresh |
| JWT 已过期但 cache 有 latest_jwt | 200,用 cache.latest_jwt |
| JWT 已过期且 cache 无 | 200(bootstrap refresh 成功)或 401(refresh 失败) |
| 假 JWT(iss 不对) | 401 |
| 服务跑 14 天 | latest_jwt 已被后台刷过若干次,仍 200 |
| 上游 refresh 返回 401 | 第一次失败时 retry,3 次后 DEAD,下次请求 401 |
| 并发同 fp 100 个请求 | 只 refresh 一次,其余复用 |

---

## 11. 伪代码:核心 forward 函数

```pseudo
FUNCTION forward(req: HTTP, upstream_path: str, upstream_method: str = "POST"):
    client_token = extract_token_from_headers(req)
    IF client_token IS NONE:
        RETURN 401("missing token in Authorization / x-api-key / Grazie-Authenticate-JWT")

    latest_jwt = resolve_latest_jwt(client_token)   # may raise 401

    upstream_req = NEW HTTP_REQUEST(
        method  = upstream_method,
        url     = config.UPSTREAM_HOST + upstream_path,
        headers = {
            "Grazie-Authenticate-JWT": latest_jwt,
            "Grazie-Agent":            config.GRAZIE_AGENT_JSON,
            "User-Agent":              config.GRAZIE_AGENT_JSON,
            "Content-Type":            req.content_type,
            "Accept":                  req.accept,         # SSE 时透传
        },
        body = req.raw_body,                              # 字节级 copy
        proxy = config.UPSTREAM_PROXY,
    )

    upstream_resp = upstream_client.send(upstream_req, stream=True)

    # 把状态码、headers(选取性)、body 一路抄回去
    response.status      = upstream_resp.status
    response.content_type = upstream_resp.headers["Content-Type"]
    FOR EACH chunk IN upstream_resp.body_chunks:
        response.write(chunk)
        response.flush()
    response.end()
```

每个 endpoint 文档(04~07)都基于上面这个 `forward` 函数,
只在调用前做 model allowlist 校验。

---

## 接下来

实现各 endpoint:
- [04-endpoint-anthropic.md](04-endpoint-anthropic.md)
- [05-endpoint-openai.md](05-endpoint-openai.md)
- [06-endpoint-google.md](06-endpoint-google.md)
- [07-endpoint-xai.md](07-endpoint-xai.md)
