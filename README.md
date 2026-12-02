# Home DNS server

A small authoritative DNS server for local A, AAAA, CNAME, and TXT records.

## Run

Copy `records.example.yaml` to `records.yaml`, replace the example names and
addresses, then run:

```sh
go run ./cmd/server
```

Or run it with Docker Compose:

```sh
docker compose up -d --build
```

Compose uses `records.example.yaml` by default. To use your own configuration,
set `HOMELABDNS_CONFIG` to its host path:

```powershell
$env:HOMELABDNS_CONFIG = "C:\path\to\records.yaml"
docker compose up -d --build
```

The selected file is mounted read-only into the container, and UDP port 8090 is
exposed.

Configuration is read at startup. A record may contain one address or a list of
IPv4 and IPv6 addresses. Use named fields for CNAME and TXT records:

```yaml
ttl: 300
records:
  router.home: 192.168.1.1
  nas.home:
    - 192.168.1.10
    - fd12:3456:789a::10
  files.home:
    cname: nas.home
  service-info.home:
    txt:
      - "environment=home-lab"
      - "owner=me"
```

A `txt` value can be a single string or a list. Individual TXT strings are
limited to 255 bytes. CNAME records cannot be combined with addresses or TXT
values in the same record. CNAME aliases can target other local names or an
external name; only configured targets can be resolved further by this server.
The root `ttl` applies to all records by default, and individual records can
override it with an optional `ttl` field:

```yaml
ttl: 300
records:
  fast-change.home:
    addresses: 192.168.1.30
    ttl: 30
```

The default listener is `127.0.0.1:8090`. To serve the rest of the home
network, choose an interface address and (if desired) the standard DNS port:

```sh
go run ./cmd/server -address 192.168.1.2 -port 53 -config records.yaml
```

Binding ports below 1024 usually requires elevated privileges. Point DHCP or
each client's DNS setting at the machine running the server. This server only
answers configured local names; unknown names receive `NXDOMAIN`.
