# Corvoicer: Detailed Production Server Deployment Guide

Step-by-step guide for installing and configuring Corvoicer on a dedicated Linux server with a public IPv4 address.

**Upgrading an existing installation.** Read the [upgrade precautions](#19-application-update) before starting the new binary. Applying migration 007 for the first time closes existing rooms and revokes their sessions.

---

## Table of Contents

1. [Server Requirements](#1-server-requirements)
2. [Server Preparation](#2-server-preparation)
3. [Redis Installation](#3-redis-installation)
4. [LiveKit Server Installation](#4-livekit-server-installation)
5. [LiveKit Ingress Installation](#5-livekit-ingress-installation)
6. [Corvoicer Build and Installation](#6-corvoicer-build-and-installation)
7. [Secrets Generation](#7-secrets-generation)
8. [LiveKit Server Configuration](#8-livekit-server-configuration)
9. [LiveKit Ingress Configuration](#9-livekit-ingress-configuration)
10. [Corvoicer Configuration](#10-corvoicer-configuration)
11. [systemd Services Setup](#11-systemd-services-setup)
12. [Nginx Configuration (Reverse Proxy)](#12-nginx-configuration-reverse-proxy)
13. [SSL Certificate (Let's Encrypt)](#13-ssl-certificate-lets-encrypt)
14. [Firewall Configuration](#14-firewall-configuration)
15. [Starting Services](#15-starting-services)
16. [Health Check](#16-health-check)
17. [Monitoring and Alerts](#17-monitoring-and-alerts)
18. [Backup Configuration](#18-backup-configuration)
19. [Application Update](#19-application-update)
20. [Troubleshooting](#20-troubleshooting)

---

## 1. Server Requirements

### Minimum Requirements (up to 50 concurrent users)

- **CPU:** 4 cores
- **RAM:** 8 GB
- **Disk:** 50 GB SSD
- **Network:** 100 Mbps
- **OS:** Ubuntu 24.04 LTS (recommended) or Debian 12+

### Recommended Requirements (50-200 users)

- **CPU:** 8 cores
- **RAM:** 16 GB
- **Disk:** 100 GB SSD
- **Network:** 1 Gbps

### Network Requirements

- **Dedicated public IPv4 address** (NAT is not supported for the server), assigned **directly to the server's network interface**. LiveKit and Ingress advertise this address statically via `node_ip` and must not depend on STUN: providers may block outgoing UDP to STUN ports, which makes LiveKit crash-loop at startup (see [Troubleshooting](#20-troubleshooting)).
- **Domain name** (e.g., `voice.example.com`) pointing to the server IP
- **HTTPS reachability from the server itself** — LiveKit Server reports ingress lifecycle events to `https://YOUR_DOMAIN/api/v1/webhook/livekit` (section 8.2); without this webhook a dead OBS stream keeps the stream slot occupied

### Ports to be Used

| Port        | Protocol | Service | Purpose               |
| ----------- | -------- | ------- | --------------------- |
| 22          | TCP      | SSH     | Administration        |
| 80          | TCP      | HTTP    | Redirect to HTTPS     |
| 443         | TCP      | HTTPS   | API + SPA             |
| 7880        | TCP      | LiveKit | HTTP/WebSocket Server |
| 7881        | TCP      | LiveKit | RTC/TCP fallback      |
| 7985        | TCP      | Ingress | WHIP endpoint         |
| 50000-50100 | UDP      | LiveKit | WebRTC media          |
| 60000-60100 | UDP      | Ingress | WHIP media            |

---

## 2. Server Preparation

### 2.1. Connect to Server

```bash
ssh root@YOUR_SERVER_IP
```

### 2.2. Update System

```bash
apt update
apt upgrade -y
```

### 2.3. Install Basic Utilities

```bash
apt install -y curl wget git build-essential unzip sqlite3 lsof net-tools htop
```

### 2.4. Set Timezone

```bash
timedatectl set-timezone Europe/Moscow
```

Replace `Europe/Moscow` with your timezone. List available timezones:

```bash
timedatectl list-timezones
```

### 2.5. Create System Users for Services

```bash
# User for LiveKit
useradd --system --no-create-home --shell /bin/false livekit

# User for Corvoicer
useradd --system --no-create-home --shell /bin/false corvoicer
```

### 2.6. Create Directories

```bash
# Directory for LiveKit configurations
mkdir -p /etc/livekit

# Directory for Corvoicer application
mkdir -p /opt/corvoicer

# Directory for database
mkdir -p /var/lib/corvoicer
chown corvoicer:corvoicer /var/lib/corvoicer

# Directory for backups
mkdir -p /var/backups/corvoicer
chmod 700 /var/backups/corvoicer
```

---

## 3. Redis Installation

### 3.1. Install Package

```bash
apt install -y redis-server
```

### 3.2. Check Version

```bash
redis-server --version
```

Expected output (version may vary):

```
Redis server v=7.0.15 sha=...
```

### 3.3. Configure Redis

Open the configuration file:

```bash
nano /etc/redis/redis.conf
```

Find and modify the following parameters:

```conf
# Bind only to localhost (security)
bind 127.0.0.1 -::1

# Disable persistence (optional, for speed)
# Uncomment if data in Redis is not critical
# save ""
# appendonly no

# Password protection (optional, but recommended)
# requirepass YOUR_REDIS_PASSWORD
```

### 3.4. Restart Redis

```bash
systemctl restart redis-server
```

### 3.5. Enable Autostart

```bash
systemctl enable redis-server
```

### 3.6. Check Operation

```bash
redis-cli ping
```

Expected response:

```
PONG
```

---

## 4. LiveKit Server Installation

### 4.1. Download Binary

Go to the releases page: https://github.com/livekit/livekit/releases

Determine the latest version and architecture:

```bash
uname -m
```

- `x86_64` → download `linux_amd64`
- `aarch64` → download `linux_arm64`

Download and install (replace version with current):

```bash
cd /tmp

# For x86_64 (amd64)
wget https://github.com/livekit/livekit/releases/download/v1.9.2/livekit_1.9.2_linux_amd64.tar.gz

# Extract
tar -xzf livekit_1.9.2_linux_amd64.tar.gz

# Install
mv livekit-server /usr/local/bin/
chmod +x /usr/local/bin/livekit-server
```

### 4.2. Verify Installation

```bash
livekit-server --version
```

Expected output:

```
livekit-server version 1.9.2
```

---

## 5. LiveKit Ingress Installation

Ingress does not have pre-built binaries. Must be built from source.

### 5.1. Install Go

Go is used to build both LiveKit Ingress (this section) and the Corvoicer server (section 6.5). Use **Go 1.26.12 or newer** as required by `server/go.mod`.

```bash
# Download Go (replace version with current; use linux-arm64 on aarch64)
cd /tmp
wget https://go.dev/dl/go1.26.12.linux-amd64.tar.gz

# Remove previous version (if exists)
rm -rf /usr/local/go

# Install
tar -C /usr/local -xzf go1.26.12.linux-amd64.tar.gz

# Add to PATH
echo 'export PATH=$PATH:/usr/local/go/bin' >> /etc/profile.d/go.sh
source /etc/profile.d/go.sh

# Verify
go version
```

Expected output:

```
go version go1.26.12 linux/amd64
```

### 5.2. Set GOPATH

```bash
export GOPATH=$HOME/go
export PATH=$PATH:$GOPATH/bin
echo 'export GOPATH=$HOME/go' >> ~/.bashrc
echo 'export PATH=$PATH:$GOPATH/bin' >> ~/.bashrc
```

### 5.3. Install GStreamer and Dependencies

```bash
apt install -y \
    gstreamer1.0-tools \
    gstreamer1.0-plugins-base \
    gstreamer1.0-plugins-good \
    gstreamer1.0-plugins-bad \
    gstreamer1.0-plugins-ugly \
    gstreamer1.0-libav \
    libgstreamer1.0-dev \
    libgstreamer-plugins-base1.0-dev \
    libgstreamer-plugins-bad1.0-dev \
    pkg-config
```

### 5.4. Install mage (Build Tool)

```bash
go install github.com/magefile/mage@latest
```

### 5.5. Clone and Build Ingress

```bash
cd /tmp
git clone https://github.com/livekit/ingress.git
cd ingress

# Build
mage build
```

Build process takes 3-5 minutes.

### 5.6. Install Binary

```bash
cp ingress /usr/local/bin/
chmod +x /usr/local/bin/ingress
```

### 5.7. Verify Installation

```bash
ingress --version
```

Expected output (version may vary):

```
ingress version ...
```

### 5.8. Clean Up Temporary Files

```bash
rm -rf /tmp/ingress
rm -rf /tmp/go*.tar.gz
rm -rf /tmp/livekit*.tar.gz
```

---

## 6. Corvoicer Build and Installation

### 6.1. Install Node.js

Use the engine range in `web/package.json`. The 22.x installation below needs at least 22.22.2. The other supported versions are 24.15.0 or later within 24.x, and 26 or newer. CI uses Node 24.

```bash
# Install Node.js 22 LTS via NodeSource
curl -fsSL https://deb.nodesource.com/setup_22.x | bash -
apt install -y nodejs

# Check versions
node --version
npm --version
```

### 6.2. Clone Repository

Use the revision containing both the SPA and the matching server migrations. A fresh clone or `git pull` includes only published changes. When deploying a local build, include new source files and SQL migrations from the working tree.

```bash
cd /opt
git clone https://github.com/v0lka/corvoicer.git
cd corvoicer
```

Replace the clone URL with your fork if you deploy your own copy.

### 6.3. Build Frontend

```bash
cd /opt/corvoicer/web

# Install dependencies
npm ci

# Build production version
npm run build
```

### 6.4. Copy Frontend to Server Directory

```bash
# Create directory (if not exists) and clean old files
mkdir -p /opt/corvoicer/server/cmd/server/dist
rm -rf /opt/corvoicer/server/cmd/server/dist/*

# Copy built frontend
cp -r /opt/corvoicer/web/dist/* /opt/corvoicer/server/cmd/server/dist/
```

`server/cmd/server/dist` is git-ignored and embedded with `//go:embed all:dist`, so it must not be empty before the next step — `go build` fails with `pattern all:dist: no matching files found` otherwise.

### 6.5. Build Backend Server

```bash
cd /opt/corvoicer/server

# Build (requires Go 1.26.12 or newer, see section 5.1)
go build -o /opt/corvoicer/server-bin ./cmd/server/

# Set permissions
chmod +x /opt/corvoicer/server-bin
```

### 6.6. Verify Binary

```bash
ls -la /opt/corvoicer/server-bin
```

Should display an executable file several megabytes in size.

---

## 7. Secrets Generation

**IMPORTANT:** Never use development keys in production!

### 7.1. Generate LIVEKIT_API_SECRET

```bash
openssl rand -base64 32
```

Example output:

```
kF2x9vBzN3mQ8pR5tY7wE1aD4gJ6hL0S9uI2oP5qW8e=
```

**Record this value as `LIVEKIT_API_SECRET`**

### 7.2. Generate INVITE_TOKEN_SECRET

```bash
openssl rand -base64 32
```

Example output:

```
mN7bV2cX8zQ1wE4rT6yU9iO3pA5sD0fG7hJ2kL4nM8b=
```

**Record this value as `INVITE_TOKEN_SECRET`**

### 7.3. Generate ADMIN_TOKEN

```bash
openssl rand -base64 24
```

Example output:

```
xK9mN2vB5cX8zQ1wE4rT6yU9iO3p
```

For one organizer, use this value as `ADMIN_TOKEN`. For multiple organizers remove the single-key setting entirely and generate an independent value per person with the same command. Keep labels and keys in a protected environment file outside the repository. The following illustrates the file format with placeholders to replace.

```dotenv
ADMIN_TOKENS='[{"id":"host-a","token":"<random value A>"},{"id":"host-b","token":"<random value B>"}]'
```

For systemd replace the unit's `Environment="ADMIN_TOKEN=..."` line with `EnvironmentFile=/etc/corvoicer/organizers.env` and restrict the file to root (0600). Do not set both variables, even if one is empty. The list must be nonempty. Only `id` and `token` are accepted. Both must be nonblank and unique, with at least 8 bytes per token. Invalid entries reject the entire configuration. Distribute only the individual key to each organizer.

To rotate, add a new entry with a distinct label, restart the service, check creation, then remove the previous entry and restart again. Revoke a compromised key immediately. Run `systemctl daemon-reload` before restarting if the unit changed. Revocation affects creation and validation only. Existing owner sessions still control their own rooms.

### 7.4. Choose LIVEKIT_API_KEY

Choose a clear name for the API key (no spaces or special characters):

```
corvoicer_prod
```

**Record this value as `LIVEKIT_API_KEY`**

### 7.5. Secrets Summary

Create a secure file for storing secrets:

```bash
nano /root/corvoicer-secrets.txt
```

Content:

```
LIVEKIT_API_KEY=corvoicer_prod
LIVEKIT_API_SECRET=kF2x9vBzN3mQ8pR5tY7wE1aD4gJ6hL0S9uI2oP5qW8e=
INVITE_TOKEN_SECRET=mN7bV2cX8zQ1wE4rT6yU9iO3pA5sD0fG7hJ2kL4nM8b=
ADMIN_TOKEN=xK9mN2vB5cX8zQ1wE4rT6yU9iO3p
```

Protect the file:

```bash
chmod 600 /root/corvoicer-secrets.txt
```

---

## 8. LiveKit Server Configuration

### 8.1. Create Configuration File

```bash
nano /etc/livekit/config.yaml
```

### 8.2. File Content

Paste the following, replacing `<LIVEKIT_API_KEY>` and `<LIVEKIT_API_SECRET>` with your values:

```yaml
# /etc/livekit/config.yaml

# HTTP port for API and WebSocket
port: 7880

# RTC (WebRTC) settings
rtc:
  # UDP port range for media streams
  port_range_start: 50000
  port_range_end: 50100

  # TCP port for fallback (when UDP is blocked)
  tcp_port: 7881

  # Public IPv4 of THIS server (the address assigned to its network
  # interface). Static node_ip is deliberate:
  #
  # - Do NOT use use_external_ip: true. On every start LiveKit resolves
  #   the external IP via STUN, and if outgoing UDP to STUN ports is
  #   blocked at the provider level, the server crash-loops with
  #   "could not validate RTC config: could not resolve external IP:
  #   context deadline exceeded" (systemd Restart=always restarts it
  #   forever).
  # - Do NOT configure rtc.stun_servers. The field is only passed to
  #   clients; clients behind NAT reach the server via its host
  #   candidate (the public IP above) and do not need STUN for that.
  #
  # Note: the field is node_ip. In LiveKit 1.9.x rtc.ip does not exist
  # (yaml error: "field ip not found").
  node_ip: <SERVER_PUBLIC_IP>

# Redis for session state storage
redis:
  address: localhost:6379
  # Uncomment if Redis is password protected:
  # password: YOUR_REDIS_PASSWORD

# Ingress URLs (for OBS streaming)
ingress:
  # rtmp_base_url is only needed for RTMP ingest (ffmpeg and similar).
  # OBS streaming in Corvoicer uses WHIP and does not touch RTMP; if you
  # do not need RTMP, remove this line and skip opening port 1935.
  rtmp_base_url: "rtmp://YOUR_DOMAIN:1935/live"
  whip_base_url: "https://YOUR_DOMAIN/whip"

# API keys
# Format: key: "secret"
keys:
  <LIVEKIT_API_KEY>: "<LIVEKIT_API_SECRET>"

# Webhook: REQUIRED. Corvoicer exposes POST /api/v1/webhook/livekit, which
# handles ingress_ended events (OBS crash, network loss) and frees the stream
# slot so the broadcaster can start a new stream. Without this block a dead
# stream keeps the slot occupied until the room expires or the broadcaster
# leaves. api_key must be one of the keys above; the request signature is
# verified with the matching secret.
webhook:
  api_key: <LIVEKIT_API_KEY>
  urls:
    - https://YOUR_DOMAIN/api/v1/webhook/livekit

# Logging
logging:
  level: info
  # json: true  # Uncomment for JSON log format

# Room settings
room:
  # Maximum number of participants in a room
  max_participants: 16

  # Empty room lifetime (seconds)
  empty_timeout: 300
```

### 8.3. Example with Real Values

If your secrets are:

- `LIVEKIT_API_KEY=corvoicer_prod`
- `LIVEKIT_API_SECRET=kF2x9vBzN3mQ8pR5tY7wE1aD4gJ6hL0S9uI2oP5qW8e=`
- Domain: `voice.example.com`

Then the `keys` section will be:

```yaml
keys:
  corvoicer_prod: "kF2x9vBzN3mQ8pR5tY7wE1aD4gJ6hL0S9uI2oP5qW8e="
```

And the `webhook` section:

```yaml
webhook:
  api_key: corvoicer_prod
  urls:
    - https://voice.example.com/api/v1/webhook/livekit
```

And the `ingress` section:

```yaml
ingress:
  rtmp_base_url: "rtmp://voice.example.com:1935/live"
  whip_base_url: "https://voice.example.com/whip"
```

### 8.4. Set Permissions

```bash
chmod 640 /etc/livekit/config.yaml
chown root:livekit /etc/livekit/config.yaml
```

---

## 9. LiveKit Ingress Configuration

### 9.1. Create Configuration File

```bash
nano /etc/livekit/ingress.yaml
```

### 9.2. File Content

**IMPORTANT:** Ingress uses the key `rtc_config`, NOT `rtc` as in LiveKit Server!

```yaml
# /etc/livekit/ingress.yaml

# Authentication (same keys as LiveKit Server)
api_key: <LIVEKIT_API_KEY>
api_secret: "<LIVEKIT_API_SECRET>"

# URL for connecting to LiveKit Server
# Using ws:// because Ingress and LiveKit are on the same server
ws_url: ws://localhost:7880

# RTC settings for Ingress
# IMPORTANT: rtc_config, NOT rtc!
rtc_config:
  # UDP port range (does not overlap with LiveKit)
  port_range_start: 60000
  port_range_end: 60100

  # Public IPv4 of this server (same address as rtc.node_ip in the
  # LiveKit config). REQUIRED:
  #
  # - Do NOT use use_external_ip: true here: if STUN is unreachable the
  #   ingress process exits shortly after startup (often silently, with
  #   exit code 0).
  # - Do NOT leave node_ip empty either. Ingress 1.4.x
  #   (mediatransportutil) silently falls back to built-in default STUN
  #   servers when node_ip is empty — even with use_external_ip: false —
  #   and WHIP then fails with 503 "timed out while waiting for ICE
  #   candidate gathering" whenever STUN is blocked. Removing
  #   stun_servers from the config alone does NOT help.
  # - Streamers do not need server-side STUN: OBS behind NAT connects to
  #   the host candidate below (the public IP).
  node_ip: <SERVER_PUBLIC_IP>

  # Advertise IPv4 candidates only. An IPv6 candidate in the SDP answer
  # instantly kills WHIP sessions of libdatachannel/libjuice-based
  # clients (OBS: PeerConnection Connecting -> Failed within ~50 ms, no
  # media packets sent) when the streamer has no IPv6 connectivity.
  # Browsers merely ignore the extra candidate, so only OBS-type
  # clients are affected.
  ips:
    excludes:
      - "::/0"

# Redis
redis:
  address: localhost:6379
  # password: YOUR_REDIS_PASSWORD

# Logging
logging:
  level: info

# WHIP endpoint port
whip_port: 7985

# Bind WHIP to all interfaces
whip_bind_addr: 0.0.0.0

# Disable transcoding (CPU savings)
enable_transcoding: false
```

### 9.3. Example with Real Values

If your secrets are:

- `LIVEKIT_API_KEY=corvoicer_prod`
- `LIVEKIT_API_SECRET=kF2x9vBzN3mQ8pR5tY7wE1aD4gJ6hL0S9uI2oP5qW8e=`

```yaml
api_key: corvoicer_prod
api_secret: "kF2x9vBzN3mQ8pR5tY7wE1aD4gJ6hL0S9uI2oP5qW8e="
```

### 9.4. Set Permissions

```bash
chmod 640 /etc/livekit/ingress.yaml
chown root:livekit /etc/livekit/ingress.yaml
```

---

## 10. Corvoicer Configuration

Corvoicer is configured via environment variables. Values are set in the systemd service (section 11.3).

### 10.1. Environment Variables Reference

| Variable              | Recommended Value                 | Description                           |
| --------------------- | --------------------------------- | ------------------------------------- |
| `SERVER_PORT`         | `8080`                            | HTTP server port                      |
| `BIND_ADDR`           | `127.0.0.1`                       | Bind address                          |
| `DATABASE_PATH`       | `/var/lib/corvoicer/corvoicer.db` | Path to SQLite DB                     |
| `LIVEKIT_HOST`        | `wss://YOUR_DOMAIN/livekit`       | LiveKit Server URL (via Nginx)        |
| `LIVEKIT_API_KEY`     | Your key from section 7           | LiveKit API key                       |
| `LIVEKIT_API_SECRET`  | Your secret from section 7        | LiveKit API secret                    |
| `WHIP_BASE_URL`       | `https://YOUR_DOMAIN/whip`        | URL for OBS WHIP (displayed in UI)    |
| `INVITE_TOKEN_SECRET` | Your secret from section 7        | HMAC signing key for invites (min 32 bytes) |
| `ADMIN_TOKEN` or `ADMIN_TOKENS` | Section 7.3 | Single key or JSON list, mutually exclusive |
| `ROOM_DEFAULT_TTL`    | `24h`                             | Room lifetime                         |
| `LOG_LEVEL`           | `info`                            | Log level                             |
| `ALLOWED_ORIGINS`     | _(empty)_                         | Origins allowed by CORS (comma-separated; validated at startup) |
| `TRUSTED_PROXY_CIDRS` | `127.0.0.1/32,::1/128`            | Proxy networks whose `X-Real-IP` is trusted for rate-limit keys (CIDR notation) |

Notes:

- `INVITE_TOKEN_SECRET` must be at least 32 bytes and each creation key at least 8 bytes; the server exits at startup if either is missing or too short, if `ROOM_DEFAULT_TTL` is not a valid Go duration, if an `ALLOWED_ORIGINS` entry is not an absolute `http`/`https` origin (scheme + host, no path/query/userinfo), or if a `TRUSTED_PROXY_CIDRS` entry is not valid CIDR notation.
- `ALLOWED_ORIGINS` can stay empty in the standard deployment: nginx serves the SPA and the API on one origin, so no cross-origin headers are needed. Set it only when a separate frontend origin must call the API directly. Entries must be exact origins as browsers send them (`https://app.example.com`, `http://localhost:5173`; a port is allowed, a trailing slash is not) — the server validates the shape at startup so a typo fails fast instead of silently matching no `Origin`.
- `TRUSTED_PROXY_CIDRS` restores per-client rate-limit buckets behind the reverse proxy: with the nginx setup from section 12 every proxied client otherwise arrives as `127.0.0.1` and would share one bucket. When the transport-level peer address falls inside a listed network, the bucket key is the `X-Real-IP` header (the nginx config from section 12.3 sets `proxy_set_header X-Real-IP $remote_addr` at the server level, so every location that proxies — including the static-assets regex location, which also matches `/api/v1/*.js`-style paths, not just bundled assets — overwrites the header with the client's real address; clients cannot pre-forge the value that reaches the limiter). Leave it empty when the server is reachable directly — then `X-Real-IP` is ignored and the peer address itself is the key. See section 17.3.
- `WHIP_BASE_URL` is optional: when unset, the WHIP URL returned by LiveKit Ingress is used.
- `TLS_CERT_PATH`/`TLS_KEY_PATH` are not used in this setup — TLS terminates at Nginx (section 12).
- Not configurable by environment (constants in the server): max 16 participants per room, chat retention 30 days, max 5000 chat messages per room.
- Schema migrations are embedded in the binary and applied automatically on startup; no separate migration step is required when deploying a new version (section 19).

---

## 11. systemd Services Setup

### 11.1. LiveKit Server Service

```bash
nano /etc/systemd/system/livekit.service
```

Content:

```ini
[Unit]
Description=LiveKit Server
Documentation=https://docs.livekit.io
After=network.target redis-server.service
Requires=redis-server.service

[Service]
Type=simple
User=livekit
Group=livekit
ExecStart=/usr/local/bin/livekit-server --config /etc/livekit/config.yaml
Restart=always
RestartSec=5

# Security hardening
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true

# Logging
StandardOutput=journal
StandardError=journal
SyslogIdentifier=livekit

[Install]
WantedBy=multi-user.target
```

### 11.2. LiveKit Ingress Service

```bash
nano /etc/systemd/system/livekit-ingress.service
```

Content:

```ini
[Unit]
Description=LiveKit Ingress
Documentation=https://github.com/livekit/ingress
After=network.target livekit.service
Requires=livekit.service

[Service]
Type=simple
User=livekit
Group=livekit
Environment="INGRESS_CONFIG_FILE=/etc/livekit/ingress.yaml"
ExecStart=/usr/local/bin/ingress
Restart=always
RestartSec=5

# Security hardening
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true

# Logging
StandardOutput=journal
StandardError=journal
SyslogIdentifier=livekit-ingress

[Install]
WantedBy=multi-user.target
```

### 11.3. Corvoicer Service

```bash
nano /etc/systemd/system/corvoicer.service
```

Content (replace `<...>` with your values):

```ini
[Unit]
Description=Corvoicer Control API
Documentation=https://github.com/v0lka/corvoicer
After=network.target livekit.service livekit-ingress.service
Requires=livekit.service

[Service]
Type=simple
User=corvoicer
Group=corvoicer
WorkingDirectory=/opt/corvoicer

# Environment variables
Environment="SERVER_PORT=8080"
Environment="BIND_ADDR=127.0.0.1"
Environment="DATABASE_PATH=/var/lib/corvoicer/corvoicer.db"
Environment="LIVEKIT_HOST=wss://<YOUR_DOMAIN>/livekit"
Environment="LIVEKIT_API_KEY=<LIVEKIT_API_KEY>"
Environment="LIVEKIT_API_SECRET=<LIVEKIT_API_SECRET>"
Environment="WHIP_BASE_URL=https://<YOUR_DOMAIN>/whip"
Environment="INVITE_TOKEN_SECRET=<INVITE_TOKEN_SECRET>"
Environment="ADMIN_TOKEN=<ADMIN_TOKEN>"
Environment="ROOM_DEFAULT_TTL=24h"
Environment="LOG_LEVEL=info"
Environment="TRUSTED_PROXY_CIDRS=127.0.0.1/32,::1/128"

ExecStart=/opt/corvoicer/server-bin
Restart=always
RestartSec=5

# Security hardening
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/corvoicer

# Logging
StandardOutput=journal
StandardError=journal
SyslogIdentifier=corvoicer

[Install]
WantedBy=multi-user.target
```

### 11.4. Example with Real Values

Environment section with your secrets (for domain `voice.example.com`):

```ini
Environment="LIVEKIT_HOST=wss://voice.example.com/livekit"
Environment="LIVEKIT_API_KEY=corvoicer_prod"
Environment="LIVEKIT_API_SECRET=kF2x9vBzN3mQ8pR5tY7wE1aD4gJ6hL0S9uI2oP5qW8e="
Environment="WHIP_BASE_URL=https://voice.example.com/whip"
Environment="INVITE_TOKEN_SECRET=mN7bV2cX8zQ1wE4rT6yU9iO3pA5sD0fG7hJ2kL4nM8b="
Environment="ADMIN_TOKEN=xK9mN2vB5cX8zQ1wE4rT6yU9iO3p"
Environment="TRUSTED_PROXY_CIDRS=127.0.0.1/32,::1/128"
```

### 11.5. Reload systemd Configuration

```bash
systemctl daemon-reload
```

---

## 12. Nginx Configuration (Reverse Proxy)

### 12.1. Install Nginx

```bash
apt install -y nginx
```

### 12.2. Check Version

```bash
nginx -v
```

### 12.3. Create Site Configuration

```bash
nano /etc/nginx/sites-available/corvoicer
```

Content (replace `YOUR_DOMAIN` with your domain):

```nginx
# Upstream for API server
upstream corvoicer_api {
    server 127.0.0.1:8080;
    keepalive 32;
}

# Redirect HTTP → HTTPS
server {
    listen 80;
    listen [::]:80;
    server_name YOUR_DOMAIN;

    # For Let's Encrypt challenge
    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }

    # Redirect everything else to HTTPS
    location / {
        return 301 https://$server_name$request_uri;
    }
}

# HTTPS server
server {
    listen 443 ssl http2;
    listen [::]:443 ssl http2;
    server_name YOUR_DOMAIN;

    # SSL certificates (will be created by certbot)
    ssl_certificate /etc/letsencrypt/live/YOUR_DOMAIN/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/YOUR_DOMAIN/privkey.pem;

    # SSL settings
    ssl_session_timeout 1d;
    ssl_session_cache shared:SSL:50m;
    ssl_session_tickets off;

    # Modern protocols and ciphers
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_ciphers ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256:ECDHE-ECDSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-GCM-SHA384;
    ssl_prefer_server_ciphers off;

    # HSTS (Strict Transport Security)
    add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;

    # Other security headers
    add_header X-Frame-Options SAMEORIGIN always;
    add_header X-Content-Type-Options nosniff always;
    add_header X-XSS-Protection "1; mode=block" always;

    # Gzip compression
    gzip on;
    gzip_types text/plain text/css application/json application/javascript text/xml application/xml;
    gzip_min_length 1000;

    # Every endpoint the API exposes accepts at most 256 KiB of request
    # body (the JSON API caps bodies at 64 KiB, the LiveKit webhook at
    # 256 KiB before signature verification), so the edge rejects anything
    # larger without buffering it to the application.
    client_max_body_size 256k;

    # Proxy headers are defined ONCE, at the server level, on purpose.
    # nginx inherits proxy_set_header into a location only when that
    # location defines none of its own, so with the set placed here every
    # location that proxies — location /, /health and the static-assets
    # regex location below (which also matches /api/v1/*.js-style paths,
    # not just bundled assets) — sends the nginx-overwritten X-Real-IP
    # that the application's TRUSTED_PROXY_CIDRS rate-limit keying
    # (section 17.3) relies on: a client must never be able to pre-forge
    # that header on any proxied path. The /livekit location repeats the
    # full set because it adds websocket headers — remember that a
    # location defining ANY proxy_set_header inherits none: if you ever
    # add a header inside a location, repeat the whole set there, or
    # X-Real-IP silently becomes client-forgeable on that location's
    # paths.
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;

    # Main location - proxy to API (inherits the server-level headers)
    location / {
        proxy_pass http://corvoicer_api;
        proxy_http_version 1.1;

        # Timeouts
        proxy_connect_timeout 60s;
        proxy_send_timeout 60s;
        proxy_read_timeout 60s;

        # Buffering
        proxy_buffering on;
        proxy_buffer_size 4k;
        proxy_buffers 8 4k;
    }

    # Readiness probe: same-host only, like /metrics (Prometheus and the
    # blackbox probe hit 127.0.0.1:8080 directly, sections 17.1-17.2). The
    # probe drives a SQLite ping and a LiveKit API call on every request,
    # so it must not be anonymously reachable from the outside; answer 404
    # (not 403) so the endpoint's existence is not confirmed. The
    # application rate-limits the endpoint itself as a backstop for
    # direct-access deployments.
    location = /health/ready {
        return 404;
    }

    # Liveness endpoint (no logs): a static response with no dependency
    # calls, cheap for external uptime monitors. The readiness probe is
    # NOT served here — see the exact-match block above. Inherits the
    # server-level proxy headers like every other proxied location.
    location /health {
        proxy_pass http://corvoicer_api/health;
        access_log off;
    }

    # Metrics stay private: Prometheus scrapes 127.0.0.1:8080 directly
    # (section 17.1), never through Nginx. Answer 404 (not 403) so the
    # endpoint's existence is not confirmed from the outside.
    location = /metrics {
        return 404;
    }

    # Static files (caching). It has no proxy_set_header of its own on
    # purpose: this regex location wins over the prefix location / for
    # any asset-suffixed path (including /api/v1/x.js), so it MUST
    # inherit the server-level header set — with a partial or missing
    # set here, a client-supplied X-Real-IP would reach the application
    # un-overwritten and become a forgeable rate-limit key (section 17.3).
    location ~* \.(js|css|png|jpg|jpeg|gif|ico|svg|woff|woff2)$ {
        proxy_pass http://corvoicer_api;
        expires 30d;
        add_header Cache-Control "public, immutable";
    }

    # LiveKit WebSocket proxy. The full header set is repeated here (not
    # inherited): this location adds the websocket Upgrade/Connection
    # headers, and a location that defines ANY proxy_set_header inherits
    # none of them — see the comment at the server level.
    location /livekit {
        proxy_pass http://127.0.0.1:7880/;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 86400;
        proxy_send_timeout 86400;
    }

    # WHIP endpoint for OBS streaming (inherits the server-level headers)
    location /whip {
        proxy_pass http://127.0.0.1:7985/w;
        proxy_http_version 1.1;
        proxy_read_timeout 86400;
        proxy_send_timeout 86400;
    }
}
```

### 12.4. Save Configuration

```bash
# Remove default site
rm -f /etc/nginx/sites-enabled/default
```

Configuration references SSL certificates that will be created in section 13.

The LiveKit webhook path `/api/v1/webhook/livekit` is already covered by `location /` (proxied to `corvoicer_api`), so LiveKit can reach it at `https://YOUR_DOMAIN/api/v1/webhook/livekit` from section 8.2.

### 12.5. Create Directory for Certbot

```bash
mkdir -p /var/www/certbot
```

---

## 13. SSL Certificate (Let's Encrypt)

### 13.1. Install Certbot

```bash
apt install -y certbot python3-certbot-nginx
```

### 13.2. Temporary Nginx Configuration (Before Getting Certificate)

Create a temporary configuration for HTTP only:

```bash
nano /etc/nginx/sites-available/corvoicer-temp
```

Content:

```nginx
server {
    listen 80;
    listen [::]:80;
    server_name YOUR_DOMAIN;

    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }

    location / {
        return 200 'Waiting for SSL certificate';
        add_header Content-Type text/plain;
    }
}
```

### 13.3. Activate Temporary Configuration

```bash
rm /etc/nginx/sites-enabled/corvoicer
ln -s /etc/nginx/sites-available/corvoicer-temp /etc/nginx/sites-enabled/
nginx -t
systemctl restart nginx
```

### 13.4. Get Certificate

```bash
certbot certonly --webroot -w /var/www/certbot -d YOUR_DOMAIN --email YOUR_EMAIL --agree-tos --no-eff-email
```

Replace:

- `YOUR_DOMAIN` — your domain (e.g., `voice.example.com`)
- `YOUR_EMAIL` — email for renewal notifications

### 13.5. Verify Certificate Creation

```bash
ls -la /etc/letsencrypt/live/YOUR_DOMAIN/
```

Files should be present:

- `fullchain.pem`
- `privkey.pem`
- `cert.pem`
- `chain.pem`

### 13.6. Activate Main Configuration

```bash
rm /etc/nginx/sites-enabled/corvoicer-temp
ln -s /etc/nginx/sites-available/corvoicer /etc/nginx/sites-enabled/
nginx -t
```

Expected output:

```
nginx: the configuration file /etc/nginx/nginx.conf syntax is ok
nginx: configuration file /etc/nginx/nginx.conf test is successful
```

Restart Nginx:

```bash
systemctl restart nginx
```

### 13.7. Configure Auto-Renewal

Certbot automatically configures cron/systemd timer. Check:

```bash
systemctl list-timers | grep certbot
```

Or check cron:

```bash
cat /etc/cron.d/certbot
```

### 13.8. Test Auto-Renewal

```bash
certbot renew --dry-run
```

---

## 14. Firewall Configuration

### 14.1. Check UFW Status

```bash
ufw status
```

### 14.2. Configure Rules

```bash
# SSH (IMPORTANT: allow SSH first!)
# Recommended to restrict to your IP:
ufw allow from YOUR_ADMIN_IP to any port 22

# Or allow from anywhere (less secure):
# ufw allow 22/tcp

# HTTP (for redirect and Let's Encrypt)
ufw allow 80/tcp

# HTTPS (main traffic)
ufw allow 443/tcp

# LiveKit HTTP/WebSocket
ufw allow 7880/tcp

# LiveKit RTC/TCP fallback
ufw allow 7881/tcp

# Ingress WHIP
ufw allow 7985/tcp

# RTMP ingest (optional: only if rtmp_base_url in the LiveKit config is
# actually used; OBS streaming via WHIP does not need it)
# ufw allow 1935/tcp

# LiveKit WebRTC UDP
ufw allow 50000:50100/udp

# Ingress WebRTC UDP
ufw allow 60000:60100/udp
```

### 14.3. Enable Firewall

**WARNING:** Make sure SSH is allowed before enabling!

```bash
ufw enable
```

Confirm: `y`

### 14.4. Verify Rules

```bash
ufw status verbose
```

Expected output:

```
Status: active

To                         Action      From
--                         ------      ----
22/tcp                     ALLOW       YOUR_ADMIN_IP
80/tcp                     ALLOW       Anywhere
443/tcp                    ALLOW       Anywhere
7880/tcp                   ALLOW       Anywhere
7881/tcp                   ALLOW       Anywhere
7985/tcp                   ALLOW       Anywhere
50000:50100/udp            ALLOW       Anywhere
60000:60100/udp            ALLOW       Anywhere
...
```

---

## 15. Starting Services

### 15.1. Start in Correct Order

For an existing database, complete the [pre-upgrade steps](#19-application-update) before starting Corvoicer. Run one control server per SQLite database.

```bash
# 1. Redis (should already be running)
systemctl status redis-server

# 2. LiveKit Server
systemctl start livekit
systemctl status livekit

# 3. LiveKit Ingress
systemctl start livekit-ingress
systemctl status livekit-ingress

# 4. Corvoicer
systemctl start corvoicer
systemctl status corvoicer

# 5. Nginx (should already be running)
systemctl status nginx
```

### 15.2. Enable Autostart

```bash
systemctl enable redis-server
systemctl enable livekit
systemctl enable livekit-ingress
systemctl enable corvoicer
systemctl enable nginx
```

### 15.3. Check Status of All Services

```bash
systemctl status redis-server livekit livekit-ingress corvoicer nginx
```

---

## 16. Health Check

### 16.1. Check Ports

```bash
# Check listening ports
ss -tlnp | grep -E '(6379|7880|7881|7985|8080|80|443)'
```

Expected output should show all services.

### 16.2. Check Health Endpoint

```bash
# Locally
curl http://localhost:8080/health

# Via Nginx (HTTPS)
curl https://YOUR_DOMAIN/health
```

Expected response:

```json
{ "status": "ok" }
```

`/health` is the liveness probe: it proves only that the process is serving HTTP. It is reachable both locally and through Nginx (external uptime monitors may use it). The readiness probe `/health/ready` additionally checks that SQLite answers a ping and the LiveKit Server API is reachable:

```bash
# On the server (the readiness probe is same-host only: Nginx answers 404
# for /health/ready from the outside, like it does for /metrics — section 12.3)
curl http://localhost:8080/health/ready
```

Expected response when both dependencies are healthy:

```json
{ "status": "ok", "checks": { "database": "ok", "livekit": "ok" } }
```

When a dependency is down, the endpoint answers `503` with the failed check reported as `"unavailable"`:

```json
{ "status": "unavailable", "checks": { "database": "ok", "livekit": "unavailable" } }
```

Both checks run concurrently under one bounded ~3 s budget (each gets the full budget, so a hung database does not cascade into a false `"livekit": "unavailable"`), and the body never contains error details — failure reasons are logged server-side (`journalctl -u corvoicer`). A `503` means "stop routing traffic to this instance" while the process itself may stay alive (`/health` keeps returning `200`); alert on sustained 503s with the `CorvoicerReadinessDown` rule from section 17.2. The endpoint is rate-limited by its own generous bucket (5 req/s, burst 10 per client) so anonymous floods cannot drive unbounded dependency checks; normal local polling (section 17.2: one probe every 15 s) is far below it.

### 16.3. Check Logs

```bash
# LiveKit
journalctl -u livekit -f

# Ingress
journalctl -u livekit-ingress -f

# Corvoicer
journalctl -u corvoicer -f
```

Watch for restart loops — a growing `NRestarts` counter on a unit with `Restart=always` means the service is crash-looping:

```bash
systemctl show livekit livekit-ingress corvoicer -p ActiveState,NRestarts
```

### 16.4. Check WebRTC Connection

Open in browser: `https://YOUR_DOMAIN`

Try to create a room and connect. In case of problems check:

- Browser console (F12 → Console)
- LiveKit logs
- Corvoicer logs

### 16.5. Check WHIP (for OBS)

In a Stream room, open a second browser as a guest. Select **Watching** and enable broadcast audio. In the owner's session select **Set up OBS** and **Prepare broadcast**. Expect a waiting state until the source connects. Use separate game or film audio capture so the stream does not include room voices.

In OBS:

1. Settings → Stream
2. Service: WHIP
3. Server: `https://YOUR_DOMAIN/whip`
4. Bearer Token: the `whip_bearer_token` returned by `POST /api/v1/rooms/{room_id}/stream/start`

Start streaming manually. Check the guest picture and sound. **Playing** keeps voice but skips both broadcast tracks. Select the connection indicator to inspect local media statistics. Stop the broadcast in the owner's session and check that another preparation is possible. The status check uses the existing room metadata GET.

With the slot free, test **People → Offer broadcast**. Have the guest accept, prepare and publish. Revoke the assignment as owner. Check that the old key can no longer publish and a fresh owner key works. If retirement is pending, restore LiveKit API connectivity. Keep credentials out of diagnostics.

If exit is unconfirmed, stop OBS at the source. The client disconnects voice and retries only `/leave`, even after reload with browser storage available. **Retry exit** resumes the request. **Forget session** only discards local access. On ordinary reload a temporary `/rejoin` failure allows up to three attempts with 1 s and 2 s delays, then manual retry. Check that the broadcaster sees saved OBS data only after the same slot is confirmed.

#### Chat upgrade and smoke test

For an **existing database without migration 007**, schedule a maintenance window, stop new admissions and back up SQLite. Close existing rooms and stop OBS and old ingress sessions. Drain remaining media connections. A database migration cannot revoke issued LiveKit JWTs. With the old token issuer offline, keep LiveKit access closed until issued tokens expire (allow at least the one-hour token lifetime after the last issuance), or rotate the signing credentials across the coordinated deployment and disconnect old clients.

When first applied, migration 007 closes **all** existing rooms and permanently revokes old participant sessions, including owners. It preserves message attribution until normal cleanup. Existing invitations cannot reopen those rooms. After that transition, reload all tabs and create fresh rooms and invitations. Do not mix server versions or roll back to the public history handler.

No extra port, proxy route or LiveKit permission is required. Keep JSON bodies and invitation query strings out of logs. Each connected client checks `POST /api/v1/rooms/{room_id}/chat` on a roster-dependent interval and combines LiveKit hints with scheduled checks. Keep shared-IP protections enabled.

Check that the old GET history endpoint returns `410 UPDATE_REQUIRED`. A `history` request to `/chat` using the public identity as `participant_session_id` must return `403 CHAT_ACCESS`. With two active clients verify message order after reload, search, a reaction and author deletion. Confirm owner mute and kick use the target's public identity.

#### Cinema smoke test

Deploy the updated API with the embedded SPA. Startup migration 006 adds a room-scoped snapshot and owner exit trigger. Keep the existing API proxy and request limits. No extra port or LiveKit grant is needed. A connected Cinema page adjusts polling to the roster size, starting at two seconds with jitter. Older clients remain in the roster but cannot mark themselves ready. Ask them to reload.

In a Cinema room start a readiness check, enter from a second browser, and start and cancel a countdown. During a break reload the guest and verify the deadline. The broadcaster manually starts or pauses playback. End the film with a delegated source and confirm that the assignment ends and the slot clears after Ingress cleanup. The room stays open. Check a parallel Stream room for absence of film controls.

### 16.6. Check the LiveKit Webhook Endpoint

The webhook handler always answers `200`, even for an unsigned request (signature/decoding failures are logged and ignored). Request bodies over 256 KiB are rejected the same way before signature verification — the verifier buffers the whole payload in memory, so the cap bounds the cost of anonymous requests (Nginx enforces the same limit at the edge, section 12.3):

```bash
curl -i -X POST https://YOUR_DOMAIN/api/v1/webhook/livekit
```

Expect `HTTP/2 200`. To confirm the whole chain, start a stream, kill OBS, and check that the slot is freed:

```bash
journalctl -u corvoicer -f | grep webhook
```

A line `webhook: cleaned up dead stream` means LiveKit delivered `ingress_ended` and the slot was released. If nothing appears, re-check the `webhook:` block in `/etc/livekit/config.yaml` (section 8.2) and see troubleshooting 20.10.

---

## 17. Monitoring and Alerts

Corvoicer exposes three operational endpoints, all outside `/api/v1/`:

| Endpoint            | Purpose                                                                                                                      |
| ------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| `GET /health`       | Liveness: static `{"status":"ok"}` — proves the process serves HTTP (section 16.2). Not rate-limited.                        |
| `GET /health/ready` | Readiness: SQLite ping + LiveKit API reachability; `503` when either dependency is down (section 16.2). Rate-limited by its own generous bucket (5 req/s, burst 10 per client, every method — the `GET` route also serves `HEAD`) so floods cannot drive unbounded dependency checks. |
| `GET /metrics`      | Prometheus exposition: `corvoicer_*` application metrics plus standard `go_*`/`process_*` runtime metrics (section 17.1). Not rate-limited. |

### 17.1. Prometheus Scraping

Install Prometheus and scrape the server directly on its bind address — never through Nginx:

```bash
apt install -y prometheus
```

Add this job to the `scrape_configs` of `/etc/prometheus/prometheus.yml`:

```yaml
scrape_configs:
  - job_name: corvoicer
    scrape_interval: 15s
    static_configs:
      - targets: ['localhost:8080']
```

```bash
systemctl restart prometheus
# verify the target is up
curl -s http://localhost:9090/api/v1/targets | grep -o '"health":"up"'
```

Why localhost:

- The application binds to `127.0.0.1:8080` (`BIND_ADDR`, section 10.1), so Prometheus on the same server reaches `/metrics` without any exposure to the Internet.
- The Nginx config from section 12.3 answers `404` for `/metrics`. Keep it that way: the exposition contains no user data or secrets, but it reveals traffic levels, room/participant counts and Go runtime details — outside observers have no business seeing it. Do not add a `location /metrics` proxy pass.
- The scrape itself is counted like any other request (`corvoicer_http_requests_total{method="GET",code="200"}` grows by one per scrape) — that is expected, not a leak.

Metric catalogue (the authoritative list lives in `specs/architecture/network-topology.md`):

| Metric                                                                                          | Kind      | Labels                        | Meaning                                                                     |
| ----------------------------------------------------------------------------------------------- | --------- | ----------------------------- | ---------------------------------------------------------------------------- |
| `corvoicer_http_requests_total`                                                                 | counter   | `method`, `code`              | Every HTTP response, including limiter `429`s and panic `500`s. The `method` label is normalized to the nine RFC 9110 methods plus `other`, so client-sent method strings cannot grow the series count. |
| `corvoicer_http_request_duration_seconds`                                                       | histogram | `method`                      | Request latency. The `method` label is normalized like the counter's.                                                                       |
| `corvoicer_webhook_events_total`                                                                | counter   | `event`                       | Verified LiveKit webhook events received.                                    |
| `corvoicer_webhook_errors_total`                                                                | counter   | `kind` (`verify`/`handle`)    | Webhook signature-verification and handling failures.                        |
| `corvoicer_cleanup_deleted_total`                                                               | counter   | `kind` (`rooms`/`messages`)   | Entities deleted by the background cleanup job.                              |
| `corvoicer_cleanup_errors_total`                                                                | counter   | `kind` (`rooms`/`messages`)   | Failed cleanup steps.                                                        |
| `corvoicer_active_rooms`, `corvoicer_active_participants`, `corvoicer_active_streams`           | gauge     | —                             | Active entities, refreshed every 30 s.                                       |
| `go_*`, `process_*`                                                                             | various   | —                             | Standard Go runtime / process collectors.                                    |

### 17.2. Alert Rules

What to alert on, and why:

| Condition                                            | Reason                                                                                                   |
| ---------------------------------------------------- | --------------------------------------------------------------------------------------------------------- |
| Sustained 5xx rate                                   | Handlers are failing (panic-`500`s from `Recovery`, or readiness `503`s).                                 |
| Growing `corvoicer_webhook_errors_total`             | `ingress_ended` events are rejected or mishandled — dead streams keep their slot (section 16.6, 20.10).   |
| `/health/ready` answering `503` for several minutes  | SQLite or the LiveKit Server is unreachable; the instance should not receive traffic.                     |
| Growing `corvoicer_cleanup_errors_total`             | Expired rooms / old messages are no longer deleted (the job runs every 5 minutes).                        |

Create the rules file:

```bash
mkdir -p /etc/prometheus/rules
nano /etc/prometheus/rules/corvoicer.yml
```

```yaml
groups:
  - name: corvoicer
    rules:
      - alert: CorvoicerHigh5xxRate
        expr: |
          sum(rate(corvoicer_http_requests_total{code=~"5.."}[5m]))
            / clamp_min(sum(rate(corvoicer_http_requests_total[5m])), 1e-9) > 0.02
        for: 10m
        labels:
          severity: warning
        annotations:
          summary: "Corvoicer 5xx rate above 2% for 10 minutes"
          description: >-
            More than 2% of responses are 5xx. Inspect journalctl -u corvoicer
            and match log lines by request_id (the same id the client sees in
            the X-Request-ID response header).

      - alert: CorvoicerWebhookErrors
        expr: increase(corvoicer_webhook_errors_total[15m]) > 0
        labels:
          severity: warning
        annotations:
          summary: "LiveKit webhook errors in the last 15 minutes"
          description: >-
            Signature verification (kind=verify) or event handling (kind=handle)
            is failing; dead-stream cleanup may not work. See section 16.6 and
            troubleshooting 20.10.

      - alert: CorvoicerCleanupErrors
        expr: increase(corvoicer_cleanup_errors_total[1h]) > 0
        labels:
          severity: warning
        annotations:
          summary: "Cleanup job errors in the last hour"
          description: >-
            The background cleanup (runs every 5 minutes) is failing: expired
            rooms or old chat messages are not being deleted. Check
            journalctl -u corvoicer for the failing step.

      - alert: CorvoicerReadinessDown
        expr: probe_success{job="corvoicer-ready"} == 0
        for: 5m
        labels:
          severity: critical
        annotations:
          summary: "/health/ready has answered 503 for over 5 minutes"
          description: >-
            SQLite or the LiveKit Server is unreachable from Corvoicer. The
            instance must not receive traffic until it recovers.
```

Load the rules and restart Prometheus:

```yaml
# /etc/prometheus/prometheus.yml (top level, next to scrape_configs)
rule_files:
  - /etc/prometheus/rules/*.yml
```

```bash
systemctl restart prometheus
curl -s http://localhost:9090/api/v1/rules | grep -o '"name":"Corvoicer' | wc -l   # 4 alerts loaded
```

The thresholds above are starting points — tune them to your traffic. On a quiet server a single `500` dominates the 5xx ratio; `for: 10m` keeps one-off failures from paging.

**Readiness alerting needs an active probe.** Prometheus scrapes metrics endpoints, so it cannot itself evaluate the JSON `/health/ready`. The standard tool is the blackbox exporter (its `http_2xx` module fails on `503` — exactly the condition to catch):

```bash
apt install -y prometheus-blackbox-exporter
```

```yaml
# /etc/prometheus/prometheus.yml (scrape_configs, next to the corvoicer job)
  - job_name: corvoicer-ready
    scrape_interval: 15s
    metrics_path: /probe
    params:
      module: [http_2xx]
    static_configs:
      - targets:
          - http://localhost:8080/health/ready
    relabel_configs:
      - source_labels: [__address__]
        target_label: __param_target
      - source_labels: [__param_target]
        target_label: instance
      - target_label: __address__
        replacement: localhost:9115   # prometheus-blackbox-exporter
```

If something already probes `/health/ready` on a schedule from the same host, the application counter is an alternative: every `503` the endpoint emits is counted, so `increase(corvoicer_http_requests_total{code="503"}[15m]) > 0` fires on sustained unavailability. External uptime monitors cannot reach `/health/ready` (Nginx answers 404, section 12.3) — point them at `/health` for liveness, or run the probe on the host itself.

Alert delivery (email, messengers, on-call) is Alertmanager territory (`apt install prometheus-alertmanager`); configuring it is out of scope for this guide. Without Alertmanager the rules are still visible in the Prometheus UI at `http://localhost:9090/alerts`.

### 17.3. Reverse Proxy and Rate Limiting (D-02)

The rate limiter lives in the application, not in the proxy: every `/api/v1/` request (except the LiveKit webhook) passes a per-client token bucket — 10 req/s with a burst of 20 for general endpoints, an additional 1 req/s with a burst of 5 for `POST …/messages`, and an additional 2 req/s with a burst of 10 for `POST …/chat` — and every request to `/health/ready` (any method: the route is registered as `GET`, which per net/http also serves `HEAD`, and the bucket deliberately does not gate on the verb) passes its own generous bucket (5 req/s, burst 10). An exhausted bucket is answered with `429 RATE_LIMITED` (counted in `corvoicer_http_requests_total{code="429"}` and logged with its `request_id`).

The bucket key is the transport-level peer address by default. Proxy headers are never trusted from arbitrary peers: any client can forge `X-Forwarded-For`/`X-Real-IP` directly against the application, and trusting those headers there would let an attacker rotate to a fresh bucket per request. The one exception is `TRUSTED_PROXY_CIDRS` (set to `127.0.0.1/32,::1/128` in the systemd unit from section 11.3): when the transport-level peer is one of the listed proxy networks, the key is the `X-Real-IP` header instead — nginx overwrites `X-Real-IP` with the real client address on every proxied request, so a client cannot pre-forge the value that reaches the limiter. That guarantee is a property of the section 12.3 config: the `proxy_set_header X-Real-IP $remote_addr` (and the rest of the set) is defined at the server level, and nginx inherits these directives into a location only when that location defines none of its own — so every location that proxies (`location /`, `/health` and the static-assets regex location, which also matches `/api/v1/*.js`-style paths and therefore serves API traffic too) carries the overwritten header. This is why the headers live at the server level and why `/livekit` repeats the full set (it adds websocket headers, and a location defining any `proxy_set_header` inherits none — never add a partial set to a location). If you swap nginx for a different proxy, that proxy must likewise overwrite `X-Real-IP` on every path it forwards, or `TRUSTED_PROXY_CIDRS` must be dropped — otherwise the bucket key is forgeable. With it configured, every proxied client keeps its own bucket in this deployment; without it, all proxied clients share the proxy's address and the numbers above become aggregate limits for the whole deployment (the messages and chat buckets would then cap the whole server's chat, not one user — do not omit the variable).

Remaining properties and trade-offs (decision D-02):

- `X-Forwarded-For` is never used as a key: it is append-style, and a value clients can influence must not widen the key space.
- `POST /api/v1/webhook/livekit` is exempt from the buckets. Its anonymous cost is bounded before any trust decision: the application caps the body at 256 KiB *before* signature verification (the verifier buffers the whole payload in memory), and Nginx additionally rejects bodies over 256 KiB at the edge (`client_max_body_size 256k`, section 12.3). The events themselves come from the LiveKit Server — a 429 would only risk dropping `ingress_ended` cleanup events.
- `/health`, `/metrics` and the SPA are never limited; `/health/ready`'s own bucket (5 req/s, burst 10) is far above any sane prober (the blackbox probe from section 17.2 does one request per 15 s).
- Optional `limit_req`-style rules keyed on the real client address can still be added to the reverse proxy — the application-level limiter then acts as a backstop, not the primary control. Nothing in the application depends on such configuration.

The bucket rates are compile-time constants (`server/internal/config/config.go`), not environment variables; changing them requires rebuilding the binary (section 19). `TRUSTED_PROXY_CIDRS` itself is validated at startup: every entry must be valid CIDR notation.

---

## 18. Backup Configuration

### 18.1. Create Backup Script

Restrict access to the backup directory and archives. The database contains private session IDs, chat history and Cinema state.

```bash
nano /usr/local/bin/backup-corvoicer.sh
```

Content:

```bash
#!/bin/bash
# Corvoicer backup script

set -euo pipefail
umask 077

BACKUP_DIR=/var/backups/corvoicer
TIMESTAMP=$(date +%Y%m%d_%H%M%S)
DB_PATH=/var/lib/corvoicer/corvoicer.db

# Create directory if not exists
mkdir -p "$BACKUP_DIR"

# Create database backup
sqlite3 "$DB_PATH" ".backup '$BACKUP_DIR/corvoicer_$TIMESTAMP.db'"

# Compress
gzip "$BACKUP_DIR/corvoicer_$TIMESTAMP.db"

# Delete backups older than 7 days
find "$BACKUP_DIR" -name "corvoicer_*.db.gz" -mtime +7 -delete

echo "Backup completed: $BACKUP_DIR/corvoicer_$TIMESTAMP.db.gz"
```

### 18.2. Set Permissions

```bash
chmod +x /usr/local/bin/backup-corvoicer.sh
```

### 18.3. Test Run

```bash
/usr/local/bin/backup-corvoicer.sh
```

### 18.4. Configure Cron

```bash
crontab -e
```

Add line (backup every day at 2:00):

```
0 2 * * * /usr/local/bin/backup-corvoicer.sh >> /var/log/corvoicer-backup.log 2>&1
```

### 18.5. Check Cron

```bash
crontab -l
```

---

## 19. Application Update

Before replacing the binary, identify which migrations the existing database has already applied. Run the query as the service user so SQLite can open its WAL and shared-memory files even after a clean shutdown. `mode=rw` requires an existing database, and `query_only` prevents SQL writes on this connection. If you changed `DATABASE_PATH`, substitute the actual path.

```bash
runuser -u corvoicer -- sqlite3 'file:/var/lib/corvoicer/corvoicer.db?mode=rw' \
  'PRAGMA query_only=ON; SELECT version FROM schema_migrations ORDER BY version;'
```

1. Schedule maintenance and stop new admissions. Back up SQLite using the [backup script](#183-test-run) and check the archive before proceeding. Keep the backup private. It contains session credentials, messages and Cinema state.
2. **If version 7 is absent**, complete the [legacy room and LiveKit drain](#chat-upgrade-and-smoke-test) before the new server starts. Old invitations and sessions will no longer work. With version 7 already recorded, subsequent migrations do not repeat this reset.
3. Deploy the API and embedded SPA from the same revision. Run only one control server against this database. Reload open tabs after the restart. Avoid a binary-only rollback across identity or delegation changes.

The [embedded migrations](server/cmd/server/migrations) run automatically at startup. Version 005 adds room names and modes, 006 stores Cinema state, 007 separates public identities from session credentials and adds chat state, 008 adds OBS delegation, and 009 assigns stable chat positions. Version 008 preserves rooms and reservations from 007 and defaults control to the owner. Version 009 preserves insertion order across edits and pagination.

### 19.1. Get Updates

```bash
cd /opt/corvoicer
git pull origin main
```

### 19.2. Rebuild Frontend

```bash
cd /opt/corvoicer/web
npm ci
npm run build
```

### 19.3. Copy Frontend

```bash
mkdir -p /opt/corvoicer/server/cmd/server/dist
rm -rf /opt/corvoicer/server/cmd/server/dist/*
cp -r /opt/corvoicer/web/dist/* /opt/corvoicer/server/cmd/server/dist/
```

### 19.4. Rebuild Backend

```bash
cd /opt/corvoicer/server
go build -o /opt/corvoicer/server-bin ./cmd/server/
```

### 19.5. Restart Service

```bash
systemctl restart corvoicer
```

On startup the server marks unfinished preparations for recovery. A slot stays blocked until the server can check and retire matching Ingress resources. The worker runs immediately and every ten seconds. Restore LiveKit API connectivity if the journal reports `broadcast stop still pending`. Never clear a reservation manually while its key may work.

### 19.6. Verify

```bash
systemctl status corvoicer
journalctl -u corvoicer -n 50
curl https://YOUR_DOMAIN/health
curl http://127.0.0.1:8080/health/ready
runuser -u corvoicer -- sqlite3 'file:/var/lib/corvoicer/corvoicer.db?mode=rw' \
  'PRAGMA query_only=ON; SELECT version FROM schema_migrations ORDER BY version;'
```

Expect versions 1 through 9. Repeat the [OBS](#165-check-whip-for-obs), [chat](#chat-upgrade-and-smoke-test) and [Cinema](#cinema-smoke-test) checks. Readiness checks SQLite and LiveKit room access. It does not test WHIP publishing.

---

## 20. Troubleshooting

### 20.1. Service Won't Start

```bash
# Check status
systemctl status SERVICE_NAME

# Detailed logs
journalctl -u SERVICE_NAME -n 100 --no-pager

# Check configuration
# For LiveKit:
livekit-server --config /etc/livekit/config.yaml --dev

# For Ingress:
INGRESS_CONFIG_FILE=/etc/livekit/ingress.yaml ingress
```

### 20.2. WebRTC Won't Connect

```bash
# Check UDP ports
nc -vzu YOUR_SERVER_IP 50000

# Check firewall
ufw status verbose

# LiveKit logs
journalctl -u livekit -f
```

### 20.3. Database Locked

```bash
# Check processes
lsof /var/lib/corvoicer/corvoicer.db

# Restart service
systemctl restart corvoicer
```

### 20.4. Enable Debug Logs

```bash
# Edit service
systemctl edit corvoicer
```

Add:

```ini
[Service]
Environment="LOG_LEVEL=debug"
```

Restart:

```bash
systemctl daemon-reload
systemctl restart corvoicer
journalctl -u corvoicer -f
```

### 20.5. Check SSL Certificate

```bash
# Certificate information
openssl s_client -connect YOUR_DOMAIN:443 -servername YOUR_DOMAIN < /dev/null 2>/dev/null | openssl x509 -noout -dates

# Check certbot certificate
certbot certificates
```

### 20.6. Restart All Services

```bash
systemctl restart redis-server livekit livekit-ingress corvoicer nginx
```

### 20.7. LiveKit (and Ingress) Crash-Loop: "could not resolve external IP"

**Symptom:** `livekit` restarts every ~30-40 seconds; through `Requires=livekit.service` in the ingress unit, `livekit-ingress` flaps too. `systemctl show livekit -p NRestarts` grows continuously. The journal shows:

```
could not validate RTC config: could not resolve external IP: context deadline exceeded
```

**Cause:** `rtc.use_external_ip: true` makes LiveKit resolve its public IP via STUN (UDP) on every startup. Some hosting providers block outgoing UDP to STUN ports (3478, 19302); startup then never succeeds. Nothing on the server itself needs to change for this to start happening.

**Check STUN reachability:**

```bash
apt install -y stun-client
stun stun.l.google.com:19302
```

A timeout (while other UDP traffic, e.g. DNS, works) indicates provider-level STUN filtering.

**Fix — pin the public IP statically** (requires the address to be assigned directly to the network interface, as in section 1):

1. In `/etc/livekit/config.yaml`, `rtc` section: replace `use_external_ip: true` with `node_ip: <SERVER_PUBLIC_IP>` and remove any `stun_servers`.
2. In `/etc/livekit/ingress.yaml`, `rtc_config` section: the same `node_ip` (see 20.9 — an empty `node_ip` there is broken too).
3. `systemctl restart livekit livekit-ingress corvoicer`.

**Notes:**

- In LiveKit 1.9.x the field is `rtc.node_ip`; `rtc.ip` fails with a yaml error ("field ip not found").
- If configs are patched by a script, re-apply `chown root:livekit` and `chmod 640` afterwards: an atomic rewrite (temp file + rename) recreates the config owned by `root:root`, and the `livekit` user can no longer read it — the service then exits silently.
- Alert on restart counters (`systemctl show ... -p ActiveState,NRestarts`): during the 2026-11-19 incident a ~37-second crash-loop ran for hours before anyone noticed.

### 20.8. OBS WHIP Fails Instantly After Start (HTTP 201, then Connecting -> Failed)

**Symptom:** OBS receives the WHIP `201` answer, but the connection fails within ~50 ms and no media packets are sent (`tcpdump -ni any udp portrange 60000-60100` stays empty during the attempt).

**Cause:** the SDP answer contains an IPv6 host candidate while the streamer has no IPv6 connectivity. OBS's WHIP stack (libdatachannel/libjuice) fails the whole session on such a candidate; browsers just ignore it, so voice rooms keep working.

**Fix — advertise IPv4 candidates only** in `/etc/livekit/ingress.yaml`:

```yaml
rtc_config:
  ips:
    excludes:
      - "::/0"
```

Restart `livekit-ingress` and verify that a WHIP answer contains only IPv4 candidates.

### 20.9. WHIP Returns 503 "timed out while waiting for ICE candidate gathering"

**Symptom:** every WHIP request fails with `503` after ~5 seconds; OBS reports an error after a noticeable delay.

**Cause:** ingress tries to gather server-reflexive candidates via STUN, but STUN is unreachable. In ingress 1.4.x this happens whenever `rtc_config.node_ip` is empty — even with `use_external_ip: false`, the `mediatransportutil` library silently substitutes built-in default STUN servers. Removing `stun_servers` from the config alone does NOT help.

**Fix:** set `rtc_config.node_ip: <SERVER_PUBLIC_IP>` (section 9.2), restart `livekit-ingress`. WHIP should answer `201` in well under a second, with host candidates for the public IP in the SDP answer.

### 20.10. Stream Slot Stays Occupied After OBS Stops

**Symptom:** the broadcaster cannot start a new stream — `409 STREAM_SLOT_OCCUPIED` — although OBS is closed; the room still reports an active stream.

**Cause** — The service holds the slot while awaiting Ingress deletion. Verify webhook delivery and the LiveKit control API. The service retries failed deletions on startup and every ten seconds. A missing `ingress_ended` can leave a disconnected source reserved until stop, revoke, exit, closure or expiry. Do not manually clear the slot while a key may still be usable.

**Check:**

```bash
# server side
journalctl -u corvoicer -f | grep webhook
# livekit -> corvoicer delivery
journalctl -u livekit -f | grep -i webhook
# webhook block present in the LiveKit config
grep -A4 '^webhook:' /etc/livekit/config.yaml
```

**Fix:** add the `webhook:` block from section 8.2 (with `api_key` matching an entry in `keys:` and `urls: ["https://YOUR_DOMAIN/api/v1/webhook/livekit"]`), restart `livekit`, and verify with section 16.6.

### 20.11. Corvoicer Exits at Startup With a Config Error

**Symptom:** the unit restarts repeatedly and the journal shows one of:

```
INVITE_TOKEN_SECRET is required
INVITE_TOKEN_SECRET must be at least 32 bytes
ADMIN_TOKEN is required and must be at least 8 bytes
configure only one of ADMIN_TOKEN and ADMIN_TOKENS
ADMIN_TOKENS must be a non-empty JSON array
invalid ROOM_DEFAULT_TTL "..."
```

**Cause:** the server validates its configuration in `config.Load` and refuses to start on a missing/too-short secret or an unparsable duration.

**Fix.** Check the unit and any organizer environment file from [section 7.3](#73-generate-admin_token). Set a signing secret of at least 32 bytes and exactly one of `ADMIN_TOKEN` and `ADMIN_TOKENS`. Each creation key needs at least 8 bytes. Check the Go duration (e.g. `24h`), allowed origins and trusted proxy CIDRs. After editing the unit, run `systemctl daemon-reload && systemctl restart corvoicer`.

---

## Upgrading chat and audio controls

Follow the [database upgrade procedure](#19-application-update) and refresh all clients. The SPA sends live text on `corvoicer.chat.v2` and saves messages over REST. It accepts legacy LiveKit chat events as plain text only. Old clients cannot read history through the retired GET route. Check that new marked messages from other participants play by default. Select **Off** in **Speech** and verify that playback stops. Reload and verify that **All marked messages** is selected again and history stays silent.

Test the microphone and speaker controls over HTTPS. The browser may restrict output devices. Speech uses an installed local voice and the system output. Confirm a matching voice and background playback on the actual device. No external speech service or credentials are required.

## Checklist

After completing all steps, verify:

- [ ] All services running: `systemctl status redis-server livekit livekit-ingress corvoicer nginx`
- [ ] Health endpoint responds: `curl https://YOUR_DOMAIN/health`
- [ ] Readiness endpoint responds on the host: `curl http://localhost:8080/health/ready` (section 16.2 — same-host only: Nginx answers `404` for `/health/ready` from the outside, exactly like for `/metrics`; external uptime monitors should use `/health`)
- [ ] Prometheus scrapes `localhost:8080/metrics`; alert rules loaded (section 17)
- [ ] Metrics are not exposed through Nginx: `curl -i https://YOUR_DOMAIN/metrics` answers `404` (section 17.1)
- [ ] LiveKit `webhook:` points at `https://YOUR_DOMAIN/api/v1/webhook/livekit` and responds `200` (section 16.6)
- [ ] HTTPS works: browser shows no certificate warnings
- [ ] Autostart enabled: `systemctl is-enabled redis-server livekit livekit-ingress corvoicer nginx`
- [ ] Firewall active: `ufw status`
- [ ] Backups configured: `crontab -l`
- [ ] Secrets securely saved

---

## Useful Commands

```bash
# View all logs in real-time
journalctl -f

# Resource usage
htop

# Disk space
df -h

# Network connections
ss -tunap

# Open files by process
lsof -p $(pgrep corvoicer)
```
