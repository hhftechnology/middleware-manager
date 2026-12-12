<div align="center">
    <h1 align="center"><a href="https://github.com/hhftechnology/middleware-manager-traefik">Traefik/Pangolin Middleware Manager</a></h1>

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

## Overview

Middleware Manager lets you attach Traefik middlewares, manage custom services, tune routers, and control plugins/mTLS from a single UI. It works with **Pangolin** or directly with **Traefik** as the data source and automatically generates Traefik dynamic configuration in api and creates an override api. it will not disturb the original api(if you revert the original api in the traefik file it will restore all default router and services.

## Middleware-Manager container has to be kept running in order to keep the overide middleware deployed. 

### Who this is for

*   Operators deploying with Pangolin or standalone Traefik.
*   Platform teams managing routers, services, plugins, and mTLS.
*   Contributors extending the Go API or React/Vite UI.

### What you can do

*   **Discover resources** from Pangolin or Traefik and override routers/services safely.
*   **Create and assign Traefik middlewares** with priorities and templates.
*   **Define custom services** (load balancer, weighted, mirroring, failover).
*   **Install/manage plugins** (writes to Traefik static config) and restart Traefik as needed.
*   **Enable mTLS** via the `mtlswhitelist` plugin with per-resource rules.
*   **Inspect Traefik routers/services/middlewares** via the built-in explorer.

---

## Quick Start Guide

### 1. Prerequisites

*   Traefik v2/v3 reachable from Middleware Manager.
*   Docker runtime for the provided containers.
*   Mount points for database and Traefik rules.

### 2. Choose Deployment Path

#### Option A: Deploy with Pangolin (Recommended)

Use this when Pangolin already manages Traefik and you want Middleware Manager to add middlewares, custom services, and plugin/mTLS control.

```yaml
middleware-manager:
  image: hhftechnology/middleware-manager:latest
  volumes:
    - ./data:/data
    - ./config/middleware-manager:/app/config
    - ./config/traefik:/etc/traefik         # Must match Traefik's static config dir
  environment:
    - ACTIVE_DATA_SOURCE=pangolin
    - PANGOLIN_API_URL=http://pangolin:3001/api/v1
    - TRAEFIK_STATIC_CONFIG_PATH=/etc/traefik/traefik_config.yml # Path inside container
    - TRAEFIK_CONF_DIR=/conf
    - DB_PATH=/data/middleware.db
    - PORT=3456
  ports:
    - "3456:3456"
```

#### Option B: Deploy with Traefik (Standalone)

Use this when Traefik is your only provider and you want Middleware Manager to own dynamic config and plugins/mTLS.

```yaml
middleware-manager:
  image: hhftechnology/middleware-manager:latest
  volumes:
    - ./middleware_manager_data:/data
    - ./traefik_config/static:/etc/traefik  # Must match Traefik's static config dir
    - ./middleware_manager_config:/app/config
  environment:
    - ACTIVE_DATA_SOURCE=traefik
    - TRAEFIK_API_URL=http://traefik:8080
    - TRAEFIK_CONF_DIR=/conf
    - TRAEFIK_STATIC_CONFIG_PATH=/etc/traefik/traefik.yml
    - DB_PATH=/data/middleware.db
    - PORT=3456
  ports:
    - "3456:3456"
```

**Note:** Ensure `TRAEFIK_STATIC_CONFIG_PATH` points to the static file *inside the Middleware Manager container*. If the path is wrong, plugin install/removal will fail silently.

In this mode Middleware Manager reads the routers Traefik runs from `TRAEFIK_API_URL` and never contacts Pangolin. For each resource you give a middleware, a custom service, headers or a TLS setting, it serves a copy of that resource's router named `<router>-auth`, with the original's own middlewares kept and your additions applied, at one priority step above the original so it takes the traffic. Every middleware and service you create is also served on its own, so a router in your Docker labels or files can use it as `name@http`.

Standalone mode is partial in 5.0.0 and will be completed in 5.1.

### 3. Configure Traefik Static Config

To allow Middleware Manager to dynamically update Traefik, you **must** configure the HTTP provider in your `traefik_config.yml` (or `traefik.yml`).

Replace any existing Pangolin endpoints with the Middleware Manager API endpoint:

```yaml
providers:
  http:
    endpoint: "http://middleware-manager:3456/api/v1/traefik-config"
    pollInterval: 5s
```

**Troubleshooting Connection:**
If the container name `middleware-manager` is not reachable (e.g., DNS issues), find the container's IP address:

```bash
docker inspect -f '{{range.NetworkSettings.Networks}}{{.IPAddress}}{{end}}' middleware-manager
```

Then use the IP in your config:
```yaml
endpoint: "http://172.17.1.3:3456/api/v1/traefik-config"
```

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

### 4. First Boot Checklist

1.  **Start the stack**: Run `docker compose up -d`.
2.  **Open the UI**: Navigate to `http://<host>:3456`.
3.  **Test Connection**: Go to **Settings → Test Connection** for the active data source.
4.  **Verify Dashboard**: Check that Routers/Services/Middlewares counts are loaded.
5.  **Explore**: Visit **Resources** and open any resource to confirm router details.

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

## Documentation

Maintainer documentation lives in a private repository.

## Development

### Backend
```bash
go run main.go
# Build: go build -o middleware-manager main.go
```

### Frontend
```bash
cd ui
cp src/package.json .
npm install
npm start
```

## Inspiration 

Api shim was ispired by @AstralDestiny. We love her. she is a gem of a dev and always be a friend.
https://github.com/AstralDestiny
https://gitlab.com/Astra.Destiny

## License

MIT License
