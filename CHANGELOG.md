# Changelog

## v0.2.0-beta.1 (2026-12-10)

First release of this fork of [exaring/bulk-loagen](https://github.com/exaring/bulk-loagen) at `dc7ee73`
(2025-04-23). Configuration keys and endpoints of upstream keep working.

### NetBox 4.7

* Own small read-only NetBox client (`pkg/netbox`) instead of go-netbox. go-netbox has no release past NetBox 4.3,
  and its generated models validate choice values and required fields against that schema; the new client reads
  only the fields it needs and ignores the rest.
* Rear ports are read page by page. Before, only the first page was read, so panels with more than 50 ports were
  cut off.
* API tokens v2 (`nbt_...`, NetBox 4.5 and later) use the Bearer scheme; v1 tokens keep `Token`.
* New `netbox-auth: forward`: the service passes on the caller's NetBox session cookie or `Authorization` header,
  so it needs no token and shows only what the user may see; without a session it redirects to the NetBox login.
* Demo script on the NetBox 4.7 schema (`object_types` for custom links, front port mappings via `rear_ports`).

### Fixed

* `expirydays` from the sample configuration was ignored (the code read `expiry`), so every LOA said 60 days.
  Both keys are read now; unknown keys are an error.
* A missing tenant in the configuration did not stop the PDF download (the error was written and the PDF
  appended).
* The sender falls back to the tenant of the rack, as the README always said (the code read only the device).
* The device page took the device name from the first rear port; a device without ports showed no name.
* Bad input returned HTTP 500. Now: 400 for bad input, 404 for objects NetBox does not have or does not show,
  422 for a device without rack or a tenant without sender, 502 for NetBox errors (details only in the log).
* The PDF file name is reduced to `[A-Za-z0-9._-]` (German umlauts spelt out); partner fields are single lines of
  at most 200 characters.
* A rack without facility ID printed "Rack  U44"; the rack name is used then, and printed next to the facility ID.
* The version was hard-coded to "dev"; it is set at build time, or taken from the module version with
  `go install`.

### Hardening and cleanup

* HTTP server timeouts, graceful shutdown, request log with `log/slog` (zap, chi and kong dropped).
* No CDN: Bootstrap from jsdelivr replaced by a small local stylesheet, so a strict Content-Security-Policy
  applies; `X-Content-Type-Options`, `Referrer-Policy`, `frame-ancestors 'none'`.
* `base-path` for running behind a reverse proxy, `/healthz` for monitoring, natural port order (2 before 10),
  ports with a documented cable are marked.
* Go 1.25 or newer, tests for client, configuration and handlers (`make test`), container image on distroless
  non-root, GitHub Actions CI with govulncheck.
* Module path `github.com/as47526/bulk-loagen`.
