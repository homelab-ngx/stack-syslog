# stack-syslog

A syslog receiver for a [homelab-ngx](https://github.com/homelab-ngx/homelab-ngx)
host, as a stack. Devices on your network send it syslog on port 514, over
UDP or TCP, and it stores each message in the stack's journal, with the
message's severity as the journal priority.

It suits a router, a switch or a NAS that can log to a remote server but has
little room to keep logs itself. The stack keeps up to 1 GB of logs for at
most 90 days, whichever comes first.

## Getting started

1. Add the stack: `homelab stacks add github:homelab-ngx/stack-syslog`, or
   Add stack on the dashboard's Stacks page.
2. On the stack's page, fill in `SYSLOG_CLIENTS` with the devices that send
   logs: one IPv4 address, a subnet, or `lan`.
3. Approve the grants and start the stack.
4. Point each device at the host's address, port 514.

On OpenWrt, with the host at 192.0.2.10:

```
uci set system.@system[0].log_ip='192.0.2.10'
uci set system.@system[0].log_port='514'
uci set system.@system[0].log_proto='udp'
uci commit system
/etc/init.d/log restart
```

`log_proto` may be `tcp` instead. A message that carries no hostname shows
the sender's address in its place.

The host forwards port 514 from the clients in `SYSLOG_CLIENTS` to the
stack's port 1514, with the source address kept. Any other sender is
dropped by the host's firewall.

## Reading the logs

Every message is one journal line of the `syslog` service:

```
<severity>[host facility] tag: message
```

journald takes the `<severity>` as the line's priority and shows the rest,
for example `[router daemon] dnsmasq[1234]: query[A] example.com`. The
stack's page on the dashboard shows the service's logs. On the host:

```
journalctl -M syslog -u syslog -f                  # follow
journalctl -M syslog -u syslog -p warning          # warning and worse
journalctl -M syslog -u syslog -g '^\[router '     # one device
```

The journal is in the stack's root at `/var/log/journal`, and the dashboard
shows it with the stack stopped too. The stack recommends no folder for
backup.

## What it reads

- RFC 3164 messages, with or without the timestamp and hostname. OpenWrt's
  logd sends this form.
- RFC 5424 messages. Structured data is kept in front of the message,
  except the `timeQuality` element.
- On TCP, frames that end with a newline or a NUL byte, and octet-counted
  frames (RFC 6587).
- A message with no `<PRI>` is stored whole at user.info.

These are the limits:

- The sender's timestamp is dropped. The journal stamps each line when it
  arrives.
- A message is read up to 64 KiB and stored up to 32 KiB, cut with `…`.
- Control characters, newlines included, become spaces, so one message is
  always one line.
- 64 TCP connections at once. A connection idle for 10 minutes is closed.
- journald's default rate limit applies: 10,000 lines per 30 seconds,
  raised with free disk space. It drops the rest and logs how many.
- No TLS, and IPv4 clients only.
- On TCP, a line starting with digits and a space, such as `12 apples`, is
  read as an octet count.

<!-- manifest:start -->
<!-- Made from homelab-stack.json. Change the manifest, not these lines. -->

Syslog receiver that stores network device logs in the stack journal.

## Services

- [Syslog Receiver](https://github.com/homelab-ngx/stack-syslog) (`syslog.service`): Receives syslog messages over UDP and TCP and writes them to the journal.

## Grants

You approve each of these before the stack starts.

- Port: 514/tcp on the host to port 1514 in the stack, from the addresses you give in `SYSLOG_CLIENTS`.
- Port: 514/udp on the host to port 1514 in the stack, from the addresses you give in `SYSLOG_CLIENTS`.

## Variables

| Name | Kind | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `SYSLOG_CLIENTS` | address | yes |  | The devices that may send syslog to the stack on port 514, TCP and UDP: a router's IPv4 address, a subnet, or lan for the whole LAN. |

## Health

An update is kept when all of this holds, and rolled back when it does not.

- `syslog.service` is active.

Manifest version 1.1, built with nixpkgs `nixos-unstable`. Runs on [homelab-ngx](https://github.com/homelab-ngx/homelab-ngx).

<!-- manifest:end -->

## Development

```
nix develop -c go test -race -count=1 ./...
nix flake check          # the package, and that the stack evaluates
homelab stacks build .   # as the daemon builds it
```

The receiver is `cmd/homelab-syslog`, standard library only, so
`package.nix` has no `vendorHash`. It listens on `SYSLOG_TCP_ADDR` and
`SYSLOG_UDP_ADDR`, both `:1514` by default. Set one to `off` to leave that
protocol closed. Its own notes go to standard error.

To try it without a stack:

```
SYSLOG_TCP_ADDR=127.0.0.1:1514 SYSLOG_UDP_ADDR=127.0.0.1:1514 go run ./cmd/homelab-syslog
logger -n 127.0.0.1 -P 1514 -d -t test hello
```

## License

MIT, see [LICENSE](LICENSE).
