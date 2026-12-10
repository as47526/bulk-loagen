<div align="center">
<img src="pkg/bulkloagen/static/logo.png" alt="Bulk Loagen Logo" width="150" />

# Bulk Loagen

Letters of authorization (LOA) for cross-connects, generated from the data in NetBox.

<img src="https://img.shields.io/badge/NetBox-4.7-blue" alt="NetBox 4.7"/>
<img src="https://img.shields.io/badge/go-1.25%2B-00ADD8" alt="Go 1.25+"/>
<img src="https://img.shields.io/badge/license-MIT-2b9348" alt="License MIT"/>
<a href="https://github.com/as47526/bulk-loagen/actions/workflows/ci.yml"><img src="https://github.com/as47526/bulk-loagen/actions/workflows/ci.yml/badge.svg" alt="CI"/></a>
</div>

> This is a maintained fork of [exaring/bulk-loagen](https://github.com/exaring/bulk-loagen), which has been quiet
> since April 2025. It runs against NetBox 4.7 (the upstream client stops at NetBox 4.3), can pass on the NetBox
> login of the user instead of using a service token, and fixes a number of bugs; see the [changelog](CHANGELOG.md).
> Many thanks to Exaring for the original. **Beta:** in production at one network; configuration keys and
> endpoints of upstream still work.

## How it works

1. Document the demarcation panel in NetBox as a device in its rack, with the ports the data center provider
   patches to as rear ports.
2. Open the LOA link on the device or one of its rear ports in NetBox (see [custom links](#custom-links-in-netbox)),
   or open `<base-path>/devices/{deviceID}`.
3. Select the rear port, enter the partner who orders the cross-connect, and download the LOA as PDF.

The service only reads from NetBox: devices, rear ports, racks and sites.

A sample LOA: [demo/LOA_PartnerCorp_2023-11-19_DC01.pdf](demo/LOA_PartnerCorp_2023-11-19_DC01.pdf)

## Compatibility

NetBox | bulk-loagen | Comment
------ | ----------- | -------
4.7    | 0.2 (beta)  | API tokens v1 and v2 (`nbt_...`), session forwarding
4.3 and older | upstream | [exaring/bulk-loagen](https://github.com/exaring/bulk-loagen) with go-netbox

## Installation

With Go 1.25 or newer:

```sh
go install github.com/as47526/bulk-loagen@v0.2.0-beta.1
```

From a checkout, as a static binary, or as a container image (distroless, non-root):

```sh
make test
make build VERSION=v0.2.0-beta.1          # bin/bulk-loagen, linux/amd64
docker build --build-arg VERSION=v0.2.0-beta.1 -t bulk-loagen .
```

A systemd unit only needs the binary and the configuration file, for example:

```ini
[Service]
ExecStart=/usr/local/bin/bulk-loagen -config /etc/bulk-loagen/config.yaml
DynamicUser=yes
Restart=on-failure
```

## Assumptions

+ The demarcation panel is a device in NetBox, mounted in a rack.
+ The cross-connects land on rear ports of that device, named like the data center provider names them.
+ The site's facility holds the name the provider uses for the data center.
+ The rack's facility ID holds the name the provider uses for the rack; the rack name is printed next to it.
+ The sender is chosen by tenant slug: the device's tenant, else the rack's tenant, else `default`.

## Configuration

bulk-loagen reads `-config <file>`, or else `/config.yaml`, then `./config.yaml`. Unknown keys are an error.
See [config.yaml](config.yaml) for an example and [pkg/config/config.go](pkg/config/config.go) for every key.

| Key | Default | Meaning |
|---|---|---|
| `listen-addr` | `:8080` | Listen address |
| `base-path` | none | Path prefix behind a reverse proxy, for example `/loa` |
| `netbox-host` | required | NetBox host[:port] (env `NETBOX_HOST`) |
| `netbox-scheme` | `https` | `http` or `https` (env `NETBOX_SCHEME`) |
| `netbox-auth` | `token` | `token` or `forward`, see below |
| `netbox-token` | | API token for `token` (env `NETBOX_TOKEN`); v1 tokens and NetBox 4.5+ v2 tokens (`nbt_...`) |
| `netbox-session-cookie` | `sessionid` | Session cookie passed on with `forward` |
| `netbox-public-url` | scheme://host | NetBox as browsers reach it (links, login redirect) |
| `netbox-timeout` | `15s` | Timeout per NetBox request |
| `tenants` | required | Sender per tenant slug: `name`, `short`, `street`, `city`, `noc`, `email`, optional `phone`, `expirydays` (default 60) |

### Authentication towards NetBox

+ `token`: every request uses `netbox-token`. The service has no login of its own: **everyone who reaches it
  can read every device, rear port, rack and site this token may see.** Restrict access to the service itself
  (reverse proxy with authentication, firewall), and give the token view permission on those four object
  types only. Prefer `forward` where the service can run under the NetBox host name.
+ `forward`: the service passes on the caller's NetBox session cookie or `Authorization` header, so each
  user sees exactly what NetBox lets them see, and the service needs no token. Callers without credentials
  are redirected to the NetBox login. The service must be served under the NetBox host name (for example
  `https://netbox.example.com/loa/` with `base-path: /loa`), otherwise the browser does not send the cookie.
  Credentials are sent only to `netbox-scheme://netbox-host`, and redirects are never followed; use `https`
  unless NetBox runs on the same host.

Example nginx location inside the NetBox server block:

```nginx
location /loa/ {
    proxy_pass http://127.0.0.1:8095;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}
```

### Custom links in NetBox

For convenience add custom links (relative URLs work when the service runs under the NetBox host name):

+ on `dcim.device`: `{% if object.role.slug == 'patchpanel' %}/loa/devices/{{ object.id }}{% endif %}`
+ on `dcim.rearport`: `{% if object.device.role.slug == 'patchpanel' %}/loa/devices/{{ object.device.id }}?rear_port={{ object.id }}{% endif %}`

## Endpoints

| Path (below `base-path`) | |
|---|---|
| `/` | Start page |
| `/devices/{deviceID}` (also `/api/v1/devices/{deviceID}`) | Rear port and partner form |
| `/api/v1/loa/rear-ports?port=&partner=&partner_street=&partner_city=` | LOA as PDF |
| `/healthz` | Liveness, does not call NetBox |

## Notes

+ The PDF uses the built-in PDF fonts, which cover Western European characters (cp1252). Other scripts in
  partner names do not print correctly.
+ Every page sends a strict Content-Security-Policy; the web UI needs no JavaScript and loads nothing from
  other hosts.
+ Requests are logged with method, path, status, duration and `X-Forwarded-For`; a generated LOA is logged
  with port, device, site, partner and tenant.

## Development

```sh
make test    # gofmt, go vet, go test -race
```

CI (`.github/workflows/ci.yml`) runs the tests with the oldest and the newest supported Go, builds the binary
and the container image, and checks the dependencies with govulncheck.

## Demo

The demo uses [netbox-docker](https://github.com/netbox-community/netbox-docker). Its API calls follow the
NetBox 4.7 schema.

```sh
# Download necessary files for NetBox demo environment
for f in docker-compose.yml configuration/configuration.py configuration/extra.py configuration/logging.py configuration/plugins.py env/netbox.env env/postgres.env env/redis.env env/redis-cache.env; do
    curl -o demo/"$f" https://raw.githubusercontent.com/netbox-community/netbox-docker/release/"$f"
done

# Start NetBox and Bulk Loagen
docker compose -p bulk-loagen -f demo/docker-compose.yml -f demo/docker-compose.override.yml up -d

# Add sample data to NetBox
./demo/sample-data.sh
```

Log in to NetBox at `http://localhost:8000/` (admin/admin) and follow the LOA link on the device "Demarc Panel"
or one of its rear ports; the script prints both URLs.

## License

MIT, see [LICENSE](LICENSE). Original by Exaring AG, this fork by handily networks GmbH.
