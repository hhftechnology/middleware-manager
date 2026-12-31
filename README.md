<div align="center">
  <img src="ui/public/logo.svg" alt="" width="180" />
  <h1><a href="https://github.com/hhftechnology/middleware-manager">middleware-manager</a></h1>
  <p><b>Rate limits, CrowdSec, geoblocking, security headers, client certificates and post-quantum TLS<br/>for every Pangolin resource, from one screen, without touching a YAML file.</b></p>
  <p>
    <a href="#try-it-in-five-minutes">Try it in five minutes</a> ·
    <a href="#a-tour">Take the tour</a> ·
    <a href="https://forum.hhf.technology/c/docs/middleware-manager-docs/111">Documentation</a> ·
    <a href="https://forum.hhf.technology">Community forum</a>
  </p>

[![Docker](https://img.shields.io/docker/pulls/hhftechnology/middleware-manager?style=flat-square)](https://hub.docker.com/r/hhftechnology/middleware-manager)
![Stars](https://img.shields.io/github/stars/hhftechnology/middleware-manager?style=flat-square)
[![Discord](https://img.shields.io/discord/994247717368909884?logo=discord&style=flat-square)](https://discord.gg/HDCt9MjyMJ)

</div>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/01-dashboard.webp">
  <img src="docs/screenshots/light/01-dashboard.webp" alt="The Middleware Manager dashboard: resource, middleware, service and plugin counts, the data source, entry points, and the health of HTTP, TCP and UDP routers, services and middlewares">
</picture>

<p align="center"><sub>Every picture here follows your GitHub theme: switch between light and dark to see the other one.</sub></p>

## Why Middleware Manager

Pangolin gives each of your sites a route through Traefik. Traefik can do far more with that route than Pangolin's own settings offer: limit how fast clients can call it, block countries, ask CrowdSec about each visitor, add security headers, ask for a client certificate. Doing that by hand means writing Traefik's dynamic configuration, getting the names right, and keeping it in step with Pangolin.

Middleware Manager does that part for you:

- **Pick a resource, pick what it needs, press Add.** 35 middleware templates are available, from Authelia, Authentik and Anubis to rate limits, IP allow lists, CrowdSec and Geoblock.
- **Pangolin stays in charge.** With nothing set in Middleware Manager, Traefik gets exactly what Pangolin serves, byte for byte. Pangolin's own mutual TLS is never touched. Take Middleware Manager out and every route is as Pangolin made it.
- **See what Traefik runs.** A live view of routers, services, middlewares and entry points, and a dashboard that shows at a glance whether anything is failing.
- **Post-quantum ready.** Your TLS settings keep the hybrid `X25519MLKEM768` key exchange on, and one switch makes them post-quantum only.
- **Light and dark, on a laptop or a phone**, usable from the keyboard and checked for contrast.

It is for people running Pangolin who want more than Pangolin's own settings on a resource. Running Traefik without Pangolin? Middleware Manager can read Traefik directly too; that standalone mode is partial in 5.0.0 and is completed in 5.1.

## What's new in 5.0.0

- **Post-quantum TLS.** Traefik v3.8.2 negotiates the hybrid post-quantum key exchange `X25519MLKEM768` with any client that offers it, and Middleware Manager 5.0.0 keeps it that way. The hardened TLS and mutual TLS options it creates now leave Go's post-quantum defaults on, and one switch makes them post-quantum only: TLS 1.3 with `X25519MLKEM768`, so a client that cannot do it is refused at the handshake. Client certificates made here work over it. See [Post-quantum TLS](#post-quantum-tls).
- **Pangolin's configuration is never changed.** With nothing set in Middleware Manager, Traefik gets exactly what Pangolin serves, byte for byte. A resource under Pangolin's own mutual TLS keeps Pangolin's TLS settings; Middleware Manager will not apply its own TLS there and says so.
- **A new interface.** Nine screens, each with its own address, in light and dark, usable from the keyboard and checked for contrast.
- **CrowdSec with AppSec** on the resources you choose, using the maintained bouncer plugin. See [CrowdSec on individual resources](#crowdsec-on-individual-resources).
- **Quieter, clearer logs**, structured, with `LOG_LEVEL` honoured and each problem reported once.

The full list is in [CHANGELOG.md](CHANGELOG.md). Read its Migration section before upgrading from 4.x.

## Try it in five minutes

You need Pangolin with Traefik v3.2 or later (v3.8.2 or later for post-quantum TLS) and Docker Compose.

**1. Add Middleware Manager** to the Compose file the Pangolin installer wrote, next to Pangolin, Gerbil and Traefik:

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
    - ADMIN_TOKEN=<a long random value>      # what you sign in with
  ports:
    - "127.0.0.1:3456:3456"
```

`ADMIN_TOKEN` protects the web UI and the API: the UI asks for it, and a script sends it as `Authorization: Bearer <token>`. Make it at least 16 characters, for example with `openssl rand -hex 24`, and different from `PROVIDER_TOKEN`. A change made from the UI is refused when the browser says it came from a page on another origin, so another site, or another subdomain of yours, cannot make it with your session; list an origin in `CORS_ORIGIN`, with `ALLOW_CORS` on, to allow it. To keep it out of the environment, put it in a file such as a Docker secret and set `ADMIN_TOKEN_FILE` to its path. Without an admin token the UI needs no sign-in, and creating, renewing or revoking certificates and downloading a client certificate are refused.

`TRAEFIK_API_URL` feeds the Traefik live view and plugin status. In the installer's layout Traefik shares Gerbil's network, so its API answers as `gerbil:8080`; if your Traefik runs as its own service, use `http://traefik:8080`. Traefik's API must be on (`api.insecure: true`, as in the [full example](#a-full-example-of-traefiks-static-configuration) further down).

If Pangolin's `traefik.config_token` is set, Pangolin answers 401 without it. Enter the same token as the bearer token of the Pangolin data source in **Settings**.

**2. Point Traefik at it.** In Traefik's static configuration (`traefik_config.yml` or `traefik.yml`), replace Pangolin's HTTP provider endpoint with Middleware Manager's:

```yaml
providers:
  http:
    endpoint: "http://middleware-manager:3456/api/v1/traefik-config"
    pollInterval: 5s
```

If the name `middleware-manager` does not resolve, find the container's address:

```bash
docker inspect -f '{{range.NetworkSettings.Networks}}{{.IPAddress}}{{end}}' middleware-manager
```

and use it in the endpoint, for example `http://172.17.1.3:3456/api/v1/traefik-config`.

If Pangolin's API needs a token, also set `PROVIDER_TOKEN` on Middleware Manager to a long random value, and have Traefik send it, so the configuration that token protects at Pangolin is not open to anyone else here:

```yaml
providers:
  http:
    endpoint: "http://middleware-manager:3456/api/v1/traefik-config"
    pollInterval: 5s
    headers:
      Authorization: "Bearer <the PROVIDER_TOKEN value>"
```

Without `PROVIDER_TOKEN` the endpoint answers anyone who reaches port 3456, as Pangolin's own endpoint does, and Middleware Manager says so in its log at start and on the Settings page when Pangolin's data source has a credential.

To take Middleware Manager out again, point the endpoint back at Pangolin (`http://pangolin:3001/api/v1/traefik-config`) and restart Traefik.

**3. Start it and open it.** Start Middleware Manager, then restart Traefik so it reads the new endpoint:

```bash
docker compose up -d
docker compose restart traefik
```

Open `http://<host>:3456`. Your Pangolin resources appear under **Resources** within 30 seconds. Choose one, add **Rate Limit** on its **Middlewares** tab, and Traefik applies it within five seconds.

> **Keep port 3456 private.** Set `ADMIN_TOKEN`, so the UI and the API ask for it. Without it anyone who can reach the port can change what Traefik serves. Either way, put the service on the same Docker network as Traefik, publish the port only on `127.0.0.1` as the examples do, and reach it through an SSH tunnel. For a VPN, publish it on the host's VPN address instead, such as `10.8.0.1:3456:3456`, since a VPN client cannot reach `127.0.0.1`; SECURITY.md has the details. Traefik reads its configuration over the Docker network, so publishing the port on `127.0.0.1` does not affect it. If you route the UI through Traefik, put an authentication middleware in front of it too.

<details>
<summary><b>Before you start: what you need</b></summary>

- **Traefik v3.2 or later.** The shipped templates need v3.2. Use **v3.8.2 or later** for post-quantum TLS; Traefik built with Go 1.24 or newer knows `X25519MLKEM768`, and v3.8.2 is the release checked here.
- **Pangolin**, if you deploy with it. Checked with Pangolin 1.28.3.
- **Docker** with Compose.
- A volume for Middleware Manager's database, and Traefik's static configuration folder mounted into both containers if you want to install plugins or use mutual TLS.

</details>

<details>
<summary><b>Other ways to run it: Traefik on its own (standalone)</b></summary>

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
    - ADMIN_TOKEN=<a long random value>
  ports:
    - "127.0.0.1:3456:3456"
```

In this mode Middleware Manager reads the routers Traefik runs from `TRAEFIK_API_URL` and never contacts Pangolin. For each resource you give a middleware, a custom service, headers or a TLS setting, it serves a copy of that resource's router named `<router>-auth`, with the original's own middlewares kept and your additions applied, at one priority step above the original so it takes the traffic. Every middleware and service you create is also served on its own, so a router in your Docker labels or files can use it as `name@http`.

**Standalone mTLS migration required.** Traefik can fall back to the original router whenever a higher-priority copy fails. The TLS option alone allows a missing client certificate. Put the same client check on the original **before upgrading** or enabling a resource. Schedule a maintenance window. A reference to a middleware that has not been published yet will temporarily disable the route.

1. Sync the router and copy the resource ID from its Security tab. Install the supported plugin and configure the CA as described below.
2. In the original file or Docker labels, set both references together. Replace the placeholders, retain any existing middlewares after the guard, and cover every HTTPS route for the hostname. Keep plain HTTP limited to redirects.

   ```yaml
   labels:
     - "traefik.http.routers.<router>.tls.options=mm-mtls-verify@http"
     - "traefik.http.routers.<router>.middlewares=<resource-id>-mtlsauth@http,<existing-middlewares>"
   ```

3. Enable mutual TLS on the resource. Verify both routers in Traefik and test with and without a client certificate. A missing or incorrect guard on an original referencing the shared option causes Middleware Manager to withhold that option **for all standalone consumers** until corrected. Check `standalone_tls_option` in `/api/traefik-config/status`. Middleware Manager cannot modify routes in your own providers. Removing the references outside the app can expose the origin immediately.
4. To intentionally return to ordinary HTTPS, remove both references together in the original configuration first. Then disable the resource or global setting. The app refuses changes that would leave the original depending on removed definitions. Hardening alone uses `mm-tls-hardened@http`.

</details>

<details>
<summary><b>Other ways to run it: docker run</b></summary>

Make the admin token first and keep it: you sign in to Middleware Manager with it, and it is shown nowhere else.

```bash
ADMIN_TOKEN="$(openssl rand -hex 24)"
echo "$ADMIN_TOKEN"   # keep this somewhere safe
docker run -d --name middleware-manager --restart unless-stopped \
  --network <the network Traefik and Pangolin are on> \
  -p 127.0.0.1:3456:3456 \
  -v "$PWD/data:/data" \
  -v "$PWD/config/middleware-manager:/app/config" \
  -v "$PWD/config/traefik:/etc/traefik" \
  -e ACTIVE_DATA_SOURCE=pangolin \
  -e PANGOLIN_API_URL=http://pangolin:3001/api/v1 \
  -e TRAEFIK_STATIC_CONFIG_PATH=/etc/traefik/traefik_config.yml \
  -e ADMIN_TOKEN="$ADMIN_TOKEN" \
  hhftechnology/middleware-manager:latest
```

</details>

<details>
<summary><b>Other ways to run it: build from source</b></summary>

You need Go 1.27, Node 22 and pnpm 10 (or `corepack enable`).

```bash
git clone https://github.com/hhftechnology/middleware-manager.git
cd middleware-manager
make build            # builds the UI and the binary
make docker-build     # or build the image
```

The binary serves the UI from `UI_PATH` (default `/app/ui/dist`); point it at `ui/dist` when you run it outside the container.

</details>

<details>
<summary><b>Image tags</b></summary>

`latest` follows the `main` branch. Each release is also published under its own version, such as `v5.0.0`, and gets a GitHub release listing the pull requests it brought in. Until 5.0.0 is tagged, the 5.0.0 line is published as `dev-refactor`. Back up your database before trying it.

</details>

<details>
<summary><b>A full example of Traefik's static configuration</b></summary>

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
            moduleName: github.com/hhftechnology/mtlswhitelist
            version: v0.5.0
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

The plugin versions above are the ones the shipped templates were checked against. Keep the badger version your Pangolin installer set if it differs. The shipped templates load on Traefik v3.2 and later.

</details>

<details>
<summary><b>First start, step by step</b></summary>

1. **Start the stack**: `docker compose up -d`.
2. **Open the interface** at `http://<host>:3456` (or through your tunnel).
3. **Test the data source**: in **Settings**, press **Test the saved connection** for Pangolin. The result reads the answer's own success flag, so a pass means Pangolin answered with a configuration.
4. **Check the dashboard**: the data source, and the routers, services and middlewares Traefik reports.
5. **Open Resources**: each Pangolin resource is listed within 30 seconds.
6. **Check readiness**: `curl http://<host>:3456/ready` answers 200 when the database and the data source both answer, and 503 naming the check that failed. `/health` only says the process is alive.

</details>

## A tour

Nine screens, each with its own address, so a link or a reload brings you back to the same place. Every list sorts by any column, and the resource, middleware, service and Traefik lists filter as you type. Everything works from the keyboard, and the interface starts in your system's light or dark setting; the switch at the bottom of the menu changes it.

### Dashboard

How many resources, middlewares, services and plugins you have, where the configuration comes from, Traefik's entry points, and whether its routers, services and middlewares are healthy, per protocol. Each ring links to the matching list in the live Traefik view. When something fails, the ring says so:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/19-dashboard-sample-problems.webp">
  <img src="docs/screenshots/light/19-dashboard-sample-problems.webp" alt="The dashboard with sample warnings and errors on the HTTP routers, services and middlewares">
</picture>

<sub>This picture uses sample warnings and errors, so you can see what a problem looks like.</sub>

### Resources

Every resource read from Pangolin, active or disabled, with what Middleware Manager adds to it.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/02-resources.webp">
  <img src="docs/screenshots/light/02-resources.webp" alt="The Resources list: each Pangolin resource with its host, status and the middlewares added to it">
</picture>

**Browser gateways.** Pangolin serves an SSH, VNC or RDP resource used from the browser as several routers on one host: the gateway page, its assets, and the `/gateway/ssh` (or `vnc`, `rdp`) path the session itself runs on. While the gateway is in maintenance mode, Pangolin serves two maintenance routers in their place. The list shows such a gateway once, as `Browser gateway, SSH` with its number of routers, and opens to its routers. Each router keeps its own middlewares, so Pangolin's 20 resources are 20 rows here even when they are 28 routers. **Not on every router** on a gateway's row means a middleware runs on some of its routers only. A middleware on the gateway page alone does not protect the session path.

On a gateway router's **Middlewares** tab, the **Browser gateway** block lists the gateway's routers and where each middleware is missing. **Apply a middleware to every router** shows which routers it will change before you apply it, leaves a router that already has it at its own priority, and changes all of them or none. **Add to the other routers** and **Remove from every router** do the same for a middleware already on the gateway. Assigning on one router alone works as before. It works the same for a middleware from another provider, such as `crowdsec@file` from your own file provider, so a selective CrowdSec covers the session path and the assets, not only the page. The same is available as `POST /api/browser-gateways/{id}/middlewares` (`middleware_id`) and `DELETE /api/browser-gateways/{id}/middlewares/{middlewareId}`, and for another provider's middleware `POST /api/browser-gateways/{id}/external-middlewares` (`middleware_name`, such as `crowdsec@file`) and `DELETE /api/browser-gateways/{id}/external-middlewares/{name}`. `?dry_run=true` answers with the change and a `revision` without making it; send that `revision` back (in the body, or `?revision=` on a removal) and the change is refused with 409, changing nothing, if the gateway's routers or their middlewares no longer match the preview. `{id}` is Pangolin's resource id, the number in `bg-r<id>-...`.

Open a resource for its four tabs.

**Middlewares.** Assign a middleware and its priority. A higher priority runs earlier, and all of them run before the router's own middlewares, Pangolin's authentication included. Equal priorities always run in the same order: the middlewares made here first, then those from other providers, each group by name. Middlewares from other providers, such as `crowdsec@file`, can be assigned too. When Traefik's static configuration puts middlewares on the resource's entry point, the tab lists them under **Added by Traefik's entry point**: Traefik runs them first on every router of that entry point. Assigning the same one again is refused, because Traefik would run it twice.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/03-resource-middlewares.webp">
  <img src="docs/screenshots/light/03-resource-middlewares.webp" alt="A resource's Middlewares tab: Rate Limit and Standard Security Headers from Middleware Manager, and crowdsec@file from another provider, each with its priority">
</picture>

**Service.** Keep Pangolin's service or send the resource to one made here.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/04-resource-service.webp">
  <img src="docs/screenshots/light/04-resource-service.webp" alt="A resource's Service tab, choosing between Pangolin's service and a custom one">
</picture>

**Router.** Set the router's priority and request headers. Entry points and TLS domains are shown as Pangolin set them.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/05-resource-router.webp">
  <img src="docs/screenshots/light/05-resource-router.webp" alt="A resource's Router tab with its priority, request headers, entry points and TLS domains">
</picture>

**Security.** Hardened TLS, mutual TLS and secure headers for this resource.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/06-resource-security.webp">
  <img src="docs/screenshots/light/06-resource-security.webp" alt="A resource's Security tab with hardened TLS, mutual TLS and secure headers">
</picture>

If Pangolin's own mutual TLS covers the resource, the tab says so and offers nothing that would change Pangolin's TLS:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/07-resource-security-pangolin-mtls.webp">
  <img src="docs/screenshots/light/07-resource-security-pangolin-mtls.webp" alt="The Security tab of a resource under Pangolin's own mutual TLS, explaining that Pangolin's TLS settings are kept">
</picture>

### Middlewares

Every middleware, made here or from a template. Create one from a type or a template, edit its configuration, or delete it.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/08-middlewares.webp">
  <img src="docs/screenshots/light/08-middlewares.webp" alt="The Middlewares list with the shipped templates">
</picture>

<table>
<tr>
<td width="50%"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/09-middleware-edit.webp">
  <img src="docs/screenshots/light/09-middleware-edit.webp" alt="Editing the Rate Limit middleware">
</picture></td>
<td width="50%"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/10-middleware-new.webp">
  <img src="docs/screenshots/light/10-middleware-new.webp" alt="Creating a new middleware from a type or a template">
</picture></td>
</tr>
<tr><td align="center"><sub>Editing a middleware</sub></td><td align="center"><sub>Creating one from a type or a template</sub></td></tr>
</table>

### Services

Services read from Pangolin (read only), services made here, and 20 templates for load balancers, weighted, mirroring and failover services.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/11-services.webp">
  <img src="docs/screenshots/light/11-services.webp" alt="The Services list: Pangolin's services, custom services and templates">
</picture>

### Plugins

The plugin catalogue, and the plugins in Traefik's static configuration. Installing or removing one edits that file; restart Traefik afterwards, because it loads plugins only when it starts.

<table>
<tr>
<td width="50%"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/12-plugins-catalogue.webp">
  <img src="docs/screenshots/light/12-plugins-catalogue.webp" alt="The plugin catalogue with a search box, and an Install button on each plugin not yet installed">
</picture></td>
<td width="50%"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/13-plugins-installed.webp">
  <img src="docs/screenshots/light/13-plugins-installed.webp" alt="The plugins installed in Traefik's static configuration">
</picture></td>
</tr>
<tr><td align="center"><sub>The catalogue. This picture shows the test catalogue the browser tests use; yours lists the plugins from plugins.traefik.io.</sub></td><td align="center"><sub>Installed plugins</sub></td></tr>
</table>

### Security

Settings shared by every resource: the post-quantum-only switch, secure headers, and mutual TLS with your own certificate authority and client certificates.

<table>
<tr>
<td width="33%"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/14-security-tls.webp">
  <img src="docs/screenshots/light/14-security-tls.webp" alt="The TLS tab with the post-quantum-only switch">
</picture></td>
<td width="33%"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/15-security-headers.webp">
  <img src="docs/screenshots/light/15-security-headers.webp" alt="The Secure headers tab">
</picture></td>
<td width="33%"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/16-security-mtls.webp">
  <img src="docs/screenshots/light/16-security-mtls.webp" alt="The Mutual TLS tab with the certificate authority and client certificates">
</picture></td>
</tr>
<tr><td align="center"><sub>TLS</sub></td><td align="center"><sub>Secure headers</sub></td><td align="center"><sub>Mutual TLS</sub></td></tr>
</table>

### Traefik live view and Settings

<table>
<tr>
<td width="50%"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/17-traefik-routers.webp">
  <img src="docs/screenshots/light/17-traefik-routers.webp" alt="The live view of Traefik's routers with their status">
</picture></td>
<td width="50%"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/18-settings.webp">
  <img src="docs/screenshots/light/18-settings.webp" alt="Settings: the Pangolin and Traefik addresses, connection tests and the static configuration path">
</picture></td>
</tr>
<tr><td align="center"><sub>What Traefik runs, live</sub></td><td align="center"><sub>Data sources, connection tests and version</sub></td></tr>
</table>

### On a phone

The menu folds into a sheet on small screens, and on a desktop the rail collapses to its icons.

<table>
<tr>
<td width="25%"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/22-phone-dashboard.webp">
  <img src="docs/screenshots/light/22-phone-dashboard.webp" alt="The dashboard on a phone">
</picture></td>
<td width="25%"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/23-phone-menu.webp">
  <img src="docs/screenshots/light/23-phone-menu.webp" alt="The menu open on a phone">
</picture></td>
<td width="50%"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dark/21-rail-collapsed.webp">
  <img src="docs/screenshots/light/21-rail-collapsed.webp" alt="The desktop layout with the menu collapsed to icons">
</picture></td>
</tr>
</table>

## Common flows

**Add a rate limit to one resource**

1. Open **Middlewares** and open **Rate Limit**. Set `average` and `burst`, then save.
2. Open **Resources**, choose the resource, stay on **Middlewares**.
3. Choose **Rate Limit**, set a priority, and press **Add middleware**.
4. Within one poll, Traefik's router for that resource lists the rate limit first.

**Send a resource to a custom service**

1. Open **Services** and press **New service**, or open a shipped template such as **HTTP Service with Health Check** and set its servers.
2. Open the resource, choose the **Service** tab, choose the service and press **Use this service**.

**Protect a resource with client certificates**

1. Install HHF Technology's `mtlswhitelist` plugin, `github.com/hhftechnology/mtlswhitelist` v0.5.0 or later: the **Mutual TLS** tab installs it in one step, or add it by hand as shown in [Revoking client certificates](#revoking-client-certificates). Restart Traefik. Middleware Manager supports no other build of this plugin.
2. Set `MTLS_CA_KEY_PASSPHRASE_FILE` (or `MTLS_CA_KEY_PASSPHRASE`) on the Middleware Manager container, so the authority's private keys are stored encrypted. Middleware Manager reads it only when it starts, so recreate the container before you create the authority (with Compose, `docker compose up -d middleware-manager`). A key created before that is stored unencrypted.
3. In **Security**, **Mutual TLS**: set the certificate folder (inside `MTLS_CERTS_ROOT`, and mounted into Traefik at the same path), create the certificate authority, then turn mutual TLS on.
4. Create a client certificate for each device and download its `.p12` file. Each file downloads once, and Middleware Manager then forgets its private key, so keep the file; a lost one is replaced by creating a new client certificate. Import it as shown in [Importing a client certificate](#importing-a-client-certificate).
5. In standalone mode configure both references on the original router first. On the resource's **Security** tab, turn **Mutual TLS** on. For a Pangolin browser gateway, review the affected routers before applying. The change covers the entire gateway, including returning roles. Pangolin's own mutual TLS takes precedence.

Use a nonnegative number of seconds for the shared refresh interval (zero omits it). A resource accepts a positive duration such as `30s` or `5m`, or a blank value to inherit. External policy URLs require HTTPS without embedded credentials. Saving checks syntax. Traefik still needs to be able to reach the policy server.

Use rollover to change a live CA. Deletion and replacement are blocked while any resource still has mutual TLS selected, including disabled resources and those paused with the global switch. Clear those assignments explicitly before retiring the CA. If an earlier version already deleted the CA, keep affected hosts offline until you recreate it, issue replacement clients, explicitly re-enable global mutual TLS and verify access.

### Revoking client certificates

Revoking a client certificate in **Security**, **Mutual TLS**, or deleting one that has not expired, adds its serial number to a revocation list. Middleware Manager puts the list in the `mtlswhitelist` middleware's configuration as `revokedSerials`, and Traefik refuses that certificate once it loads the new configuration, usually within a few seconds. A request that sends no certificate still goes through your whitelist rules as before; a revoked certificate is refused even when a rule would let its address in.

Middleware Manager checks that Traefik has done so rather than assume it. `GET /api/mtls/revocation` reads Traefik's own middlewares through every Traefik data source with an API address, so each Traefik instance you run should be one, and answers `enforced` only when every `mtlswhitelist` middleware Traefik runs is working and lists every revoked serial. Until then it answers `pending`, naming the clients Traefik has not caught up with and any middleware Traefik reports as not working. It answers `recorded` when Traefik does not load HHF Technology's build, so nothing refuses the certificate, and `unchecked` when any Traefik's API cannot be read. `checked` names the instances it asked; a Traefik that is not a data source is not checked. The **Mutual TLS** tab shows a revoked certificate as waiting for Traefik until it is enforced, and asks again every few seconds.

That build is also stricter about the rules themselves. An `ipRange` rule checks the address the connection came from, and reads `X-Forwarded-For` only from a proxy listed in the rule's `trustedProxies`, so Traefik behind Cloudflare or another proxy needs those proxies' ranges there. An `allOf`, `anyOf` or `noneOf` group with no rules, or a `header` rule with no headers, stops the middleware from loading.

Middleware Manager supports one build of the plugin, HHF Technology's [`github.com/hhftechnology/mtlswhitelist`](https://github.com/hhftechnology/mtlswhitelist), v0.5.0 or later, for security reasons. It refuses revoked certificates, checks each certificate against the chain Traefik verified, turns requests away when the revocation list has expired or cannot be read, and trusts `X-Forwarded-For` only from the proxies you list. Other builds do none of these, so a revoked certificate keeps working with them. The **Mutual TLS** tab says when Traefik loads any other build or an older release, and replaces it in one step; the plugin catalogue offers this build in place of the original.

**Upgrading an existing install.** The plugin's name, `mtlswhitelist`, and the settings Middleware Manager writes for it stay the same. Change its `moduleName` and `version` in Traefik's static configuration, or press **Switch to HHF Technology's build** on the **Mutual TLS** tab, then restart Traefik once. If you also set the plugin's two-factor or external policy options by hand on your own middlewares, read the plugin's own upgrade notes first: v0.5.0 changes how those work.

**More than one Traefik.** Give each Traefik data source in Settings the static configuration file that Traefik loads, a `.yml` or `.yaml` file in the same folder as the static configuration Middleware Manager reads. The Mutual TLS tab then checks each Traefik for HHF Technology's build and a restart, and reports revocation as enforced only when all of them refuse revoked certificates. Rolling Middleware Manager back below 5.1.0 turns revocation off, and rolling the authority over first only covers certificates revoked before that rollover; read [SECURITY.md](SECURITY.md) first.

```yaml
experimental:
    plugins:
        mtlswhitelist:
            moduleName: github.com/hhftechnology/mtlswhitelist
            version: v0.5.0
```

Middleware Manager also signs a standard revocation list (CRL) with the authority and writes it next to `ca.crt` as `crl.pem`. During a rollover's overlap the authority it replaced gets its own, `crl-previous.pem`, removed when the overlap ends; each file holds one CRL. They are re-signed whenever a certificate is revoked and at least every six hours, and `GET /api/mtls/crl` serves them together, for other services that check client certificates against a CRL. When a signing fails, for example because the authority's key cannot be opened, the endpoint answers 404 until one succeeds rather than serve a list that may miss a revocation. Moving the certificates folder writes the lists to the new folder and removes them from the old one, so point anything that reads them from a file at the new folder. If the new lists cannot be written, the move still succeeds and logs a warning, and the new folder holds no list until the next revocation or upkeep writes one. A list that was already in the new folder is removed then, so an old one does not look current. Check the log for warnings, not only that `crl.pem` is there, before you switch such readers, or read the list from `GET /api/mtls/crl`. If the old lists cannot be removed, the move also logs a warning; remove `crl.pem` and `crl-previous.pem` from the old folder yourself.

### The certificate authority

- **Two levels.** A new authority is a root that signs an intermediate, and the intermediate signs client certificates. Traefik is handed both in one file. An authority made before this release keeps working as it is.
- **Encrypted keys.** With `MTLS_CA_KEY_PASSPHRASE_FILE` or `MTLS_CA_KEY_PASSPHRASE` set, the authority's private keys are stored encrypted with AES-256-GCM, under a key derived from the passphrase. Keys stored before the passphrase was set are encrypted at the next start. Without the passphrase, existing client certificates keep working, but no new ones can be signed, and the Mutual TLS tab says why. Keep the passphrase with your database backup: the keys cannot be opened without it.
- **Replacing the authority.** **Replace certificate authority** makes a new one while the current one stays trusted for the overlap you choose (30 days by default, up to a year). Client certificates signed by the old one show **Replace soon** until you issue new ones. When the overlap ends, or when you press **Stop trusting it now**, the old authority is no longer trusted.
- **Expiry warnings.** The dashboard warns 30 days before the authority, its intermediate or a client certificate expires, and before an overlap ends.

## How Middleware Manager works

```
Pangolin ──(its Traefik configuration)──> Middleware Manager ──(merged configuration)──> Traefik
                                               │
                                     your additions, kept in SQLite
```

1. **Resources are discovered.** Every 30 seconds Middleware Manager reads the routers Pangolin serves and records one resource per router; the routers of one browser gateway are shown together. A resource whose router disappears is marked disabled, not deleted, so its settings survive a router that comes back: when a router with the same name returns, as a gateway's routers do after maintenance mode, its stored resource is active again with its middlewares. You can delete a disabled resource from the Resources list.
2. **Traefik asks for its configuration.** Traefik's HTTP provider polls `/api/v1/traefik-config`. Middleware Manager fetches Pangolin's configuration and adds what you set:
   - the middlewares assigned to each resource, put in front of the router's own middlewares (Pangolin's authentication included), highest priority first;
   - a custom service, if you chose one, and every member of an assigned chain;
   - the router priority, if you set one;
   - the TLS options for hardened TLS and mutual TLS, and the secure headers middleware.
3. **Pangolin's objects are amended, never replaced.** Every key Pangolin sends is passed on, including ones Middleware Manager does not model. If something you set would replace an object Pangolin declares, such as a TLS option Pangolin already chose for a router, it is left out and reported. With nothing set, the answer is Pangolin's, byte for byte.
4. **What was left out is reported.** `GET /api/traefik-config/status` lists every setting that was not applied, with the resource, a code and the reason, and lists the resources under Pangolin's own mutual TLS. The interface shows the same on the resource's Security tab.
5. **A change reaches Traefik on its next poll.** Saving anything ends the cache, so with `pollInterval: 5s` a change is live within five seconds.

If Pangolin cannot be reached, Middleware Manager keeps serving the last configuration that worked rather than a weakened one.

Keep the Middleware Manager container running. Traefik polls it every few seconds, so your additions last only while it answers.

## Post-quantum TLS

A quantum computer able to break today's key exchange would let someone who records your traffic now read it later. The hybrid key exchange `X25519MLKEM768` combines classical X25519 with the post-quantum ML-KEM, so the connection stays private unless both are broken.

How it works with Middleware Manager:

- **On by default.** Go, and so Traefik, offers `X25519MLKEM768` first when a TLS option sets no curve list. Pangolin sets none, so Pangolin's routes already negotiate it with any modern browser. Middleware Manager's hardened TLS (`mm-tls-hardened`) and mutual TLS (`mm-mtls-verify`) options no longer replace that list with classical curves, so they negotiate it too.
- **Post-quantum only.** In **Security**, **TLS**, turn on **Post-quantum only**. Middleware Manager's options become TLS 1.3 with `curvePreferences: [X25519MLKEM768]`, and a client that cannot do the hybrid exchange is refused at the handshake. It applies to the resources that use hardened TLS or mutual TLS from Middleware Manager. Pangolin's own TLS options are never changed. Older browsers, curl builds on old OpenSSL, and many embedded clients cannot connect to those resources while it is on.
- **Mutual TLS over post-quantum.** Client certificates from your Middleware Manager authority are checked over the post-quantum handshake.

Checked live on Traefik v3.6.25 and v3.8.2: with the switch off, a default client negotiates `X25519MLKEM768` and classical clients still connect; with it on, classical clients are refused and post-quantum clients, with or without a client certificate, connect. Traefik v3.8.2 also accepts `SecP256r1MLKEM768` and `SecP384r1MLKEM1024` in a TLS option of your own; v3.6 rejects them and drops the router. To see what a connection negotiated, open the site in a current Chrome and look at the key exchange in the developer tools' Security panel.

## Middlewares

Middleware Manager ships 35 middleware templates. Before Anubis was added, each native template was assigned to a resource and checked with real requests through Traefik v3.2.5, v3.6.25 and v3.8.2.

| Kind | Templates |
| --- | --- |
| Authentication | Authelia, Authentik, Tiny Auth, Anubis, Basic Auth, Digest Auth, JWT Authentication, MCP Auth (Forward Authentication) |
| Access | IP Allow List, Rate Limit, In-Flight Request Limiter, Pass TLS Client Certificate |
| Headers | Standard Security Headers, Custom Headers Example, MCP CORS Headers |
| Paths and redirects | Add Prefix, Strip Prefix, Strip Prefix Regex, Replace Path, Replace Path Regex, Redirect Regex, Redirect to HTTPS, Nextcloud WebDAV Redirect, MCP Redirect Regex |
| Traffic | Compress Response, Request/Response Buffering, Content Type Auto-Detector, Circuit Breaker, Retry Failed Requests, Custom Error Pages, gRPC Web |
| Chains | Security Chain (rate limit, then IP allow list), MCP Security Chain |
| Plugins | Crowdsec, Geoblock |

A template is a starting point: open it, change it, save it. Templates you change are never overwritten on upgrade, and new templates in a release are added to an existing install.

**Chains.** A chain lists other middlewares by id and is served with every member. Name a member with `@file` only if your own file provider declares it: with `ENABLE_FILE_CONFIG` off, Traefik finds no such middleware and drops every router using the chain. Middleware Manager serves it as written and warns about it in `/api/traefik-config/status`.

**Forward authentication.** Change each forward-auth template's `address` to your authentication server. The Tiny Auth, Anubis and MCP templates set `trustForwardHeader: false`, so a client cannot supply the forwarded headers they check.

**Anubis.** Deploy Anubis in [ForwardAuth mode](https://github.com/TecharoHQ/anubis/blob/main/docs/docs/admin/environments/traefik.mdx) on a private network reachable by Traefik. The template address ends in Anubis's internal check path; change the service name or port to match your setup. Configure Anubis's public HTTPS URL and redirect allowlist, and route its browser challenge separately to Anubis without this middleware. For a same-host deployment, route only that resource's `/.within.website/` prefix to Anubis and exclude its internal check endpoint from that public route. In **Resources**, add **Anubis** only to the resource that needs it. Keep Pangolin authentication in place. Verify in a fresh browser that the challenge completes and a separate unassigned resource is unchanged. If the protected resource's router is recreated, recheck that the assignment is still present.

## Plugins

A plugin middleware needs two things: the plugin loaded in Traefik's static configuration, and a middleware that uses it.

1. **Install the plugin.** In **Plugins**, **Catalogue**, find the plugin and press **Install**. Middleware Manager adds it under `experimental.plugins` in the file at `TRAEFIK_STATIC_CONFIG_PATH`. You can also add it by hand.
2. **Restart Traefik.** Traefik loads plugins only when it starts. The **Installed** tab reminds you.
3. **Create the middleware.** Use the plugin's template or a new middleware of type plugin. The first key inside its configuration must be the name the plugin has under `experimental.plugins`.
4. **Assign it** to the resources that need it.

The plugins the shipped templates were checked with:

- **CrowdSec bouncer** (`github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin`, v1.8.4): see [CrowdSec on individual resources](#crowdsec-on-individual-resources).
- **Geoblock** (`github.com/PascalMinder/geoblock`, v0.3.9): set `countries` to the country codes to allow, or turn on `blackListMode` to block them instead. Set `allowLocalRequests: true` if requests from your own network should pass.
- **mtlswhitelist** (`github.com/hhftechnology/mtlswhitelist`, v0.5.0): used by Middleware Manager's mutual TLS, and the only build of this plugin it supports. You do not assign it yourself; turning mutual TLS on does.
- **Badger** (`github.com/fosrl/badger`): Pangolin's own authentication. Keep the version Pangolin's installer set and do not remove it.

## CrowdSec for every resource, on the entry point

Pangolin's own CrowdSec setup protects every resource at once: Traefik's static configuration puts the CrowdSec middleware on the `websecure` entry point, and Traefik runs it first on every router there. This keeps working with Middleware Manager. It needs one thing that is easy to lose when you point Traefik at Middleware Manager: **`crowdsec@file` only exists while a file provider defines it.**

1. **Keep a file provider next to the HTTP provider.** Middleware Manager replaces only the HTTP provider's endpoint. The file provider stays:
   ```yaml
   providers:
     http:
       endpoint: "http://middleware-manager:3456/api/v1/traefik-config"
       pollInterval: 5s
     file:
       filename: "/etc/traefik/dynamic_config.yml"
   entryPoints:
     websecure:
       address: ":443"
       http:
         middlewares:
           - crowdsec@file
   ```
   Pangolin's installer keeps its dashboard routers and the `crowdsec` middleware in `dynamic_config.yml`. If you removed that file provider, put it back. If you want a file that defines CrowdSec and nothing else, a middleware-only file is enough:
   ```yaml
   # /etc/traefik/crowdsec.yml, loaded with providers.file.filename (or a providers.file.directory holding it)
   http:
     middlewares:
       crowdsec:
         plugin:
           crowdsec:            # the name under experimental.plugins
             enabled: true
             crowdsecLapiHost: crowdsec:8080
             crowdsecLapiKey: "<your bouncer key>"
   ```
   Do not copy routers that Middleware Manager or Pangolin already serve into that file: a router defined in both places runs twice under two names.
2. **Restart Traefik** and check its log: no `middleware "crowdsec@file" does not exist`.
3. **Check it in Middleware Manager.** Each resource's **Middlewares** tab lists `crowdsec@file` under **Added by Traefik's entry point**, as Loaded, backend not checked. Traefik's API shows that the bouncer loaded, not that it reaches CrowdSec's LAPI: a bouncer that cannot reach it refuses every request and still shows as loaded, so check its last contact with `docker exec crowdsec cscli bouncers list` and Traefik's log. The dashboard shows a problem banner when the entry point names a middleware Traefik does not have, or names `@file` with no file provider declared.
4. **Check it with a ban**, as in step 6 below. Every resource on `websecure` answers 403, browser gateway pages and their session paths included.

Middleware Manager reads what the entry points add from Traefik's API (`TRAEFIK_API_URL`) every 30 seconds, and from the static configuration at `TRAEFIK_STATIC_CONFIG_PATH` when the API does not answer. The static file is also how it knows whether a file provider is declared, so mount it as for plugins. `GET /api/traefik-config/status` reports the same under `entrypoints`.

What changes when both global and per-resource CrowdSec are set:

- **The same middleware is not added twice.** Traefik runs an entry point's middlewares and then the router's own, and does not drop a repeat: checked on Traefik v3.8.2, the same middleware on both ran twice. Middleware Manager therefore refuses to assign `crowdsec@file` to a resource whose entry point already adds it, the gateway's apply-to-every-router skips such routers, and an assignment made before this check is left out of what Traefik is served, with `entrypoint_duplicate` in `/api/traefik-config/status`. This happens only when Traefik's API confirmed, in its last read (within two minutes), that **every** entry point of the router adds that exact middleware and that it loaded. Traefik attaches entry point middlewares per entry point, so a router that is also on an entry point without it keeps its own copy (`entrypoint_partial`), and what only the static file says, an old read, or a middleware Traefik reports as broken never takes anything off a router (`entrypoint_unconfirmed`).
- **A second CrowdSec is allowed, with a notice.** Middleware Manager's own **Crowdsec** template on a resource is a different middleware (`crowdsec@http`), so Traefik runs both: two checks against CrowdSec, and two AppSec inspections, for every request. The status reports `entrypoint_same_kind` and the resource shows it. Keep one of them unless you mean to run both.
- **A middleware made here can be the global one.** Name it on the entry point with `@http`, by the name you gave it or by its id as Traefik's dashboard shows it (for example `my-crowdsec@http`), and Middleware Manager serves its definition, and its chain members', even if no resource has it, so Traefik finds it. Without that, only middlewares assigned to a resource were served and Traefik turned off every router on the entry point.
- **A chain that runs it again gets a notice too.** A chain made here that lists `crowdsec@file`, directly or inside another chain, runs it a second time on every router of that entry point. The chain is shared, so it is still served whole; the status reports `entrypoint_in_chain` and names the chain. Take the member out of the chain, or keep the chain off those routers.
- **One plugin twice on a router gets a notice, wherever it comes from.** Middleware Manager's **Crowdsec** and `crowdsec@file`, both assigned to a resource, are two middlewares of the same plugin, so Traefik runs the bouncer twice on every request. The status reports `repeated_plugin` for the router and the resource shows it. It looks at everything the router runs: what its entry points add, its own list, and the chains in it, made here or, as Traefik's API reports them, from another provider. A plugin is told by the key under `experimental.plugins` (or `localPlugins`) that a middleware names, or by the module that key loads when the static configuration is readable, never by the middleware's name; a middleware from another provider counts only when Traefik's API reports it as a plugin. Nothing is removed or refused: two instances with settings of their own can be meant. The same middleware named twice is handled as above, and a repeat that `entrypoint_same_kind` already reports gets no second notice.
- **Raw TCP and UDP resources are not covered.** HTTP middlewares, CrowdSec included, run only on HTTP routers. A TCP or UDP resource is not protected by them, on the entry point or here.

### If Traefik turned off your sites after the change

The error is `middleware "crowdsec@file" does not exist`, and every router on `websecure` is disabled. To recover:

1. **Put the file provider back** (step 1 above) and restart Traefik. Nothing else needs to change; your Middleware Manager settings are untouched.
2. Or, if you cannot right away, **take `crowdsec@file` off the entry point** and restart Traefik. Sites come back without CrowdSec until you restore it; assign **Crowdsec** to the resources that need it meanwhile.
3. **To roll Middleware Manager out entirely**, point the HTTP provider back at Pangolin (`http://pangolin:3001/api/v1/traefik-config`) and restart Traefik. Keep the file provider either way.

Before you change Traefik's static configuration, copy it, so you can put the old file back and restart Traefik if anything goes wrong.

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
- **Do not also put CrowdSec on the entry point** if you want it per resource. A middleware listed under an entry point's `http.middlewares` in Traefik's static configuration runs for every router on that entry point, and with both, every request is checked twice (see [CrowdSec for every resource](#crowdsec-for-every-resource-on-the-entry-point)).
- **Browser gateways have several routers.** Assign **Crowdsec** with **Apply a middleware to every router** on the gateway, so the session path is covered as well as the page.
- **gRPC and long-lived streams.** With AppSec on, the plugin blocks gRPC requests by default. The [plugin's documentation](https://github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin) explains `crowdsecAppsecUnreadableBodyBlock` and `crowdsecAppsecExcludedLocations` for those services.
- **Upgrading keeps your settings.** An existing installation keeps the Crowdsec middleware it already stored, including its key. Only new installations get the template with the key placeholder.

These steps were checked on Traefik v3.2, v3.6 and v3.8.2 with plugin v1.8.4 and CrowdSec v1.8.3.

## Importing a client certificate

<details>
<summary><b>How to install a <code>.p12</code> client certificate in Firefox, Chrome, Edge, Safari, iOS and Android</b></summary>

Each client certificate downloads once, as a `.p12` file holding the certificate and its private key, protected by the file password you set when you created it.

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
- Revoke the certificate of a lost device in **Security**, **Mutual TLS**. Traefik refuses it once it loads the new configuration, as long as it runs HHF Technology's `mtlswhitelist` (see [Revoking client certificates](#revoking-client-certificates)).
- Your certificate authority lives in Middleware Manager's database. Back up `DB_PATH`, and the passphrase if you set one; a lost authority cannot be recovered, and every certificate it issued would have to be replaced.
- Note each certificate's expiry date and issue a new one before it lapses.

</details>

## Environment variables

<details>
<summary><b>Every variable, its default and what it does</b></summary>

| Variable | Default | What it does |
| --- | --- | --- |
| `ACTIVE_DATA_SOURCE` | the one chosen in Settings | `pangolin` or `traefik`. Unset keeps the choice made in the interface. |
| `PANGOLIN_API_URL` | `http://pangolin:3001/api/v1` | Pangolin's API, used on a fresh install. Once `config.json` exists, the address in Settings stands. |
| `TRAEFIK_API_URL` | found at start, else `http://traefik:8080` | Traefik's API, for the live view, plugin status and standalone mode. |
| `TRAEFIK_STATIC_CONFIG_PATH` | `/etc/traefik/traefik.yml` | Traefik's static configuration inside this container. Plugins are read from and written here. When the file is not there, plugins are listed from `traefik.yml`, `traefik.yaml`, `traefik_config.yml` or `traefik_config.yaml` in the same folder, and the Plugins page says which. Installs, removals and the mTLS revocation check use that file only once you confirm it with Use this file in Settings, which lasts until restart; set this variable to it to keep it. |
| `TRAEFIK_PLUGINS_STORAGE_PATH` | unset | Traefik's `plugins-storage` folder, mounted read-only into this container. Plugins Traefik set up at its last start are then listed even when the static configuration is not mounted. |
| `TRAEFIK_CONF_DIR` | `/conf` | Where `resource-overrides.yml` is written when file output is on. |
| `ENABLE_FILE_CONFIG` | `false` | Also write this service's middlewares to a file for Traefik's file provider. |
| `MTLS_CERTS_ROOT` | `/etc/traefik` | The only folder certificate files may be written under. |
| `MTLS_CA_KEY_PASSPHRASE_FILE` | unset | A file holding the passphrase that encrypts the mutual TLS authority's private keys, such as a Docker secret. A trailing newline is ignored. Takes precedence over `MTLS_CA_KEY_PASSPHRASE`. |
| `MTLS_CA_KEY_PASSPHRASE` | unset | The same passphrase, given directly. |
| `MTLS_CA_KEY_PASSPHRASE_PREVIOUS_FILE` / `MTLS_CA_KEY_PASSPHRASE_PREVIOUS` | unset | To change the passphrase: the old one, so keys it encrypted are encrypted again with the new one at start. Remove it only once the log says the keys were re-encrypted. If the log reports that they could not all be re-encrypted, keep it set, fix the cause and restart to try again. |
| `DB_PATH` | `/data/middleware.db` | The SQLite database. Back it up: it holds every setting and your certificate authority. |
| `CONFIG_DIR` | `/app/config` | Holds `config.json` and the templates files you keep. |
| `PORT` | `3456` | The port the API and interface listen on. |
| `TRUSTED_PROXIES` | unset | Comma-separated addresses or CIDR ranges of reverse proxies in front of Middleware Manager. Their `X-Forwarded-For` header names the client for the limit on wrong admin tokens; it is ignored from any other address. Each proxy listed must append the address it received the request from to `X-Forwarded-For`; one that forwards the header unchanged lets clients pick their own count, so leave it out. |
| `LISTEN_ADDR` | `127.0.0.1` (`0.0.0.0` in the Docker image) | The address the API and interface listen on. Set `0.0.0.0` to reach a binary run directly from other machines. |
| `UI_PATH` | `/app/ui/dist` | The built interface. |
| `ADMIN_TOKEN` | empty | Protects the web UI and the API. The UI asks for it once per browser session, and a script sends it as `Authorization: Bearer <token>`. At least 16 characters and different from `PROVIDER_TOKEN`, or the service does not start. Without it the API is open, and certificate authority changes, certificate downloads and the revocation check are refused. After five wrong tokens from one address, further tries wait and answer 429. |
| `ADMIN_TOKEN_FILE` | unset | A file holding the admin token, such as a Docker secret. Takes precedence over `ADMIN_TOKEN`. A file that cannot be read stops the service from starting. |
| `PROVIDER_TOKEN` | empty | When set, `/api/v1/traefik-config` is served only to requests with `Authorization: Bearer <token>`. Set the same header in Traefik's HTTP provider. |
| `PLUGIN_CATALOGUE_URL` | Traefik's public catalogue | A mirror of the plugin catalogue, for installs without internet access. |
| `CHECK_INTERVAL_SECONDS` | `30` | How often resources are read from the data source. |
| `SERVICE_INTERVAL_SECONDS` | `30` | How often services are read from the data source. |
| `GENERATE_INTERVAL_SECONDS` | `10` | How often the file output is written, when it is on. |
| `ALLOW_LOCAL_DATA_SOURCES` | `false` | Allow a data source on a loopback, link-local or metadata address, for Traefik on the host network. Checked each time a connection is made, redirects included. |
| `ALLOW_CORS` / `CORS_ORIGIN` | `false` / empty | Allow browser calls from other origins. With no `CORS_ORIGIN`, credentials are refused. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `DEBUG` | empty | `true` means debug logging, whatever `LOG_LEVEL` says. |

</details>

## Troubleshooting

- **A setting does not take effect.** `curl http://<host>:3456/api/traefik-config/status` lists every override that was not applied, with a code and the reason:
  - `pangolin_mtls`: Pangolin's own mutual TLS covers the resource, so Middleware Manager leaves its TLS as Pangolin set it.
  - `upstream_tls_options`: Pangolin already chose TLS options for the router.
  - `router_without_tls`: the router does not use TLS, so there is nothing to harden.
  - `standalone_tls_option` means an original router needs attention. For mutual TLS, set both `tls.options=mm-mtls-verify@http` and the first middleware `<resource-id>-mtlsauth@http` on the original. For hardening alone use `mm-tls-hardened@http`.
  - `gateway_mtls_held`: mutual TLS is on for a browser gateway but cannot cover all of its routers, for example because one does not use TLS or another router serves the same host with other TLS options. The gateway is not served, rather than served open; other sites are not affected.
  - `name_in_use`: Pangolin already declares an object with that name.
  - `file_provider_reference`: a chain names a member with `@file` while file output is off.
  - `entrypoint_duplicate`: every entry point of the router already adds that middleware, as Traefik confirmed, so it is not added to the router a second time.
  - `entrypoint_partial`: some, not all, of the router's entry points add it, so it stays on the router.
  - `entrypoint_unconfirmed`: an entry point is said to add it, but Traefik has not confirmed that recently, so it stays on the router.
  - `entrypoint_same_kind`: the entry point adds a middleware of the same kind, such as a second CrowdSec bouncer, so both run.
  - `repeated_plugin`: the router runs two or more middlewares of one plugin, such as Middleware Manager's Crowdsec and `crowdsec@file`, counting what its entry points add and the chains in it. Both stay on the router.
  - `entrypoint_in_chain`: a chain on the router runs a middleware the entry point already adds, so it runs twice, or may run twice when Traefik has not confirmed just now that the entry point adds it. The chain is still served.
- **Traefik says `middleware "crowdsec@file" does not exist` and sites are down.** The entry point names a file provider middleware and no file provider defines it. See [If Traefik turned off your sites after the change](#if-traefik-turned-off-your-sites-after-the-change). `/api/traefik-config/status` reports it under `entrypoints.problems` as `entrypoint_file_provider_missing` or `entrypoint_middleware_missing`.
- **Pangolin shows fewer resources than Middleware Manager has routers.** A browser gateway is several routers, shown as one row. Counts on the Resources list and the dashboard are of Pangolin resources; `GET /api/resources` still lists one object per router, with `group_key`, `group_kind` and `group_role` naming its gateway.
- **Traefik logs a provider error.** Check that Traefik can reach the endpoint in its HTTP provider, and that `/ready` on Middleware Manager answers 200.
- **A plugin you added by hand is not listed.** The Plugins page says when it cannot find Traefik's static configuration. Mount the file Traefik reads into this container and point `TRAEFIK_STATIC_CONFIG_PATH` at it, or mount Traefik's `plugins-storage` folder and set `TRAEFIK_PLUGINS_STORAGE_PATH`.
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

The interface is React with TypeScript, built with Vite and pnpm on a vendored copy of the YADS design system in `ui/src/design-system`. Styling uses the design system's semantic tokens only; `pnpm run check:ui` fails on inline styles, raw colours, raw elements and wording the design system rules out, and on any vendored file that differs from `YADS-MANIFEST.json`, which pins the upstream commit and records each patch with its reason.

## Get help and get involved

- **Documentation:** [forum.hhf.technology, Middleware Manager docs](https://forum.hhf.technology/c/docs/middleware-manager-docs/111)
- **Questions and ideas:** the [community forum](https://forum.hhf.technology) and [Discord](https://discord.gg/HDCt9MjyMJ)
- **Bugs:** [GitHub issues](https://github.com/hhftechnology/middleware-manager/issues)
- **What changed:** [CHANGELOG.md](CHANGELOG.md). Read its Migration section before upgrading from 4.x.

## Inspiration 

Api shim was ispired by @AstralDestiny. We love her. she is a gem of a dev and always be a friend.
https://github.com/AstralDestiny
https://gitlab.com/Astra.Destiny

## License

MIT License
