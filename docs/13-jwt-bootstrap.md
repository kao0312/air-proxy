# 13 — JWT Bootstrap(用户怎么搞出第一个 JWT)

`air-proxy` 自身**不**做账号注册。用户必须自己跑一次 bootstrap 流程拿到一份 Grazie JWT,
再把这个 JWT 当 API key 给 `air-proxy` 用。

本文档是给**最终用户**看的,讲怎么独立生出一份 JWT。
也是给**运维**看的,讲为什么 server 不该做这件事。

---

## 0. 为什么 bootstrap 不在 server 里

- 涉及浏览器 OAuth(用户必须用浏览器登录 JetBrains 账号)
- 涉及个人 license(每个用户独立)
- 是一次性动作(一份 JWT 配合 server cache 自动续期可以永久用)
- 不在 server 里做可以让 server 完全无状态、零交互

把它做成一个**独立的命令行工具**(`bootstrap_jwt.py` 或类似),用户手动跑一次。

---

## 1. 用户视角的 4 步

```
┌──────────────────────────────────────────────────────────────┐
│ 1. 注册 / 登录 JetBrains 账号 (jetbrains.com/account)         │
│ 2. 跑 bootstrap_jwt.py 工具,弹浏览器登录,拿到 JBA id_token   │
│ 3. 工具自动调 grazie-lite endpoint 拿免费 license             │
│ 4. 工具自动用 license + id_token 兑换出 Grazie JWT,打印出来  │
│                                                              │
│ 然后:把 JWT 作为 API key 配到任何 SDK 的 base_url=air-proxy   │
└──────────────────────────────────────────────────────────────┘
```

整个过程 < 2 分钟。**只跑一次**,JWT 给到 server 后 server 自动续期。

---

## 2. 工具完整规格(给实现者参考)

下面是 bootstrap 工具应该实现的逻辑,**不是 server 的逻辑**。

### 2.1 PKCE OAuth(JBA 登录)

```
config:
    JBA_OAUTH    = https://oauth.account.jetbrains.com
    CLIENT_ID    = "air"
    SCOPES       = "offline_access openid r_ide_auth org-service"
    PKCE         = S256

flow:
    1. 生成 random 64-char URL-safe verifier
    2. challenge = base64url(sha256(verifier))
    3. 启动本地 HTTP server,bind 任意空闲端口 P
    4. redirect_uri = "http://localhost:" + P + "/space/auth"
    5. 打开浏览器到:
       https://oauth.account.jetbrains.com/oauth2/auth?
         response_type=code
         &client_id=air
         &redirect_uri=<urlencoded redirect_uri>
         &scope=offline_access%20openid%20r_ide_auth%20org-service
         &access_type=offline
         &code_challenge=<challenge>
         &state=<random>
         &code_challenge_method=S256
    6. 用户在浏览器登录 → JBA 重定向回 redirect_uri 带 ?code=... 参数
    7. 本地 server 收到回调,提取 code
    8. POST https://oauth.account.jetbrains.com/oauth2/token
       body (form-urlencoded):
         grant_type=authorization_code
         code=<code>
         code_verifier=<verifier>
         redirect_uri=<同上>
         client_id=air
       → { access_token, id_token, refresh_token, expires_in: 3600, ... }
```

**关键参数全列**(漏一个就 400):
- `response_type=code`(必)
- `client_id=air`(必)
- `redirect_uri=...`(必)
- `scope=...`(必,一定要带 `r_ide_auth` 和 `org-service`)
- `access_type=offline`(必,否则可能不给 refresh_token)
- `code_challenge=<base64url-sha256(verifier)>`(必)
- `code_challenge_method=S256`(必)
- `state=<random>`(必)

### 2.2 拿免费 Grazie Lite license

```
host = https://api.app.prod.grazie.aws.intellij.net   # 或别名 api.jetbrains.ai

POST <host>/auth/jetbrains-jwt/license/obtain/grazie-lite
Headers:
    Authorization: Bearer <jba_id_token>
    Content-Type:  application/json
    Grazie-Agent:  {"name":"air","version":"261.474.25"}
    User-Agent:    {"name":"air","version":"261.474.25"}
Body: (空)

→ 200 OK
{
  "license": {
    "licenseId": "SXEHA5221J",
    "type": "grazie.individual.lite",
    "since": ...,
    "till": null,
    "ownerEmail": "...",
    ...
  }
}
```

提取 `license.licenseId`。

### 2.3 license + id_token → Grazie JWT

```
POST <host>/auth/jetbrains-jwt/provide-access/license/v2
Headers:
    Authorization: Bearer <jba_id_token>
    Content-Type:  application/json
    Grazie-Agent:  {...}
    User-Agent:    {...}
Body:
    {"licenseId": "<licenseId>"}

→ 200 OK
{
  "state": "NONE",
  "token": "eyJhbGciOiJSUzUxMiIs...."     ← 这就是 Grazie JWT
}
```

提取 `token`。打印给用户。

### 2.4 (首次最佳)走一次 register

如果 `state` 是 `"NONE"` 表示首次激活,先调一次 register 让 Grazie 后端建用户:

