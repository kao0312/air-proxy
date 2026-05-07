# 12 — 部署

把 air-proxy 跑起来。

---

## 部署形态

**A. 单实例本地跑**(开发 / 单用户)

直接 `air-proxy --config config.yaml`,挂 systemd 或 pm2 之类。

**B. Docker 容器**(推荐生产)

```dockerfile
# 任何语言都能写 Dockerfile,以下是 Python 范例
FROM python:3.11-slim
WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt
COPY src/ ./src/
COPY config.example.yaml /etc/air-proxy/config.yaml
EXPOSE 8080
CMD ["python", "-m", "src.server", "--config", "/etc/air-proxy/config.yaml"]
```

```bash
docker build -t air-proxy:latest .
docker run -d \
  -p 8080:8080 \
  -e AIR_PROXY_UPSTREAM_PROXY=http://host.docker.internal:10808 \
  -v $(pwd)/config.yaml:/etc/air-proxy/config.yaml:ro \
  --restart=unless-stopped \
  --name air-proxy air-proxy:latest
```

**C. Docker Compose + Redis**(多实例 / 高可用)

```yaml
# docker-compose.yml
services:
  air-proxy:
    image: air-proxy:latest
    ports:
      - "8080:8080"
    environment:
      AIR_PROXY_TOKEN_CACHE_BACKEND: redis
      AIR_PROXY_TOKEN_CACHE_REDIS_URL: redis://redis:6379/0
      AIR_PROXY_UPSTREAM_PROXY: http://gateway:10808
    depends_on: [redis]
    restart: unless-stopped
    deploy:
      replicas: 3

  redis:
    image: redis:7-alpine
    volumes: ["redis-data:/data"]
    restart: unless-stopped

volumes:
  redis-data:
```

**D. systemd unit**(裸金属)

```ini
# /etc/systemd/system/air-proxy.service
[Unit]
Description=air-proxy
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=air-proxy
Group=air-proxy
ExecStart=/usr/local/bin/air-proxy --config /etc/air-proxy/config.yaml
Restart=on-failure
RestartSec=5s

# 安全收紧
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/log/air-proxy

[Install]
WantedBy=multi-user.target
```

---

## 上游代理设置(关键!)

Grazie 上游对部分地区返回 451。如果你的服务器在中国大陆/伊朗等地区,
**必须**配置上游代理走海外出口,否则所有 LLM 请求都会失败。

| 代理形式 | upstream.proxy 配置 |
|---|---|
| HTTP forward proxy(squid 等) | `http://my-proxy:3128` |
| HTTPS forward proxy | `https://my-proxy:8443` |
| SOCKS5 over TCP | `socks5://my-proxy:1080` |
| SOCKS5 with DNS over proxy | `socks5h://my-proxy:1080`(推荐) |
| Shadowsocks 客户端本地端口 | `socks5h://127.0.0.1:1080` |
| V2Ray / Xray HTTP 入口 | `http://127.0.0.1:10808` |

**首次部署后必做**:发一个 `GET <upstream_host>/` 验证 server 能正常出网到 Grazie:

```bash
curl --proxy http://127.0.0.1:10808 https://api.app.prod.grazie.aws.intellij.net/
# 期望: 404(说明可达,只是 / 不是有效路径)
# 451: 代理出口被墙,换代理
# timeout / connection refused: 代理本身不通
```

---

## 反向代理 + TLS

生产环境**必须** HTTPS 暴露给客户端,因为 client_token 是机密。
推荐在 air-proxy 前面挡一层 caddy / nginx / traefik。

### Caddy 范例

```
api.example.com {
    encode gzip
    reverse_proxy localhost:8080 {
        flush_interval -1                   # 流式响应不要缓冲
        transport http {
            read_timeout 600s
            write_timeout 600s
        }
    }
}
```

### nginx 范例

```nginx
upstream air_proxy {
    server 127.0.0.1:8080;
    keepalive 32;
}

server {
    listen 443 ssl http2;
    server_name api.example.com;

    ssl_certificate     /etc/letsencrypt/live/api.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/api.example.com/privkey.pem;

    # 流式响应必备
    proxy_buffering         off;
    proxy_cache             off;
    proxy_request_buffering off;
    proxy_http_version      1.1;
    chunked_transfer_encoding on;

    # 长连接 + 长超时
    proxy_read_timeout      600s;
    proxy_send_timeout      600s;
    keepalive_timeout       75s;

    location / {
        proxy_pass http://air_proxy;
        proxy_set_header Host              $host;
        proxy_set_header X-Real-IP         $remote_addr;
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # 客户端断了也立刻关上游
        proxy_ignore_client_abort off;
    }
}
```

注意:`proxy_buffering off` 是流式正确的关键。

---

## 健康检查

server 必须暴露:

```
GET /health
→ 200 OK
  {"status":"ok","upstream_reachable":true,"cache_size":42}
```

实现:发个 `HEAD <upstream_host>/health` 或 `GET <upstream_host>/auth/jwt/refresh` 看连通性,
返回 cache 当前 size。

```pseudo
HANDLER GET /health:
    upstream_ok = upstream_client.head(UPSTREAM_HOST + "/", timeout=3s).status < 500
    RETURN 200, {
        "status": "ok",
        "upstream_reachable": upstream_ok,
        "cache_size": token_cache.size(),
        "uptime_seconds": now() - start_time,
    }
```

负载均衡器 / k8s probe 用这个端点。**不要**让 healthcheck 触发 LLM 调用(浪费 quota)。

---

## 监控 / 可观测性

至少暴露这些指标(Prometheus 风格,或日志聚合):

```
air_proxy_requests_total{endpoint, vendor, status_code}
air_proxy_request_duration_seconds{endpoint, vendor, le}
air_proxy_token_cache_size
air_proxy_token_cache_hit_total
air_proxy_token_cache_miss_total
air_proxy_token_cache_refresh_total{result="success|failure|dead"}
air_proxy_upstream_errors_total{vendor, status_code}
```

不强制实现,但生产 N+ 实例时强烈建议加上。

---

## 资源建议

| 流量等级 | CPU | 内存 | 说明 |
|---|---|---|---|
| 个人(<10 req/s) | 1 vCPU | 256 MB | memory cache 够 |
| 小团队(<100 req/s) | 2 vCPU | 512 MB | memory cache,SSE 多实例并发 |
| 多实例(>100 req/s) | 2-4 vCPU * N | 512 MB * N + Redis | redis cache 共享 |

server 本身计算量极小(主要是 IO bound),瓶颈是上游 + 网络。
SSE 流式连接长,小心**文件描述符上限**:`ulimit -n 65536` 至少。

---

## 升级 / 回滚

升级时:
1. 拉新版镜像
2. 滚动重启实例(memory cache 重启会丢,但下次请求自动重建)
3. 监控 `air_proxy_token_cache_refresh_total{result="dead"}` 是否激增(意味着新版有 bug)

如果用 redis cache,升级**不影响**用户(token 状态共享)。

---

## 安全 checklist

- [ ] HTTPS 暴露(Let's Encrypt / 自签 + 内网)
- [ ] 不在日志里打 client_token 全文
- [ ] redis 不在公网暴露
- [ ] config 文件权限 `0600`(包含 upstream.proxy 等敏感信息)
- [ ] systemd `User=air-proxy` 非 root 跑
- [ ] firewall 只开 8080(server) + 443(反代)

---

## 接下来

- [13-jwt-bootstrap.md](13-jwt-bootstrap.md)
