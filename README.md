<div align="center">
    <img src="ui/public/logo.svg" alt="" width="180" />
    <h1 align="center"><a href="https://github.com/hhftechnology/middleware-manager">middleware-manager</a></h1>
    <p><a href="https://forum.hhf.technology/c/docs/middleware-manager-docs/111">Documentation</a> · <a href="https://forum.hhf.technology">Community forum</a></p>

[![Docker](https://img.shields.io/docker/pulls/hhftechnology/middleware-manager?style=flat-square)](https://hub.docker.com/r/hhftechnology/middleware-manager)
![Stars](https://img.shields.io/github/stars/hhftechnology/middleware-manager?style=flat-square)
[![Discord](https://img.shields.io/discord/994247717368909884?logo=discord&style=flat-square)](https://discord.gg/HDCt9MjyMJ)

</div>

<h3 align="center">Comprehensive Middleware, Router, and Service Management for Traefik</h3>

<div align="center">
  <h5>

<img width="1920" height="1440" alt="dashboardV4" src="https://github.com/user-attachments/assets/3d05dc41-94a5-4167-a2d0-f0561c113902" />
<img width="1920" height="1440" alt="resources" src="https://github.com/user-attachments/assets/07efdb25-b012-4fd3-b0a4-32044806b9f2" />
<img width="1920" height="1440" alt="Resource-Manage-1_so" src="https://github.com/user-attachments/assets/0091c6a9-a3f4-4801-bacf-7a16915cfa13" />
<img width="1920" height="1440" alt="Resource-Manage_so" src="https://github.com/user-attachments/assets/904eae11-d79a-40f0-ba6b-edbbbe53a926" />
<img width="1920" height="1440" alt="Middleware_ManageV4" src="https://github.com/user-attachments/assets/0fd2b5f9-8f59-4f8d-a40d-a8243466a605" />
<img width="1920" height="1440" alt="Middleware-Config_so" src="https://github.com/user-attachments/assets/f35a6cd6-43f5-4a03-9000-14d98c5ffdab" />
<img width="1920" height="1440" alt="Services_ManageV4" src="https://github.com/user-attachments/assets/032d4cda-04d0-4957-95b7-7291c3a18228" />
<img width="1920" height="1440" alt="Security-Main_so" src="https://github.com/user-attachments/assets/31013be9-e6ed-4d8d-b316-49d4ccf6ef90" />
<img width="1920" height="1440" alt="Security-Setup_so" src="https://github.com/user-attachments/assets/6e903478-e5b9-4415-9b7d-7f00eea9aa43" />
<img width="1920" height="1440" alt="Security-1_so" src="https://github.com/user-attachments/assets/a6de3b5e-8317-45b8-be40-dd690f6990ac" />
<img width="1920" height="1440" alt="Security-2_so" src="https://github.com/user-attachments/assets/e31be3ea-6a02-4ac0-aa36-53fe0c112660" />
<img width="1920" height="1440" alt="Security-3_so" src="https://github.com/user-attachments/assets/553a2299-d25f-466f-a1d6-7088de65c8c8" />
<img width="1920" height="1440" alt="Security-4_so" src="https://github.com/user-attachments/assets/1a9697a6-9b17-4daa-ae4a-a9ad915e0864" />
<img width="1920" height="1440" alt="Security-5_so" src="https://github.com/user-attachments/assets/f724608f-8a17-4e73-a1b7-db7ea1cd1f80" />
<img width="1920" height="1440" alt="plugin_hubV4-1" src="https://github.com/user-attachments/assets/f45cecb9-3c9a-4d1b-a3b6-d9662bfc7ca8" />
<img width="1920" height="1440" alt="plugin_hubV4-2" src="https://github.com/user-attachments/assets/9389dd41-438f-423f-a5b6-4ccc109d2e80" />
<img width="1920" height="1440" alt="648shots_so" src="https://github.com/user-attachments/assets/27cfe275-df09-4cf9-a7e8-d7265cfc76ad" />
<img width="5852" height="2740" alt="diagram" src="https://github.com/user-attachments/assets/d69eecbd-0502-4057-94eb-97027c6c7202" />

      
  </h5>
</div>

## What's new in 5.0.0

- **Post-quantum TLS.** Traefik v3.8.2 negotiates the hybrid post-quantum key exchange `X25519MLKEM768` with any client that offers it, and Middleware Manager 5.0.0 keeps it that way. The hardened TLS and mutual TLS options it creates now leave Go's post-quantum defaults on, and one switch makes them post-quantum only: TLS 1.3 with `X25519MLKEM768`, so a client that cannot do it is refused at the handshake. Client certificates made here work over it. See [Post-quantum TLS](#post-quantum-tls).
- **Pangolin's configuration is never changed.** With nothing set in Middleware Manager, Traefik gets exactly what Pangolin serves, byte for byte. A resource under Pangolin's own mutual TLS keeps Pangolin's TLS settings; Middleware Manager will not apply its own TLS there and says so.
- **A new interface.** Nine screens, each with its own address, in light and dark, usable from the keyboard and checked for contrast.
- **CrowdSec with AppSec** on the resources you choose, using the maintained bouncer plugin. See [CrowdSec on individual resources](#crowdsec-on-individual-resources).
- **Quieter, clearer logs**, structured, with `LOG_LEVEL` honoured and each problem reported once.

The full list is in [CHANGELOG.md](CHANGELOG.md). Read its Migration section before upgrading from 4.x.

## Overview

Middleware Manager adds Traefik middlewares, custom services, router settings, plugins and mutual TLS to the routes Pangolin (or Traefik itself) already serves, from one web interface. Traefik reads its dynamic configuration from Middleware Manager instead of from Pangolin. Middleware Manager fetches Pangolin's configuration, adds what you set, and hands the result to Traefik. Take Middleware Manager out of Traefik's configuration and point Traefik back at Pangolin, and every router and service is exactly as Pangolin made it.

Keep the Middleware Manager container running. Traefik polls it every few seconds, so your additions last only while it answers.

### Who this is for

- People running Pangolin who want more than Pangolin's own settings on a resource: rate limits, IP allow lists, security headers, CrowdSec, geoblocking, client certificates.
- People running Traefik on its own who want to manage middlewares and services from a screen. Standalone mode is partial in 5.0.0 and is completed in 5.1.

### What you can do

- **Attach middlewares to a resource** from 34 ready templates or your own, in the order you choose.
- **Define custom services**: load balancer, weighted, mirroring and failover, from 20 templates.
- **Set a router's priority and request headers** per resource.
- **Turn on hardened TLS, post-quantum TLS, secure headers and mutual TLS** per resource.
- **Install and remove Traefik plugins** from the plugin catalogue, written to Traefik's static configuration.
- **Issue and revoke client certificates** from your own certificate authority.
- **See what Traefik runs**: its routers, services, middlewares and entry points, live.

## How Middleware Manager works

```
Pangolin ──(its Traefik configuration)──> Middleware Manager ──(merged configuration)──> Traefik
                                               │
                                     your additions, kept in SQLite
```

1. **Resources are discovered.** Every 30 seconds Middleware Manager reads the routers Pangolin serves and records one resource per router. A resource whose router disappears is marked disabled, not deleted, so its settings survive a router that comes back. You can delete a disabled resource from the Resources list.
2. **Traefik asks for its configuration.** Traefik's HTTP provider polls `/api/v1/traefik-config`. Middleware Manager fetches Pangolin's configuration and adds what you set:
   - the middlewares assigned to each resource, put in front of the router's own middlewares (Pangolin's authentication included), highest priority first;
   - a custom service, if you chose one, and every member of an assigned chain;
   - the router priority, if you set one;
   - the TLS options for hardened TLS and mutual TLS, and the secure headers middleware.
3. **Pangolin's objects are amended, never replaced.** Every key Pangolin sends is passed on, including ones Middleware Manager does not model. If something you set would replace an object Pangolin declares, such as a TLS option Pangolin already chose for a router, it is left out and reported. With nothing set, the answer is Pangolin's, byte for byte.
4. **What was left out is reported.** `GET /api/traefik-config/status` lists every setting that was not applied, with the resource, a code and the reason, and lists the resources under Pangolin's own mutual TLS. The interface shows the same on the resource's Security tab.
5. **A change reaches Traefik on its next poll.** Saving anything ends the cache, so with `pollInterval: 5s` a change is live within five seconds.

If Pangolin cannot be reached, Middleware Manager keeps serving the last configuration that worked rather than a weakened one.

---

## Quick start

### 1. Prerequisites

- **Traefik v3.2 or later.** The shipped templates need v3.2. Use **v3.8.2 or later** for post-quantum TLS; Traefik built with Go 1.24 or newer knows `X25519MLKEM768`, and v3.8.2 is the release checked here.
- **Pangolin**, if you deploy with it. Checked with Pangolin 1.28.3.
- **Docker** with Compose.
- A volume for Middleware Manager's database, and Traefik's static configuration folder mounted into both containers if you want to install plugins or use mutual TLS.

> **Keep port 3456 private.** Middleware Manager has no login in 5.0.0. Anyone who can reach its port can change what Traefik serves. Put it on the same Docker network as Traefik, do not route it through Traefik to the internet, and if you publish the port, publish it only on an address you trust, for example `127.0.0.1:3456:3456` behind an SSH tunnel or a VPN.

### 2. Deploy

#### Option A: with Pangolin (recommended)

Add Middleware Manager to the Compose file the Pangolin installer wrote, next to Pangolin, Gerbil and Traefik:

```yaml
middleware-manager:
  image: hhftechnology/middleware-manager:latest
  container_name: middleware-manager
  restart: unless-stopped
  volumes:
    - ./data:/data
    - ./config/middleware-manager:/app/config
    - ./config/traefik:/etc/traefik         # Traefik's static configuration folder
  environment:
    - ACTIVE_DATA_SOURCE=pangolin
    - PANGOLIN_API_URL=http://pangolin:3001/api/v1
    - TRAEFIK_API_URL=http://gerbil:8080     # Traefik's API, for the live view
    - TRAEFIK_STATIC_CONFIG_PATH=/etc/traefik/traefik_config.yml
    - DB_PATH=/data/middleware.db
    - PORT=3456
  ports:
    - "127.0.0.1:3456:3456"
```

`TRAEFIK_API_URL` feeds the Traefik live view and plugin status. In the installer's layout Traefik shares Gerbil's network, so its API answers as `gerbil:8080`; if your Traefik runs as its own service, use `http://traefik:8080`. Traefik's API must be on (`api.insecure: true`, as in the example below).

If Pangolin's `traefik.config_token` is set, Pangolin answers 401 without it. Enter the same token as the bearer token of the Pangolin data source in **Settings**.

#### Option B: with Traefik only (standalone)

Use this when Traefik is your only provider.

```yaml
middleware-manager:
  image: hhftechnology/middleware-manager:latest
  container_name: middleware-manager
  restart: unless-stopped
  volumes:
    - ./middleware_manager_data:/data
    - ./traefik_config/static:/etc/traefik
    - ./middleware_manager_config:/app/config
  environment:
    - ACTIVE_DATA_SOURCE=traefik
    - TRAEFIK_API_URL=http://traefik:8080
    - TRAEFIK_STATIC_CONFIG_PATH=/etc/traefik/traefik.yml
    - DB_PATH=/data/middleware.db
    - PORT=3456
  ports:
    - "127.0.0.1:3456:3456"
```

In this mode Middleware Manager reads the routers Traefik runs from `TRAEFIK_API_URL` and never contacts Pangolin. For each resource you give a middleware, a custom service, headers or a TLS setting, it serves a copy of that resource's router named `<router>-auth`, with the original's own middlewares kept and your additions applied, at one priority step above the original so it takes the traffic. Every middleware and service you create is also served on its own, so a router in your Docker labels or files can use it as `name@http`.

Standalone mode is partial in 5.0.0 and will be completed in 5.1.

#### Option C: `docker run`

```bash
docker run -d --name middleware-manager --restart unless-stopped \
  --network <the network Traefik and Pangolin are on> \
  -p 127.0.0.1:3456:3456 \
  -v "$PWD/data:/data" \
  -v "$PWD/config/middleware-manager:/app/config" \
  -v "$PWD/config/traefik:/etc/traefik" \
  -e ACTIVE_DATA_SOURCE=pangolin \
  -e PANGOLIN_API_URL=http://pangolin:3001/api/v1 \
  -e TRAEFIK_STATIC_CONFIG_PATH=/etc/traefik/traefik_config.yml \
  hhftechnology/middleware-manager:latest
```

#### Option D: build from source

You need Go 1.27, Node 22 and pnpm 10 (or `corepack enable`).

```bash
git clone https://github.com/hhftechnology/middleware-manager.git
cd middleware-manager
make build            # builds the UI and the binary
make docker-build     # or build the image
```

The binary serves the UI from `UI_PATH` (default `/app/ui/dist`); point it at `ui/dist` when you run it outside the container.

#### Image tags

`latest` follows releases. Until 5.0.0 is tagged, the 5.0.0 line is published as `dev-refactor`. Back up your database before trying it.

### 3. Point Traefik at Middleware Manager

In Traefik's static configuration (`traefik_config.yml` or `traefik.yml`), replace Pangolin's HTTP provider endpoint with Middleware Manager's:

```yaml
providers:
  http:
    endpoint: "http://middleware-manager:3456/api/v1/traefik-config"
    pollInterval: 5s
```

Restart Traefik. If the name `middleware-manager` does not resolve, find the container's address:

```bash
docker inspect -f '{{range.NetworkSettings.Networks}}{{.IPAddress}}{{end}}' middleware-manager
```

and use it in the endpoint, for example `http://172.17.1.3:3456/api/v1/traefik-config`.

To take Middleware Manager out again, point the endpoint back at Pangolin (`http://pangolin:3001/api/v1/traefik-config`) and restart Traefik.

#### Full Example `traefik_config.yml`

<details>
<summary>Click to view full example config</summary>

```yaml
accessLog:
    bufferingSize: 100
    fields:
        defaultMode: drop
        headers:
            defaultMode: drop
            names:
                Authorization: redact
                Content-Type: keep
                Cookie: redact
                User-Agent: keep
                X-Forwarded-For: keep
                X-Forwarded-Proto: keep
                X-Real-Ip: keep
        names:
            ClientAddr: keep
            ClientHost: keep
            DownstreamContentSize: keep
            DownstreamStatus: keep
            Duration: keep
            RequestMethod: keep
            RequestPath: keep
            RequestProtocol: keep
            RetryAttempts: keep
            ServiceName: keep
            StartUTC: keep
            TLSCipher: keep
            TLSVersion: keep
    filePath: /var/log/traefik/access.log
    filters:
        minDuration: 100ms
        retryAttempts: true
        statusCodes:
            - 200-299
            - 400-499
            - 500-599
    format: json
api:
    dashboard: true
    insecure: true
certificatesResolvers:
    letsencrypt:
        acme:
            caServer: https://acme-v02.api.letsencrypt.org/directory
            email: your-email@hhf.technology
            httpChallenge:
                entryPoint: web
            storage: /letsencrypt/acme.json
entryPoints:
    tcp-51821:
        address: :51821/tcp
        http:
            middlewares:
                - crowdsec@file
            tls:
                certResolver: letsencrypt
        transport:
            respondingTimeouts:
                readTimeout: 30m
    udp-51830:
        address: :51830/udp
    web:
        address: :80
    websecure:
        address: :443
        http:
            tls:
                certResolver: letsencrypt
        transport:
            respondingTimeouts:
                readTimeout: 30m
experimental:
    plugins:
        badger:
            moduleName: github.com/fosrl/badger
            version: v1.8.0
        crowdsec:
            moduleName: github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin
            version: v1.8.4
        geoblock:
            moduleName: github.com/PascalMinder/geoblock
            version: v0.3.9
        mtlswhitelist:
            moduleName: github.com/smerschjohann/mtlswhitelist
            version: v0.4.2
log:
    compress: true
    filePath: /var/log/traefik/traefik.log
    format: json
    level: INFO
    maxAge: 3
    maxBackups: 3
    maxSize: 100
ping:
    entryPoint: web
providers:
    file:
        filename: "/etc/traefik/dynamic_config.yml"
    http:
        endpoint: http://172.17.1.3:3456/api/v1/traefik-config
        pollInterval: 5s
serversTransport:
    insecureSkipVerify: true
```
</details>

The plugin versions above are the ones the shipped templates were checked against. Keep the badger version your Pangolin installer set if it differs. The shipped templates load on Traefik v3.2 and later.

### 4. First start

1. **Start the stack**: `docker compose up -d`.
2. **Open the interface** at `http://<host>:3456` (or through your tunnel).
3. **Test the data source**: in **Settings**, press **Test the saved connection** for Pangolin. The result reads the answer's own success flag, so a pass means Pangolin answered with a configuration.
4. **Check the overview**: the data source, and the routers, services and middlewares Traefik reports.
5. **Open Resources**: each Pangolin resource is listed within 30 seconds.
6. **Check readiness**: `curl http://<host>:3456/ready` answers 200 when the database and the data source both answer, and 503 naming the check that failed. `/health` only says the process is alive.

## Environment variables

| Variable | Default | What it does |
| --- | --- | --- |
| `ACTIVE_DATA_SOURCE` | the one chosen in Settings | `pangolin` or `traefik`. Unset keeps the choice made in the interface. |
| `PANGOLIN_API_URL` | `http://pangolin:3001/api/v1` | Pangolin's API, used on a fresh install. Once `config.json` exists, the address in Settings stands. |
| `TRAEFIK_API_URL` | found at start, else `http://traefik:8080` | Traefik's API, for the live view, plugin status and standalone mode. |
| `TRAEFIK_STATIC_CONFIG_PATH` | `/etc/traefik/traefik.yml` | Traefik's static configuration inside this container. Plugins are written here. |
| `TRAEFIK_CONF_DIR` | `/conf` | Where `resource-overrides.yml` is written when file output is on. |
| `ENABLE_FILE_CONFIG` | `false` | Also write this service's middlewares to a file for Traefik's file provider. |
| `MTLS_CERTS_ROOT` | `/etc/traefik` | The only folder certificate files may be written under. |
| `DB_PATH` | `/data/middleware.db` | The SQLite database. Back it up: it holds every setting and your certificate authority. |
| `CONFIG_DIR` | `/app/config` | Holds `config.json` and the templates files you keep. |
| `PORT` | `3456` | The port the API and interface listen on. |
| `UI_PATH` | `/app/ui/dist` | The built interface. |
| `PLUGIN_CATALOGUE_URL` | Traefik's public catalogue | A mirror of the plugin catalogue, for installs without internet access. |
| `CHECK_INTERVAL_SECONDS` | `30` | How often resources are read from the data source. |
| `SERVICE_INTERVAL_SECONDS` | `30` | How often services are read from the data source. |
| `GENERATE_INTERVAL_SECONDS` | `10` | How often the file output is written, when it is on. |
| `ALLOW_LOCAL_DATA_SOURCES` | `false` | Allow a data source on a loopback or link-local address, for Traefik on the host network. |
| `ALLOW_CORS` / `CORS_ORIGIN` | `false` / empty | Allow browser calls from other origins. With no `CORS_ORIGIN`, credentials are refused. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `DEBUG` | empty | `true` means debug logging, whatever `LOG_LEVEL` says. |

## Using the interface

The interface has nine screens. Each has its own address, so a link or a reload brings you back to the same place.

- **Overview**: the data source and its address, and the routers, services and middlewares Traefik reports per protocol.
- **Resources**: every resource read from Pangolin, active or disabled, with what Middleware Manager adds to it. Open one for its four tabs.
  - **Middlewares**: assign a middleware and its priority. A higher priority runs earlier, and all of them run before the router's own middlewares, Pangolin's authentication included. Middlewares from other providers, such as `crowdsec@file`, can be assigned too.
  - **Service**: keep Pangolin's service or send the resource to a custom one.
  - **Router**: set the router's priority and request headers. Entry points and TLS domains are shown as Pangolin set them.
  - **Security**: hardened TLS, mutual TLS and secure headers for this resource. If Pangolin's own mutual TLS covers the resource, this tab says so and offers nothing that would change Pangolin's TLS.
- **Middlewares**: every middleware, made here or from a template. Create one from a type or a template, edit its configuration as JSON, or delete it.
- **Services**: services read from Pangolin (read only), services made here and the shipped templates, which you can edit.
- **Plugins**: the plugin catalogue, and the plugins in Traefik's static configuration. Installing or removing one edits that file; Traefik loads plugins only when it starts, so restart Traefik afterwards.
- **Security**: three tabs, shared by every resource.
  - **TLS**: the post-quantum-only switch.
  - **Secure headers**: turn them on globally and set each header; then turn them on per resource.
  - **Mutual TLS**: the certificate folder, your certificate authority, client certificates and the default rules.
- **Traefik**: a live view of the routers, services, middlewares and entry points Traefik runs, with their status.
- **Settings**: the Pangolin and Traefik addresses and credentials, the connection tests, the static configuration path, and the running version.

Every list sorts by any column, and the resource, middleware, service and Traefik lists filter as you type. The interface works from the keyboard. It starts in your system's light or dark setting, and the switch at the bottom of the menu changes it.

### Common flows

**Add a rate limit to one resource**

1. Open **Middlewares** and open **Rate Limit**. Set `average` and `burst`, then save.
2. Open **Resources**, choose the resource, stay on **Middlewares**.
3. Choose **Rate Limit**, set a priority, and press **Add middleware**.
4. Within one poll, Traefik's router for that resource lists the rate limit first.

**Send a resource to a custom service**

1. Open **Services** and press **New service**, or open a shipped template such as **HTTP Service with Health Check** and set its servers.
2. Open the resource, choose the **Service** tab, choose the service and press **Use this service**.

**Protect a resource with client certificates**

1. Install the `mtlswhitelist` plugin from **Plugins** and restart Traefik.
2. In **Security**, **Mutual TLS**: set the certificate folder (inside `MTLS_CERTS_ROOT`, and mounted into Traefik at the same path), create the certificate authority, then turn mutual TLS on.
3. Create a client certificate for each device and download its `.p12` file. Import it as shown in [Importing a client certificate](#importing-a-client-certificate).
4. On the resource's **Security** tab, turn **Mutual TLS** on. A request without a certificate from your authority gets your refusal message instead of the site.

## Post-quantum TLS

A quantum computer able to break today's key exchange would let someone who records your traffic now read it later. The hybrid key exchange `X25519MLKEM768` combines classical X25519 with the post-quantum ML-KEM, so the connection stays private unless both are broken.

How it works with Middleware Manager:

- **On by default.** Go, and so Traefik, offers `X25519MLKEM768` first when a TLS option sets no curve list. Pangolin sets none, so Pangolin's routes already negotiate it with any modern browser. Middleware Manager's hardened TLS (`mm-tls-hardened`) and mutual TLS (`mm-mtls-verify`) options no longer replace that list with classical curves, so they negotiate it too.
- **Post-quantum only.** In **Security**, **TLS**, turn on **Post-quantum only**. Middleware Manager's options become TLS 1.3 with `curvePreferences: [X25519MLKEM768]`, and a client that cannot do the hybrid exchange is refused at the handshake. It applies to the resources that use hardened TLS or mutual TLS from Middleware Manager. Pangolin's own TLS options are never changed. Older browsers, curl builds on old OpenSSL, and many embedded clients cannot connect to those resources while it is on.
- **Mutual TLS over post-quantum.** Client certificates from your Middleware Manager authority are checked over the post-quantum handshake.

Checked live on Traefik v3.6.25 and v3.8.2: with the switch off, a default client negotiates `X25519MLKEM768` and classical clients still connect; with it on, classical clients are refused and post-quantum clients, with or without a client certificate, connect. Traefik v3.8.2 also accepts `SecP256r1MLKEM768` and `SecP384r1MLKEM1024` in a TLS option of your own; v3.6 rejects them and drops the router. To see what a connection negotiated, open the site in a current Chrome and look at the key exchange in the developer tools' Security panel.

## Middlewares

Middleware Manager ships 34 middleware templates. Each native one was assigned to a resource and checked with real requests through Traefik v3.2.5, v3.6.25 and v3.8.2.

| Kind | Templates |
| --- | --- |
| Authentication | Authelia, Authentik, Tiny Auth, Basic Auth, Digest Auth, JWT Authentication, MCP Auth (Forward Authentication) |
| Access | IP Allow List, Rate Limit, In-Flight Request Limiter, Pass TLS Client Certificate |
| Headers | Standard Security Headers, Custom Headers Example, MCP CORS Headers |
| Paths and redirects | Add Prefix, Strip Prefix, Strip Prefix Regex, Replace Path, Replace Path Regex, Redirect Regex, Redirect to HTTPS, Nextcloud WebDAV Redirect, MCP Redirect Regex |
| Traffic | Compress Response, Request/Response Buffering, Content Type Auto-Detector, Circuit Breaker, Retry Failed Requests, Custom Error Pages, gRPC Web |
| Chains | Security Chain (rate limit, then IP allow list), MCP Security Chain |
| Plugins | Crowdsec, Geoblock |

A template is a starting point: open it, change it, save it. Templates you change are never overwritten on upgrade, and new templates in a release are added to an existing install.

**Chains.** A chain lists other middlewares by id and is served with every member. Name a member with `@file` only if your own file provider declares it: with `ENABLE_FILE_CONFIG` off, Traefik finds no such middleware and drops every router using the chain. Middleware Manager serves it as written and warns about it in `/api/traefik-config/status`.

**Forward authentication.** Change each forward-auth template's `address` to your authentication server. The Tiny Auth and MCP templates set `trustForwardHeader: false`, so a client cannot supply the forwarded headers they check.

## Plugins

A plugin middleware needs two things: the plugin loaded in Traefik's static configuration, and a middleware that uses it.

1. **Install the plugin.** In **Plugins**, **Catalogue**, find the plugin and press **Install**. Middleware Manager adds it under `experimental.plugins` in the file at `TRAEFIK_STATIC_CONFIG_PATH`. You can also add it by hand.
2. **Restart Traefik.** Traefik loads plugins only when it starts. The **Installed** tab reminds you.
3. **Create the middleware.** Use the plugin's template or a new middleware of type plugin. The first key inside its configuration must be the name the plugin has under `experimental.plugins`.
4. **Assign it** to the resources that need it.

The plugins the shipped templates were checked with:

- **CrowdSec bouncer** (`github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin`, v1.8.4): see [CrowdSec on individual resources](#crowdsec-on-individual-resources).
- **Geoblock** (`github.com/PascalMinder/geoblock`, v0.3.9): set `countries` to the country codes to allow, or turn on `blackListMode` to block them instead. Set `allowLocalRequests: true` if requests from your own network should pass.
- **mtlswhitelist** (`github.com/smerschjohann/mtlswhitelist`, v0.4.2): used by Middleware Manager's mutual TLS. You do not assign it yourself; turning mutual TLS on does.
- **Badger** (`github.com/fosrl/badger`): Pangolin's own authentication. Keep the version Pangolin's installer set and do not remove it.

## CrowdSec on individual resources

CrowdSec's Traefik plugin can protect only the Pangolin resources you pick, instead of every site behind Traefik. Middleware Manager ships a **Crowdsec** template for the maintained plugin, [crowdsec-bouncer-traefik-plugin](https://plugins.traefik.io/plugins/6335346ca4caa9ddeffda116/crowdsec-bouncer-traefik-plugin), with CrowdSec's web application firewall (AppSec) turned on.

The older `traefik-crowdsec-bouncer` container (fbonalair) is deprecated and does not support AppSec. If a forwardAuth middleware of yours points at that container, follow the steps below, then assign **Crowdsec** in its place and remove the container.

1. **Run CrowdSec with AppSec.** Follow CrowdSec's [AppSec quickstart for Traefik](https://docs.crowdsec.net/docs/appsec/quickstart/traefik/): install the `crowdsecurity/appsec-virtual-patching` and `crowdsecurity/appsec-generic-rules` collections, and add the AppSec acquisition file so AppSec listens on port 7422. The template expects the CrowdSec container to be reachable as `crowdsec`, with its API on port 8080 and AppSec on port 7422.
2. **Create a bouncer key.**
   ```bash
   docker exec crowdsec cscli bouncers add traefik-bouncer -o raw
   ```
3. **Load the plugin in Traefik.** Add it to Traefik's static configuration, as in the full example above, and restart Traefik:
   ```yaml
   experimental:
     plugins:
       crowdsec:
         moduleName: github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin
         version: v1.8.4
   ```
   The name under `plugins` (`crowdsec` here) must match the first key inside the template's configuration. If you name the plugin `bouncer`, rename that key to `bouncer` too.
4. **Put the key in the template.** In Middleware Manager, open **Middlewares**, edit **Crowdsec**, and replace `crowdsecLapiKey` with the key from step 2. Check that `crowdsecLapiHost` and `crowdsecAppsecHost` match your CrowdSec container.
5. **Assign it to a resource.** Open **Resources**, choose the resource, and add **Crowdsec** to its middlewares. Repeat for each resource you want protected. Resources without it are not filtered. Among the middlewares you assign to a resource, a higher priority runs earlier.
6. **Check it works.** From an address outside the trusted ranges (see below), ban yourself for a few minutes and load the resource:
   ```bash
   docker exec crowdsec cscli decisions add --ip <your public IP> --duration 5m
   ```
   The resource answers 403 while resources without **Crowdsec** still load. Requesting `/.env` on the resource also answers 403, which shows AppSec is checking requests. Remove the ban with `cscli decisions delete --ip <your public IP>`.

Things to know before you rely on it:

- **Trusted ranges skip CrowdSec entirely.** The template lists the private ranges and `100.89.137.0/20`, part of Pangolin's default tunnel network, in `clientTrustedIPs`. Requests from those addresses are neither checked against bans nor sent to AppSec, so a test from your home network shows nothing. Change the list to suit your network.
- **CrowdSec fails closed.** A wrong bouncer key, or an AppSec component Traefik cannot reach, makes the resource answer 403 to every request from outside the trusted ranges. If you do not run AppSec, set `crowdsecAppsecEnabled: false`.
- **Do not also put CrowdSec on the entry point** if you want it per resource. A middleware listed under an entry point's `http.middlewares` in Traefik's static configuration runs for every router on that entry point.
- **gRPC and long-lived streams.** With AppSec on, the plugin blocks gRPC requests by default. The [plugin's documentation](https://github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin) explains `crowdsecAppsecUnreadableBodyBlock` and `crowdsecAppsecExcludedLocations` for those services.
- **Upgrading keeps your settings.** An existing installation keeps the Crowdsec middleware it already stored, including its key. Only new installations get the template with the key placeholder.

These steps were checked on Traefik v3.2, v3.6 and v3.8.2 with plugin v1.8.4 and CrowdSec v1.8.3.

## Importing a client certificate

Each client certificate downloads as a `.p12` file holding the certificate and its private key, protected by the file password you set when you created it.

Before you start:

- Move the file to the device over a channel you trust, such as AirDrop or a USB drive. Do not email it.
- Have the file password ready.
- For iOS and older systems that cannot open the modern format, create the certificate with **Older device format** ticked.

**Firefox** (its own certificate store, on every system)

1. Open **Settings**, then **Privacy & Security**.
2. Under **Certificates**, press **View Certificates**.
3. On **Your Certificates**, press **Import** and choose the `.p12` file.
4. Enter the file password.

Firefox asks which certificate to use the first time you open a protected site.

**Chrome and Edge on Windows, and Windows apps**

1. Double-click the `.p12` file. The Certificate Import Wizard opens.
2. Choose **Current User**, then **Next**.
3. Confirm the file, then **Next**.
4. Enter the file password. Tick **Mark this key as exportable** only if you need to back it up.
5. Choose **Automatically select the certificate store**, then **Next** and **Finish**.

**macOS: Safari, Chrome and Edge**

1. Double-click the `.p12` file. Keychain Access opens.
2. Choose the **login** keychain.
3. Enter the file password, and your macOS password if asked.

**iPhone and iPad**

1. Send the file to the device and tap it. iOS says **Profile Downloaded**.
2. Open **Settings** and tap **Profile Downloaded** near the top.
3. Tap **Install**, enter your passcode, then the file password, and tap **Install** again.

Safari presents the certificate when a protected site asks for it.

**Android**

1. Copy the file to the device.
2. Open **Settings**, then **Security** (on some devices **Biometrics and security**), then **Encryption & credentials**.
3. Tap **Install a certificate**, then **VPN & app user certificate**.
4. Choose the file, enter the file password and give the certificate a name.

Menu names differ between Android versions and makers.

Keeping certificates safe:

- Use a different, strong file password for each certificate.
- Revoke a certificate in **Security**, **Mutual TLS** as soon as its device is lost.
- Your certificate authority lives in Middleware Manager's database. Back up `DB_PATH`; a lost authority cannot be recovered, and every certificate it issued would have to be replaced.
- Note each certificate's expiry date and issue a new one before it lapses.

## Troubleshooting

- **A setting does not take effect.** `curl http://<host>:3456/api/traefik-config/status` lists every override that was not applied, with a code and the reason:
  - `pangolin_mtls`: Pangolin's own mutual TLS covers the resource, so Middleware Manager leaves its TLS as Pangolin set it.
  - `upstream_tls_options`: Pangolin already chose TLS options for the router.
  - `router_without_tls`: the router does not use TLS, so there is nothing to harden.
  - `name_in_use`: Pangolin already declares an object with that name.
  - `file_provider_reference`: a chain names a member with `@file` while file output is off.
- **Traefik logs a provider error.** Check that Traefik can reach the endpoint in its HTTP provider, and that `/ready` on Middleware Manager answers 200.
- **A plugin does not load.** Check that `TRAEFIK_STATIC_CONFIG_PATH` is the file Traefik reads, mounted into both containers, then restart Traefik. The plugin's name under `experimental.plugins` must match the first key in the middleware's configuration.
- **Pangolin answers 401.** Pangolin's `traefik.config_token` is set; enter it as the Pangolin data source's bearer token in **Settings**.
- **More detail.** Set `LOG_LEVEL=debug`. Each line carries named fields, and a failed request's line carries the request id the error body shows.

## Development

```bash
make dev        # the API on :3456
make dev-ui     # the interface on :3000, calling the API on :3456 (MM_BACKEND changes it)
make test       # Go tests with the coverage floors
make lint       # Go lint
make lint-ui    # interface type check, lint and style rules
make test-ui    # interface unit tests
make e2e        # browser tests against the real binary
```

The interface is React with TypeScript, built with Vite and pnpm on a vendored copy of the YADS design system in `ui/src/design-system`. Styling uses the design system's semantic tokens only; `pnpm run check:ui` fails on inline styles and raw colours.

## Documentation

Maintainer documentation lives in a private repository.

## Inspiration 

Api shim was ispired by @AstralDestiny. We love her. she is a gem of a dev and always be a friend.
https://github.com/AstralDestiny
https://gitlab.com/Astra.Destiny

## License

MIT License