```
POST <host>/auth/jetbrains-jwt/register
Authorization: Bearer <jba_id_token>
Body: (空)

→ 200 / 409 都 OK
```

幂等的,可以无脑调。

---

## 3. 完整 bootstrap 流程伪代码

```pseudo
FUNCTION bootstrap():
    # 1. PKCE OAuth
    verifier  = random_64_chars()
    challenge = base64url(sha256(verifier))
    state     = random_24_bytes()
    port      = bind_random_localhost_port()
    redirect  = f"http://localhost:{port}/space/auth"

    auth_url = f"{JBA_OAUTH}/oauth2/auth?" + urlencode({
        "response_type":         "code",
        "client_id":             "air",
        "redirect_uri":          redirect,
        "scope":                 "offline_access openid r_ide_auth org-service",
        "access_type":           "offline",
        "code_challenge":        challenge,
        "state":                 state,
        "code_challenge_method": "S256",
    })
    open_browser(auth_url)
    code = wait_for_callback(port)

    # 2. exchange code → JBA tokens
    jba = http_post_form(f"{JBA_OAUTH}/oauth2/token", {
        "grant_type":    "authorization_code",
        "code":          code,
        "code_verifier": verifier,
        "redirect_uri":  redirect,
        "client_id":     "air",
    })

    # 3. (可选) register
    http_post(f"{HOST}/auth/jetbrains-jwt/register",
              headers={"Authorization": f"Bearer {jba.id_token}"})

    # 4. obtain free Lite license
    lic = http_post(f"{HOST}/auth/jetbrains-jwt/license/obtain/grazie-lite",
                    headers={"Authorization": f"Bearer {jba.id_token}",
                             "Content-Type": "application/json"})
    license_id = lic.json()["license"]["licenseId"]

    # 5. exchange to Grazie JWT
    grazie = http_post(f"{HOST}/auth/jetbrains-jwt/provide-access/license/v2",
                       headers={"Authorization": f"Bearer {jba.id_token}",
                                "Content-Type": "application/json"},
                       json={"licenseId": license_id})
    grazie_jwt = grazie.json()["token"]

    print("Your Grazie JWT (use as api_key):")
    print(grazie_jwt)
```

---

## 4. 工具该处理的边界

| 情况 | 处理 |
|---|---|
| 浏览器跳转后被 cancel(用户关浏览器) | 5 分钟超时,exit |
| state mismatch(浏览器扩展改了 URL) | 警告但接受,本地 loopback 风险低 |
| 上游 451 | 提示用户:必须海外网络才能跑 bootstrap |
| 上游 401 (token 错) | 提示重新登录 |
| 没有可用 license | 一般不会(grazie-lite 自动发);如果发生提示去 account.jetbrains.com 检查 |

---

## 5. 用户拿到 JWT 后怎么用

```bash
# 假设拿到的 JWT 是 eyJ...

# Anthropic SDK
export ANTHROPIC_BASE_URL=https://your-air-proxy.example.com
export ANTHROPIC_API_KEY=eyJ...

# OpenAI SDK
export OPENAI_BASE_URL=https://your-air-proxy.example.com/v1
export OPENAI_API_KEY=eyJ...

# Google SDK (Generative AI)
# 需要在代码里 client_options.api_endpoint = "https://your-air-proxy.example.com"
```

---

## 6. JWT 失效怎么办

如果 JWT 持续 14 天没用,**air-proxy 的 cache 会自动续期**。
但如果:
- air-proxy server 重启且没 redis 持久化
- 用户的 license 被吊销 / JBA 账号被封
- 主动想换账号

→ 重新跑 bootstrap 工具拿新 JWT。

---

## 7. 安全说明给最终用户

- **JWT 等同你的 JetBrains AI 配额**——别泄漏
- 不要在公开仓库 commit JWT
- 14 天没用会过期(server cache 在期间会 refresh,所以**只要 server 一直跑就一直有效**)
- 如果怀疑泄漏,去 account.jetbrains.com 改密码,旧 JWT 会被 invalidate

---

## 8. server 实现者的 tip

如果你的 air-proxy 部署是给团队用的(多人共享),可以让 bootstrap 工具产出 JWT 后:
1. 工具不要直接打印,而是 POST 到一个内部管理接口
2. 内部管理接口存到 air-proxy 共享 cache(redis)
3. 给用户发一个**别名 API key**(随机字符串,长度 64),air-proxy 内部把别名映射到真实 JWT

这样 client_token 永远不离开 server。

但这是**可选优化**,默认架构里 client_token 就是 JWT 本身。

---

## 完结

到这里 13 篇文档都看完了,你应该有能力:

- 理解架构([01](01-architecture.md))
- 写完所有 endpoint([04~08](.))
- 实现 token cache([03](03-jwt-and-cache.md))
- 处理流式([09](09-streaming.md))和错误([10](10-error-handling.md))
- 部署上线([11](11-configuration.md), [12](12-deployment.md))
- 给用户写 bootstrap 工具(本文)

如果发现文档遗漏或矛盾,在 PR 里更新对应文件即可。
