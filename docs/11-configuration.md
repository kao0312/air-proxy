# 11 — 配置

server 必须支持的所有配置项,以及每项的含义、默认值、举例。

---

## 配置来源优先级(实现建议)

```
命令行 flag  >  环境变量  >  config 文件  >  内置默认
```

config 文件格式自选(YAML / TOML / JSON / dotenv 都行)。
本文档示例用 YAML,但只是举例。

---

## 完整配置项

### 网络监听

```yaml
server:
  host: "0.0.0.0"           # bind 地址
  port: 8080                # 端口
  max_request_body_mb: 32   # POST body 最大大小(图片输入可能大)
```

### 上游 Grazie

```yaml
upstream:
  # 默认 prod。可选别名 https://api.jetbrains.ai (同一后端)
  # staging https://api.stgn.jetbrains.ai (用于测试)
  host: "https://api.app.prod.grazie.aws.intellij.net"

  # 上游 HTTP 代理。中国大陆等被墙地区必填。
  # 支持 http://、https://、socks5h:// 三种 scheme
  proxy: "http://127.0.0.1:10808"     # 默认 null

  # 上游连接 / 读 timeout(秒)
  connect_timeout: 10
  read_timeout: 600                   # 长 reasoning 必须给足

  # 上游 HTTP/2(可选,推荐开)
  http2: true

  # 自定义 Grazie-Agent / User-Agent 内容(JSON 字符串)
  # 实测可省略,但建议保持稳定
  grazie_agent_json: '{"name":"air","version":"261.474.25"}'

  # SSL verify(生产必须 true,内网调试可关)
  verify_ssl: true
```

### Token cache

```yaml
token_cache:
  # 后端选择
  backend: "memory"           # "memory" | "redis"

  # memory backend 上限(LRU 驱逐)
  max_entries: 10000

  # redis backend 配置(backend=redis 时必填)
  redis:
    url: "redis://127.0.0.1:6379/0"
    key_prefix: "air-proxy:token:"
    ttl_seconds: 1209600       # 14 天,与 JWT TTL 对齐

  # 后台 refresh worker 间隔
  refresh_interval_seconds: 3600           # 每小时扫一遍

  # 距离过期多少时间才触发 refresh
  refresh_threshold_seconds: 86400         # 24 小时

  # 连续 refresh 失败几次后标记 DEAD
  max_consecutive_refresh_failures: 3

  # bootstrap 时是否调 verify(否则用首次转发隐式验证)
  verify_on_bootstrap: false
```

### 模型 / endpoint(基本不需要改)

```yaml
models:
  # 是否在 server 启动时打印 allowlist 摘要
  log_allowlist_on_start: true
```

### 日志

```yaml
logging:
  # debug / info / warn / error
  level: "info"

  # access log 格式: json | text
  format: "json"

  # 是否在 access log 里记录 model / endpoint / 状态码 / 耗时 / 上游耗时
  request_summary: true

  # 黑名单字段(永远不打)
  redact_fields: ["client_token", "Authorization", "x-api-key", "Grazie-Authenticate-JWT"]
```

### 安全 / 速率(可选)

```yaml
security:
  # 是否信任 X-Forwarded-* 头(部署在反向代理后面时打开)
  trust_proxy_headers: false

  # 客户端速率限制(每个 client_token 每分钟 N 个请求)
  rate_limit:
    enabled: false
    per_token_per_minute: 60
```

---

## 环境变量等价(不全列,挑常用)

```
AIR_PROXY_PORT=8080
AIR_PROXY_UPSTREAM_HOST=https://api.app.prod.grazie.aws.intellij.net
AIR_PROXY_UPSTREAM_PROXY=http://127.0.0.1:10808
AIR_PROXY_TOKEN_CACHE_BACKEND=memory
AIR_PROXY_TOKEN_CACHE_REDIS_URL=redis://127.0.0.1:6379/0
AIR_PROXY_LOG_LEVEL=info
```

约定:`AIR_PROXY_<UPPER_KEY_WITH_DOTS_AS_UNDERSCORES>`。

---

## 默认值表(server 不读 config 时也能跑)

| 项 | 默认 |
|---|---|
| `server.host` | `0.0.0.0` |
| `server.port` | `8080` |
| `upstream.host` | `https://api.app.prod.grazie.aws.intellij.net` |
| `upstream.proxy` | `null`(不走代理) |
| `upstream.connect_timeout` | 10s |
| `upstream.read_timeout` | 600s |
| `upstream.http2` | `true` |
| `upstream.grazie_agent_json` | `{"name":"air","version":"261.474.25"}` |
| `upstream.verify_ssl` | `true` |
| `token_cache.backend` | `memory` |
| `token_cache.max_entries` | `10000` |
| `token_cache.refresh_interval_seconds` | `3600` |
| `token_cache.refresh_threshold_seconds` | `86400` |
| `token_cache.max_consecutive_refresh_failures` | `3` |
| `logging.level` | `info` |
| `logging.format` | `json` |

---

## 完整示例 `config.example.yaml`

```yaml
server:
  host: "0.0.0.0"
  port: 8080
  max_request_body_mb: 32

upstream:
  host: "https://api.app.prod.grazie.aws.intellij.net"
  proxy: null
  connect_timeout: 10
  read_timeout: 600
  http2: true
  grazie_agent_json: '{"name":"air","version":"261.474.25"}'
  verify_ssl: true

token_cache:
  backend: "memory"
  max_entries: 10000
  refresh_interval_seconds: 3600
  refresh_threshold_seconds: 86400
  max_consecutive_refresh_failures: 3

logging:
  level: "info"
  format: "json"

security:
  trust_proxy_headers: false
  rate_limit:
    enabled: false
```

---

## 启动命令示意

```bash
# 用配置文件
air-proxy --config /etc/air-proxy/config.yaml

# 直接环境变量(适合容器)
AIR_PROXY_PORT=8080 \
AIR_PROXY_UPSTREAM_PROXY=http://my-proxy:10808 \
air-proxy

# 命令行覆盖
air-proxy --port 9090 --upstream-proxy http://127.0.0.1:1080
```

---

## 接下来

- [12-deployment.md](12-deployment.md)
- [13-jwt-bootstrap.md](13-jwt-bootstrap.md)
